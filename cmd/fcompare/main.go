// Command fcompare fetches price forecasts through evcc's tariff templates,
// scores them against the published prices and writes the data of the page.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"forecast-comparison/internal/fetch"
	"forecast-comparison/internal/model"
	"forecast-comparison/internal/registry"
	"forecast-comparison/internal/sample"
	"forecast-comparison/internal/score"
	"forecast-comparison/internal/store"
)

const usage = `fcompare <command> [flags]

  fetch    fetch the forecasts of all providers that agreed, write one snapshot each
  score    score all snapshots, write site/data/scores.json and scores.js
  sample   write made-up sample data to site/data/sample.json and sample.js
  bundle   write the page with its data as one file
  check    compare providers.yaml with the tariff templates of evcc
  list     print the providers and their consent

Run "fcompare <command> -h" for the flags of a command.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "fetch":
		err = runFetch(args)
	case "score":
		err = runScore(args)
	case "sample":
		err = runSample(args)
	case "bundle":
		err = runBundle(args)
	case "check":
		err = runCheck(args)
	case "list":
		err = runList(args)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func loadRegistry(dir string) (*registry.Registry, error) {
	return registry.Load(filepath.Join(dir, "providers.yaml"), filepath.Join(dir, "zones.yaml"))
}

func runFetch(args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	dir := fs.String("registry", ".", "folder with providers.yaml and zones.yaml")
	data := fs.String("data", "data", "folder for the snapshots")
	only := fs.String("providers", "", "comma separated provider ids, default all")
	onlyZones := fs.String("zones", "", "comma separated zone ids, default all")
	pending := fs.Bool("include-pending", false, "also fetch providers that have not agreed yet (local tests only, never publish the result)")
	delay := fs.Duration("delay", 300*time.Millisecond, "pause between two requests to the same provider")
	timeout := fs.Duration("timeout", 45*time.Second, "time limit for one request")
	_ = fs.Parse(args)

	reg, err := loadRegistry(*dir)
	if err != nil {
		return err
	}

	run := store.RunTime(time.Now())
	evcc := fetch.EvccVersion()

	var wg sync.WaitGroup
	var mu sync.Mutex
	written := 0

	for _, p := range reg.Providers {
		if *only != "" && !slices.Contains(strings.Split(*only, ","), p.ID) {
			continue
		}
		if p.Consent.Status != registry.Granted && !(*pending && p.Consent.Status == registry.Pending) {
			fmt.Printf("%-22s skipped, consent %s\n", p.ID, p.Consent.Status)
			continue
		}

		wg.Add(1)
		go func() {
			defer wg.Done()

			snap := &model.Snapshot{
				Format: model.FormatVersion, Provider: p.ID, Template: p.Template,
				Evcc: evcc, Run: run, Zones: map[string]*model.Series{},
			}

			ok := 0
			for _, zone := range p.ZoneIDs() {
				if *onlyZones != "" && !slices.Contains(strings.Split(*onlyZones, ","), zone) {
					continue
				}

				key := os.Getenv(p.KeyEnv(zone))
				if key == "" && p.Key.Required {
					continue // no key stored for this zone
				}

				series := fetchZone(&p, zone, key, *timeout)
				snap.Zones[zone] = series
				snap.KeyUsed = snap.KeyUsed || key != ""
				if series.Error == "" {
					ok++
				}
				time.Sleep(*delay)
			}

			if len(snap.Zones) == 0 {
				fmt.Printf("%-22s skipped, no key stored\n", p.ID)
				return
			}

			file, err := store.Write(*data, snap)
			if err != nil {
				fmt.Printf("%-22s write failed: %v\n", p.ID, err)
				return
			}
			mu.Lock()
			written++
			mu.Unlock()
			fmt.Printf("%-22s %d of %d zones, key %v, %s\n", p.ID, ok, len(snap.Zones), snap.KeyUsed, file)
			for _, zone := range slices.Sorted(maps.Keys(snap.Zones)) {
				if e := snap.Zones[zone].Error; e != "" {
					fmt.Printf("%-22s   %s: %s\n", "", zone, e)
				}
			}
		}()
	}
	wg.Wait()

	if written == 0 {
		return fmt.Errorf("no snapshot written")
	}
	return nil
}

// fetchZone reads one zone through the evcc template, with one retry.
func fetchZone(p *registry.Provider, zone, key string, timeout time.Duration) *model.Series {
	params := maps.Clone(p.Params)
	if params == nil {
		params = map[string]any{}
	}
	if p.ZoneParam != "" {
		params[p.ZoneParam] = p.Zones[zone]
	}
	if key != "" && p.Key.Param != "" {
		params[p.Key.Param] = key
	}

	series := &model.Series{Unit: p.Unit(zone)}
	var rates []model.Rate
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		rates, err = fetch.Rates(ctx, p.Template, params)
		cancel()
		if err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	series.Fetched = time.Now().UTC().Truncate(time.Second)

	if err != nil {
		series.Error = fetch.Redact(err.Error(), key)
		return series
	}

	series.Slots = len(rates)
	series.Start, series.Values, series.Est = model.Hourly(rates)
	if len(series.Values) == 0 {
		series.Error = "no complete hour delivered"
	}
	return series
}

func runScore(args []string) error {
	fs := flag.NewFlagSet("score", flag.ExitOnError)
	dir := fs.String("registry", ".", "folder with providers.yaml and zones.yaml")
	data := fs.String("data", "data", "folder with the snapshots")
	out := fs.String("out", filepath.Join("site", "data"), "folder for the score files")
	_ = fs.Parse(args)

	reg, err := loadRegistry(*dir)
	if err != nil {
		return err
	}
	snaps, err := store.Load(*data)
	if err != nil {
		return err
	}

	res := score.Compute(reg, snaps, score.DefaultOptions(), time.Now())
	res.Dataset = "live"
	if res.Evcc == "" {
		res.Evcc = fetch.EvccVersion()
	}

	fmt.Printf("%d snapshots from %d runs, %d zones scored\n", len(snaps), res.Runs, len(res.Scores))
	return writeResult(*out, "scores", "FC_DATA", res)
}

func runSample(args []string) error {
	fs := flag.NewFlagSet("sample", flag.ExitOnError)
	out := fs.String("out", filepath.Join("site", "data"), "folder for the sample files")
	_ = fs.Parse(args)

	opt := score.DefaultOptions()
	now := time.Now()
	reg, snaps := sample.Build(now, opt.Loc)
	res := score.Compute(reg, snaps, opt, now)
	res.Dataset = "sample"

	fmt.Printf("%d made-up snapshots, %d zones scored\n", len(snaps), len(res.Scores))
	return writeResult(*out, "sample", "FC_SAMPLE", res)
}

// writeResult writes the result as JSON and as a script the page can load
// without a web server.
func writeResult(dir, name, variable string, res *score.Result) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if err := store.WriteFile(filepath.Join(dir, name+".json"), append(b, '\n')); err != nil {
		return err
	}
	js := append([]byte("window."+variable+" = "), b...)
	return store.WriteFile(filepath.Join(dir, name+".js"), append(js, ';', '\n'))
}

func runBundle(args []string) error {
	fs := flag.NewFlagSet("bundle", flag.ExitOnError)
	site := fs.String("site", "site", "folder with index.html")
	data := fs.String("data", "", "folder with scores.js and sample.js, default <site>/data")
	out := fs.String("out", filepath.Join("site", "standalone.html"), "file to write")
	_ = fs.Parse(args)
	if *data == "" {
		*data = filepath.Join(*site, "data")
	}

	page, err := os.ReadFile(filepath.Join(*site, "index.html"))
	if err != nil {
		return err
	}
	html := string(page)

	for _, name := range []string{"scores", "sample"} {
		tag := `<script src="data/` + name + `.js"></script>`
		if !strings.Contains(html, tag) {
			return fmt.Errorf("index.html: %s not found", tag)
		}
		js, err := os.ReadFile(filepath.Join(*data, name+".js"))
		if err != nil {
			js = nil // the page copes with a missing data set
		}
		inline := "<script>" + strings.ReplaceAll(string(js), "</", `<\/`) + "</script>"
		html = strings.Replace(html, tag, inline, 1)
	}

	return store.WriteFile(*out, []byte(html))
}

func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	dir := fs.String("registry", ".", "folder with providers.yaml and zones.yaml")
	_ = fs.Parse(args)

	reg, err := loadRegistry(*dir)
	if err != nil {
		return err
	}
	fmt.Println("evcc", fetch.EvccVersion())

	differences := 0
	listed := map[string]bool{}
	for _, p := range reg.Providers {
		listed[p.Template] = true
		if p.ZoneParam == "" {
			continue
		}

		choices, err := fetch.Choices(p.Template, p.ZoneParam)
		if err != nil {
			fmt.Printf("%-22s %v\n", p.ID, err)
			differences++
			continue
		}
		if len(choices) == 0 {
			fmt.Printf("%-22s zone list comes from the provider, not checked\n", p.ID)
			continue
		}

		codes := slices.Collect(maps.Values(p.Zones))
		var missing, gone []string
		for _, c := range choices {
			if !slices.Contains(codes, c) {
				missing = append(missing, c)
			}
		}
		for _, c := range codes {
			if !slices.Contains(choices, c) {
				gone = append(gone, c)
			}
		}
		sort.Strings(missing)
		sort.Strings(gone)

		switch {
		case len(missing)+len(gone) == 0:
			fmt.Printf("%-22s %d zones, same as the evcc template\n", p.ID, len(codes))
		default:
			differences++
			fmt.Printf("%-22s in evcc but not listed here: %v, listed here but not in evcc: %v\n", p.ID, missing, gone)
		}
	}

	for _, name := range fetch.ForecastTemplates() {
		if _, skip := reg.NotCompared[name]; !listed[name] && !skip {
			differences++
			fmt.Printf("%-22s evcc price template that marks forecast slots, not listed in providers.yaml\n", name)
		}
	}

	if differences > 0 {
		return fmt.Errorf("%d differences", differences)
	}
	return nil
}

func runList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	dir := fs.String("registry", ".", "folder with providers.yaml and zones.yaml")
	_ = fs.Parse(args)

	reg, err := loadRegistry(*dir)
	if err != nil {
		return err
	}
	for _, p := range reg.Providers {
		key := "no key"
		switch {
		case p.Key.Required:
			key = "key required"
		case p.Key.Env != "":
			key = "key optional"
		}
		fmt.Printf("%-22s %-9s %2d zones  %-13s %s\n", p.ID, p.Consent.Status, len(p.Zones), key, p.URL)
	}
	return nil
}
