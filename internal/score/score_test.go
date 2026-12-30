package score

import (
	"math"
	"strings"
	"testing"
	"time"

	"forecast-comparison/internal/model"
	"forecast-comparison/internal/registry"
	"forecast-comparison/internal/sample"
)

func TestHourly(t *testing.T) {
	start := time.Date(2026, 12, 30, 9, 15, 0, 0, time.UTC)
	var rates []model.Rate
	for i := range 11 { // 09:15 to 12:00 in quarter hours
		s := start.Add(time.Duration(i) * 15 * time.Minute)
		rates = append(rates, model.Rate{Start: s, End: s.Add(15 * time.Minute), Value: float64(i), Estimate: i >= 7})
	}

	from, values, est := model.Hourly(rates)
	if want := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC); !from.Equal(want) {
		t.Fatalf("start %v, want %v: the started hour must be dropped", from, want)
	}
	if len(values) != 2 || *values[0] != 4.5 || *values[1] != 8.5 {
		t.Fatalf("values %v %v, want 4.5 8.5", *values[0], *values[1])
	}
	if est != "01" {
		t.Fatalf("est %q, want 01", est)
	}
}

func TestWindowCost(t *testing.T) {
	actual := []float64{5, 1, 1, 9, 9, 2}
	if c := windowCost(actual, actual, 2); c != 0 {
		t.Fatalf("perfect forecast costs %v", c)
	}
	// the forecast calls hours 3 and 4 cheapest, they cost 9, the best window costs 1
	forecast := []float64{5, 4, 4, 0, 0, 2}
	if c := windowCost(forecast, actual, 2); c != 8 {
		t.Fatalf("cost %v, want 8", c)
	}
}

func TestMarketHoursFollowTheClockChange(t *testing.T) {
	loc := DefaultOptions().Loc
	for day, want := range map[string]int{"2026-03-28": 23, "2026-10-24": 25, "2026-12-30": 24} {
		if n := len(marketHours(day, 1, loc)); n != want {
			t.Errorf("day after %s has %d hours, want %d", day, n, want)
		}
	}
}

// build makes snapshots for a provider: a morning run with a forecast for the
// next days and an afternoon run that carries the published prices.
func build(id string, days []string, offset float64, leads int, loc *time.Location) []*model.Snapshot {
	price := func(t time.Time) float64 { return 0.05 + 0.01*float64(t.In(loc).Hour()%6) }

	var res []*model.Snapshot
	for _, d := range days {
		day, _ := time.ParseInLocation(dayLayout, d, loc)
		for _, hour := range []int{9, 15} {
			run := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, time.UTC)
			s := &model.Series{Fetched: run, Unit: "EUR/kWh", Start: run.Add(time.Hour)}
			published := time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, loc)
			if hour == 15 {
				published = published.AddDate(0, 0, 1)
			}
			end := time.Date(day.Year(), day.Month(), day.Day()+leads+1, 0, 0, 0, 0, loc)

			var est strings.Builder
			for h := s.Start; h.Before(end); h = h.Add(time.Hour) {
				v := price(h)
				flag := byte('0')
				if !h.Before(published) {
					v += offset
					flag = '1'
				}
				s.Values = append(s.Values, &v)
				est.WriteByte(flag)
			}
			s.Est = est.String()
			res = append(res, &model.Snapshot{Provider: id, Run: run, Zones: map[string]*model.Series{"DE-LU": s}})
		}
	}
	return res
}

func testRegistry(ids ...string) *registry.Registry {
	reg := &registry.Registry{
		Zones:     []registry.Zone{{ID: "DE-LU", Country: "DE"}},
		Countries: map[string]map[string]string{"DE": {"en": "Germany"}},
	}
	for _, id := range ids {
		reg.Providers = append(reg.Providers, registry.Provider{ID: id, Template: id, Zones: map[string]string{"DE-LU": "DE"}})
	}
	return reg
}

func TestCompute(t *testing.T) {
	opt := DefaultOptions()
	days := []string{"2026-11-02", "2026-11-03", "2026-11-04", "2026-11-05", "2026-11-06"}

	snaps := build("exact", days, 0, 3, opt.Loc)
	// "high" forecasts one cent too much and misses one day
	snaps = append(snaps, build("high", []string{"2026-11-02", "2026-11-03", "2026-11-05", "2026-11-06"}, 0.01, 2, opt.Loc)...)

	res := Compute(testRegistry("exact", "high"), snaps, opt, time.Now())
	zone := res.Scores["DE-LU"]
	if zone == nil {
		t.Fatal("zone not scored")
	}
	if zone.RefSources != 2 {
		t.Errorf("reference from %d providers, want 2", zone.RefSources)
	}

	exact, high := zone.Providers["exact"], zone.Providers["high"]

	// the afternoon run of each day brings the published prices of the next day
	if l := exact.Leads["1"]; l.Own.N != 5 || *l.Own.MAE != 0 || *l.Own.Win["3"] != 0 {
		t.Errorf("exact lead 1: n %d mae %v, want 5 0", l.Own.N, *l.Own.MAE)
	}
	if l := high.Leads["1"]; l.Own.N != 4 || math.Abs(*l.Own.MAE-1) > 1e-9 || math.Abs(*l.Own.Bias-1) > 1e-9 {
		t.Errorf("high lead 1: n %d mae %v bias %v, want 4 1 1", l.Own.N, *l.Own.MAE, *l.Own.Bias)
	}
	if n := exact.Leads["1"].Common.N; n != 4 {
		t.Errorf("common days %d, want 4: only days both delivered", n)
	}
	if a := *high.Leads["1"].Avail; math.Abs(a-0.8) > 1e-9 {
		t.Errorf("availability %v, want 0.8", a)
	}
	// the day after the last run is not published yet, so lead 2 loses one day
	if n := exact.Leads["2"].Own.N; n != 4 {
		t.Errorf("exact lead 2: n %d, want 4", n)
	}
	if exact.MaxLead != 3 || high.MaxLead != 2 {
		t.Errorf("max lead %d and %d, want 3 and 2", exact.MaxLead, high.MaxLead)
	}
	if _, ok := high.Leads["3"]; ok {
		t.Error("high has a lead 3 it never delivered")
	}
	if p := exact.Plan["2"]; p == nil || *p.Own.Cost != 0 {
		t.Error("exact: free choice over two days should cost nothing")
	}
	if high.RefDev == nil || *high.RefDev != 0 {
		t.Error("published prices of both providers agree, deviation should be 0")
	}
}

func TestEarlyPublishedFlagIsIgnored(t *testing.T) {
	opt := DefaultOptions()
	days := []string{"2026-11-02", "2026-11-03", "2026-11-04"}

	// "early" marks its forecast as published already in the morning
	early := build("early", days, 0.02, 2, opt.Loc)
	for _, s := range early {
		z := s.Zones["DE-LU"]
		z.Est = strings.Repeat("0", len(z.Est))
	}
	// keep only the morning runs, so its real published prices never arrive
	var morning []*model.Snapshot
	for _, s := range early {
		if s.Run.Hour() == 9 {
			morning = append(morning, s)
		}
	}
	snaps := append(build("exact", days, 0, 2, opt.Loc), morning...)

	res := Compute(testRegistry("exact", "early"), snaps, opt, time.Now())
	if l := res.Scores["DE-LU"].Providers["exact"].Leads["1"]; l == nil || *l.Own.MAE != 0 {
		t.Fatal("a forecast flagged as published must not move the reference")
	}
}

func TestSample(t *testing.T) {
	opt := DefaultOptions()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	reg, snaps := sample.Build(now, opt.Loc)
	res := Compute(reg, snaps, opt, now)

	de := res.Scores["DE-LU"]
	a, d, c := de.Providers["sample-a"], de.Providers["sample-d"], de.Providers["sample-c"]
	if a.MaxLead != 7 || c.MaxLead != 2 {
		t.Errorf("max lead a %d c %d, want 7 and 2", a.MaxLead, c.MaxLead)
	}
	if n := a.Leads["1"].Own.N; n < 40 {
		t.Errorf("a has %d days at lead 1, want at least 40", n)
	}
	if *a.Leads["1"].Own.MAE >= *d.Leads["1"].Own.MAE {
		t.Error("the provider with the smaller error must score better")
	}
	if *a.Leads["1"].Own.MAE >= *a.Leads["6"].Own.MAE {
		t.Error("the error must grow with the lead")
	}
	if n := res.Scores["FI"].Providers["sample-a"].Leads["1"].Own.N; n >= opt.MinDays {
		t.Errorf("FI has %d days, the sample needs a zone below %d", n, opt.MinDays)
	}
	if n := res.Scores["NL"].Providers["sample-a"].Leads["1"].Common.N; n >= opt.MinDays {
		t.Errorf("NL has %d common days, a late provider should shrink them", n)
	}
	for _, p := range res.Providers {
		if p.ID == "sample-f" && p.LastRun != nil {
			t.Error("a provider that declined must have no data")
		}
	}
}
