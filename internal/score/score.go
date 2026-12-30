// Package score turns stored snapshots into the comparison figures.
//
// The rules, in short:
//
//   - Issue day D: the last snapshot of a provider fetched on D before the
//     cut-off (10:00 UTC). At that time no day-ahead price for D+1 is published.
//   - Lead k: the market day D+k, midnight to midnight Central European Time.
//     A day counts only when the provider delivered all of its hours.
//   - Reference: the published prices the providers deliver themselves, taken
//     from snapshots fetched after publication. With several providers the
//     median is used.
//   - All figures are in ct/kWh, on hourly means.
package score

import (
	"math"
	"sort"
	"strconv"
	"time"

	"forecast-comparison/internal/model"
	"forecast-comparison/internal/registry"
)

const dayLayout = "2006-01-02"

// Options are the rules of the comparison.
type Options struct {
	Loc        *time.Location // market day
	CutoffHour int            // hour (UTC) before which the scored snapshot is fetched
	RefLead    time.Duration  // a published price counts when fetched at most this long before its market day starts
	MinDays    int            // days needed before a figure is called reliable
	MaxLead    int            // longest lead in days
	Windows    []int          // charging window lengths in hours
	PlanWindow int            // charging window for the free choice of day
	MinOverlap int            // hours needed to derive a currency factor
}

// DefaultOptions returns the rules used for the published comparison.
func DefaultOptions() Options {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return Options{
		Loc:        loc,
		CutoffHour: 10,
		RefLead:    10 * time.Hour,
		MinDays:    30,
		MaxLead:    7,
		Windows:    []int{1, 3, 6},
		PlanWindow: 3,
		MinOverlap: 24,
	}
}

// Agg holds the figures of one provider, zone and lead over a set of days.
type Agg struct {
	N    int                 `json:"n"`
	MAE  *float64            `json:"mae"`
	Bias *float64            `json:"bias"`
	Win  map[string]*float64 `json:"win"`
}

// Lead holds the figures of one lead day.
type Lead struct {
	Own    Agg      `json:"own"`    // all days the provider delivered
	Common Agg      `json:"common"` // only days every provider of the zone delivered
	Avail  *float64 `json:"avail"`  // share of days delivered
}

// PlanAgg is the extra cost of choosing the charging window freely within the next days.
type PlanAgg struct {
	N    int      `json:"n"`
	Cost *float64 `json:"cost"`
}

// Plan holds the free choice figures for one horizon.
type Plan struct {
	Own    PlanAgg `json:"own"`
	Common PlanAgg `json:"common"`
}

// ProviderScore holds everything about one provider in one zone.
type ProviderScore struct {
	Leads   map[string]*Lead `json:"leads"`
	Plan    map[string]*Plan `json:"plan"`
	MaxLead int              `json:"max_lead"`
	First   string           `json:"first,omitempty"`
	Last    string           `json:"last,omitempty"`
	RefDev  *float64         `json:"ref_dev,omitempty"`
	Factor  *float64         `json:"factor,omitempty"`
	Note    string           `json:"note,omitempty"`
}

// ZoneScore holds the comparison of one zone.
type ZoneScore struct {
	IssueDays  int                       `json:"issue_days"`
	First      string                    `json:"first,omitempty"`
	Last       string                    `json:"last,omitempty"`
	RefSources int                       `json:"ref_sources"`
	Providers  map[string]*ProviderScore `json:"providers"`
}

// ProviderInfo describes a provider on the page.
type ProviderInfo struct {
	registry.Provider
	Zones     []string   `json:"zones"`
	LastRun   *time.Time `json:"last_run,omitempty"`
	LastOK    int        `json:"last_ok"`
	LastTotal int        `json:"last_total"`
	KeyUsed   bool       `json:"key_used"`
}

// Result is the content of the score file.
type Result struct {
	Format     int                          `json:"format"`
	Dataset    string                       `json:"dataset"`
	Generated  time.Time                    `json:"generated"`
	Evcc       string                       `json:"evcc,omitempty"`
	MinDays    int                          `json:"min_days"`
	MaxLead    int                          `json:"max_lead"`
	Windows    []int                        `json:"windows"`
	PlanWindow int                          `json:"plan_window"`
	CutoffUTC  string                       `json:"cutoff_utc"`
	Runs       int                          `json:"runs"`
	LastRun    *time.Time                   `json:"last_run,omitempty"`
	Providers  []ProviderInfo               `json:"providers"`
	Zones      []registry.Zone              `json:"zones"`
	Countries  map[string]map[string]string `json:"countries"`
	Scores     map[string]*ZoneScore        `json:"scores"`
}

type obs struct {
	fetched time.Time
	s       *model.Series
}

// dayScore is the result of one provider for one issue day and lead.
type dayScore struct {
	mae, bias float64
	win       map[int]float64
}

// Compute scores all snapshots.
func Compute(reg *registry.Registry, snaps []*model.Snapshot, opt Options, now time.Time) *Result {
	res := &Result{
		Format:     model.FormatVersion,
		Generated:  now.UTC().Truncate(time.Second),
		MinDays:    opt.MinDays,
		MaxLead:    opt.MaxLead,
		Windows:    opt.Windows,
		PlanWindow: opt.PlanWindow,
		CutoffUTC:  strconv.Itoa(opt.CutoffHour) + ":00",
		Zones:      reg.Zones,
		Countries:  reg.Countries,
		Scores:     map[string]*ZoneScore{},
	}

	// index by zone and provider, and note the days on which the tool ran
	idx := map[string]map[string][]obs{}
	runDays := map[string]bool{}
	runs := map[int64]bool{}
	latest := map[string]*model.Snapshot{}

	for _, s := range snaps {
		if reg.Provider(s.Provider) == nil {
			continue
		}
		runs[s.Run.Unix()] = true
		if res.LastRun == nil || s.Run.After(*res.LastRun) {
			t := s.Run
			res.LastRun = &t
		}
		if l := latest[s.Provider]; l == nil || s.Run.After(l.Run) {
			latest[s.Provider] = s
		}
		if res.Evcc == "" || s.Evcc > res.Evcc {
			res.Evcc = s.Evcc
		}

		for zone, series := range s.Zones {
			if series == nil {
				continue
			}
			fetched := series.Fetched
			if fetched.IsZero() {
				fetched = s.Run
			}
			if fetched.UTC().Hour() < opt.CutoffHour {
				runDays[fetched.UTC().Format(dayLayout)] = true
			}
			if series.Error != "" || len(series.Values) == 0 {
				continue
			}
			if idx[zone] == nil {
				idx[zone] = map[string][]obs{}
			}
			idx[zone][s.Provider] = append(idx[zone][s.Provider], obs{fetched: fetched, s: series})
		}
	}
	res.Runs = len(runs)

	for _, p := range reg.Providers {
		info := ProviderInfo{Provider: p, Zones: p.ZoneIDs()}
		if l := latest[p.ID]; l != nil {
			t := l.Run
			info.LastRun = &t
			info.KeyUsed = l.KeyUsed
			info.LastTotal = len(l.Zones)
			for _, series := range l.Zones {
				if series != nil && series.Error == "" && len(series.Values) > 0 {
					info.LastOK++
				}
			}
		}
		res.Providers = append(res.Providers, info)
	}

	for zone, byProvider := range idx {
		for _, oo := range byProvider {
			sort.SliceStable(oo, func(i, j int) bool { return oo[i].fetched.Before(oo[j].fetched) })
		}
		res.Scores[zone] = scoreZone(reg, zone, byProvider, runDays, opt)
	}

	return res
}

func scoreZone(reg *registry.Registry, zone string, byProvider map[string][]obs, runDays map[string]bool, opt Options) *ZoneScore {
	zs := &ZoneScore{Providers: map[string]*ProviderScore{}}

	// published prices per provider and hour, latest fetch wins
	settled := map[string]map[int64]float64{}
	for id, oo := range byProvider {
		m := map[int64]float64{}
		for _, o := range oo {
			for i, v := range o.s.Values {
				if v == nil || i >= len(o.s.Est) || o.s.Est[i] != '0' {
					continue
				}
				h := o.s.Start.Add(time.Duration(i) * time.Hour)
				if o.fetched.Before(marketDayStart(h, opt.Loc).Add(-opt.RefLead)) {
					continue // flagged as published before the auction result can be known
				}
				m[h.Unix()] = *v
			}
		}
		settled[id] = m
	}

	// reference: median over the providers that deliver euro prices
	byHour := map[int64][]float64{}
	for id, m := range settled {
		if reg.Provider(id).Unit(zone) != "EUR/kWh" {
			continue
		}
		for h, v := range m {
			byHour[h] = append(byHour[h], v)
		}
	}
	ref := map[int64]float64{}
	refN := map[int64]int{}
	for h, vv := range byHour {
		ref[h] = median(vv)
		refN[h] = len(vv)
		if len(vv) > zs.RefSources {
			zs.RefSources = len(vv)
		}
	}

	// per provider: conversion factor and how far its published prices are from the reference
	factor := map[string]float64{}
	for id, m := range settled {
		ps := &ProviderScore{Leads: map[string]*Lead{}, Plan: map[string]*Plan{}}
		zs.Providers[id] = ps

		if reg.Provider(id).Unit(zone) == "EUR/kWh" {
			factor[id] = 1
			var sum float64
			var n int
			for h, v := range m {
				if refN[h] >= 2 {
					sum += math.Abs(v - ref[h])
					n++
				}
			}
			if n > 0 {
				ps.RefDev = ct(sum / float64(n))
			}
			continue
		}

		var sumRef, sumOwn float64
		var n int
		for h, v := range m {
			if r, ok := ref[h]; ok {
				sumRef += math.Abs(r)
				sumOwn += math.Abs(v)
				n++
			}
		}
		if n < opt.MinOverlap || sumOwn == 0 {
			ps.Note = "no euro reference to convert the currency yet"
			continue
		}
		f := sumRef / sumOwn
		factor[id] = f
		rounded := model.Round(f, 5)
		ps.Factor = &rounded
	}
	for id := range byProvider {
		if zs.Providers[id] == nil {
			zs.Providers[id] = &ProviderScore{Leads: map[string]*Lead{}, Plan: map[string]*Plan{}}
		}
	}

	// the scored snapshot per provider and issue day
	scored := map[string]map[string]obs{}
	for id, oo := range byProvider {
		m := map[string]obs{}
		for _, o := range oo {
			if o.fetched.UTC().Hour() < opt.CutoffHour {
				m[o.fetched.UTC().Format(dayLayout)] = o // later fetches of the day overwrite
			}
		}
		scored[id] = m
	}

	// all issue days seen in this zone
	daySet := map[string]bool{}
	for _, m := range scored {
		for d := range m {
			daySet[d] = true
		}
	}
	for d := range runDays {
		daySet[d] = true
	}
	days := sortedKeys(daySet)

	// evaluate every provider, day and lead
	type key struct {
		id   string
		lead int
	}
	daily := map[key]map[string]dayScore{}     // delivered and evaluable
	hours := map[key]map[string][2][]float64{} // forecast and actual hours, for the free choice
	evaluable := map[int]map[string]bool{}     // lead -> days with a complete reference
	firstDay := map[string]string{}

	for k := 1; k <= opt.MaxLead; k++ {
		evaluable[k] = map[string]bool{}
		for _, d := range days {
			actual, ok := actualDay(ref, d, k, opt.Loc)
			if !ok {
				continue
			}
			evaluable[k][d] = true

			for id, m := range scored {
				f, has := factor[id]
				o, fetched := m[d]
				if !has || !fetched {
					continue
				}
				forecast, ok := forecastDay(o.s, d, k, opt.Loc, f)
				if !ok {
					continue
				}
				kk := key{id, k}
				if daily[kk] == nil {
					daily[kk] = map[string]dayScore{}
					hours[kk] = map[string][2][]float64{}
				}
				daily[kk][d] = scoreDay(forecast, actual, opt.Windows)
				hours[kk][d] = [2][]float64{forecast, actual}
			}
		}
	}
	for id, m := range scored {
		for _, d := range sortedKeys(toSet(m)) {
			firstDay[id] = d
			break
		}
	}

	// aggregate per lead
	issue := map[string]bool{}
	for k := 1; k <= opt.MaxLead; k++ {
		var ids []string
		for id := range byProvider {
			if len(daily[key{id, k}]) > 0 {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}

		common := map[string]bool{}
		for d := range daily[key{ids[0], k}] {
			common[d] = true
		}
		for _, id := range ids[1:] {
			for d := range common {
				if _, ok := daily[key{id, k}][d]; !ok {
					delete(common, d)
				}
			}
		}

		for _, id := range ids {
			ds := daily[key{id, k}]
			ps := zs.Providers[id]
			own := toSet(ds)
			for d := range own {
				issue[d] = true
			}

			expected := 0
			for d := range evaluable[k] {
				if runDays[d] && d >= firstDay[id] {
					expected++
				}
			}
			lead := &Lead{Own: aggregate(ds, own, opt.Windows), Common: aggregate(ds, common, opt.Windows)}
			if expected > 0 {
				a := model.Round(math.Min(1, float64(len(own))/float64(expected)), 3)
				lead.Avail = &a
			}
			ps.Leads[strconv.Itoa(k)] = lead
			if k > ps.MaxLead {
				ps.MaxLead = k
			}

			keys := sortedKeys(own)
			if ps.First == "" || keys[0] < ps.First {
				ps.First = keys[0]
			}
			if keys[len(keys)-1] > ps.Last {
				ps.Last = keys[len(keys)-1]
			}
		}
	}

	// free choice of the day: the cheapest window within the next K days
	for K := 2; K <= opt.MaxLead; K++ {
		costs := map[string]map[string]float64{}
		for id := range byProvider {
			m := map[string]float64{}
			for d := range daily[key{id, 1}] {
				var forecast, actual []float64
				complete := true
				for k := 1; k <= K; k++ {
					h, ok := hours[key{id, k}][d]
					if !ok {
						complete = false
						break
					}
					forecast = append(forecast, h[0]...)
					actual = append(actual, h[1]...)
				}
				if complete {
					m[d] = windowCost(forecast, actual, opt.PlanWindow) * 100
				}
			}
			if len(m) > 0 {
				costs[id] = m
			}
		}
		if len(costs) == 0 {
			continue
		}

		var common map[string]bool
		for _, m := range costs {
			if common == nil {
				common = toSet(m)
				continue
			}
			for d := range common {
				if _, ok := m[d]; !ok {
					delete(common, d)
				}
			}
		}

		for id, m := range costs {
			zs.Providers[id].Plan[strconv.Itoa(K)] = &Plan{
				Own:    planAgg(m, toSet(m)),
				Common: planAgg(m, common),
			}
		}
	}

	if keys := sortedKeys(issue); len(keys) > 0 {
		zs.IssueDays = len(keys)
		zs.First, zs.Last = keys[0], keys[len(keys)-1]
	}
	return zs
}

// marketDayStart returns the start of the market day that contains t.
func marketDayStart(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

// marketHours returns the hours of the market day k days after issue day d.
func marketHours(d string, k int, loc *time.Location) []time.Time {
	day, err := time.ParseInLocation(dayLayout, d, loc)
	if err != nil {
		return nil
	}
	start := time.Date(day.Year(), day.Month(), day.Day()+k, 0, 0, 0, 0, loc)
	end := time.Date(day.Year(), day.Month(), day.Day()+k+1, 0, 0, 0, 0, loc)

	var res []time.Time
	for t := start.UTC(); t.Before(end); t = t.Add(time.Hour) {
		res = append(res, t)
	}
	return res
}

func actualDay(ref map[int64]float64, d string, k int, loc *time.Location) ([]float64, bool) {
	hh := marketHours(d, k, loc)
	res := make([]float64, 0, len(hh))
	for _, h := range hh {
		v, ok := ref[h.Unix()]
		if !ok {
			return nil, false
		}
		res = append(res, v)
	}
	return res, len(res) > 0
}

func forecastDay(s *model.Series, d string, k int, loc *time.Location, factor float64) ([]float64, bool) {
	hh := marketHours(d, k, loc)
	res := make([]float64, 0, len(hh))
	for _, h := range hh {
		v, _, ok := s.At(h)
		if !ok {
			return nil, false
		}
		res = append(res, v*factor)
	}
	return res, len(res) > 0
}

func scoreDay(forecast, actual []float64, windows []int) dayScore {
	ds := dayScore{win: map[int]float64{}}
	for i := range forecast {
		ds.mae += math.Abs(forecast[i] - actual[i])
		ds.bias += forecast[i] - actual[i]
	}
	n := float64(len(forecast))
	ds.mae = ds.mae / n * 100
	ds.bias = ds.bias / n * 100
	for _, w := range windows {
		if w <= len(forecast) {
			ds.win[w] = windowCost(forecast, actual, w) * 100
		}
	}
	return ds
}

// windowCost is what charging in the window the forecast calls cheapest costs
// more per kWh than charging in the window that really was cheapest.
func windowCost(forecast, actual []float64, w int) float64 {
	if w <= 0 || w > len(forecast) {
		return 0
	}
	pick, bestForecast, bestActual := 0, math.Inf(1), math.Inf(1)
	var sumF, sumA float64
	means := make([]float64, 0, len(forecast)-w+1)
	for i := range forecast {
		sumF += forecast[i]
		sumA += actual[i]
		if i >= w {
			sumF -= forecast[i-w]
			sumA -= actual[i-w]
		}
		if i >= w-1 {
			start := i - w + 1
			means = append(means, sumA/float64(w))
			if sumF < bestForecast-1e-12 {
				bestForecast, pick = sumF, start
			}
			if sumA/float64(w) < bestActual {
				bestActual = sumA / float64(w)
			}
		}
	}
	return math.Max(0, means[pick]-bestActual)
}

func aggregate(ds map[string]dayScore, days map[string]bool, windows []int) Agg {
	agg := Agg{Win: map[string]*float64{}}
	var mae, bias float64
	win := map[int]float64{}
	for d := range days {
		s, ok := ds[d]
		if !ok {
			continue
		}
		agg.N++
		mae += s.mae
		bias += s.bias
		for _, w := range windows {
			win[w] += s.win[w]
		}
	}
	if agg.N == 0 {
		return agg
	}
	n := float64(agg.N)
	agg.MAE = round3(mae / n)
	agg.Bias = round3(bias / n)
	for _, w := range windows {
		agg.Win[strconv.Itoa(w)] = round3(win[w] / n)
	}
	return agg
}

func planAgg(costs map[string]float64, days map[string]bool) PlanAgg {
	var agg PlanAgg
	var sum float64
	for d := range days {
		if c, ok := costs[d]; ok {
			agg.N++
			sum += c
		}
	}
	if agg.N > 0 {
		agg.Cost = round3(sum / float64(agg.N))
	}
	return agg
}

func median(vv []float64) float64 {
	sort.Float64s(vv)
	n := len(vv)
	if n%2 == 1 {
		return vv[n/2]
	}
	return (vv[n/2-1] + vv[n/2]) / 2
}

func ct(eur float64) *float64 { return round3(eur * 100) }

func round3(v float64) *float64 {
	r := model.Round(v, 3)
	return &r
}

func toSet[V any](m map[string]V) map[string]bool {
	res := make(map[string]bool, len(m))
	for k := range m {
		res[k] = true
	}
	return res
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
