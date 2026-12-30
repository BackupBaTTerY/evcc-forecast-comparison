// Package sample invents prices and forecasts for made-up providers.
//
// The sample exists to show the page with a full table before real data has
// accumulated, and to test the scoring from end to end. Nothing in it comes
// from a real provider or a real market.
package sample

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"forecast-comparison/internal/model"
	"forecast-comparison/internal/registry"
)

type provider struct {
	id, name   string
	sigma      float64 // error of the day level at lead 1, EUR/kWh
	bias       float64 // constant offset, EUR/kWh
	amp        float64 // share of the daily shape the forecast reproduces
	days       int     // forecast length in days
	avail      float64 // share of days delivered
	status     string
	lateInZone string // zone in which the provider joined only recently
}

var providers = []provider{
	{id: "sample-a", name: "Sample provider A", sigma: 0.0060, amp: 0.95, days: 7, avail: 1, status: registry.Granted},
	{id: "sample-b", name: "Sample provider B", sigma: 0.0080, bias: 0.006, amp: 0.90, days: 7, avail: 1, status: registry.Granted},
	{id: "sample-c", name: "Sample provider C", sigma: 0.0050, amp: 0.97, days: 2, avail: 1, status: registry.Granted},
	{id: "sample-d", name: "Sample provider D", sigma: 0.0110, amp: 0.75, days: 5, avail: 1, status: registry.Granted},
	{id: "sample-e", name: "Sample provider E", sigma: 0.0070, amp: 0.92, days: 3, avail: 0.85, status: registry.Granted, lateInZone: "NL"},
	{id: "sample-f", name: "Sample provider F", status: registry.Declined},
	{id: "sample-g", name: "Sample provider G", status: registry.Pending},
}

type zone struct {
	id, country string
	level       float64 // mean price, EUR/kWh
	days        int     // days of history
}

var zones = []zone{
	{id: "DE-LU", country: "DE", level: 0.090, days: 45},
	{id: "NL", country: "NL", level: 0.092, days: 45},
	{id: "AT", country: "AT", level: 0.096, days: 45},
	{id: "SE3", country: "SE", level: 0.045, days: 45},
	{id: "FI", country: "FI", level: 0.050, days: 12},
}

const lateDays = 9

// Build returns the made-up registry and its snapshots. The last issue day is
// the day before now.
func Build(now time.Time, loc *time.Location) (*registry.Registry, []*model.Snapshot) {
	reg := &registry.Registry{Countries: map[string]map[string]string{
		"DE": {"en": "Germany", "de": "Deutschland"},
		"NL": {"en": "Netherlands", "de": "Niederlande"},
		"AT": {"en": "Austria", "de": "Österreich"},
		"SE": {"en": "Sweden", "de": "Schweden"},
		"FI": {"en": "Finland", "de": "Finnland"},
	}}
	for _, z := range zones {
		reg.Zones = append(reg.Zones, registry.Zone{ID: z.id, Country: z.country})
	}
	for _, p := range providers {
		rp := registry.Provider{
			ID: p.id, Name: p.name, Template: p.id,
			Horizon: registry.Horizon{FreeHours: p.days * 24, KeyHours: p.days * 24},
			Consent: registry.Consent{Status: p.status},
			Zones:   map[string]string{},
		}
		for _, z := range zones {
			rp.Zones[z.id] = z.id
		}
		reg.Providers = append(reg.Providers, rp)
	}

	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)

	var snaps []*model.Snapshot
	for _, p := range providers {
		if p.status != registry.Granted {
			continue
		}
		for back := 60; back >= 1; back-- {
			issue := today.AddDate(0, 0, -back)
			for _, runHour := range []int{9, 15} {
				run := time.Date(issue.Year(), issue.Month(), issue.Day(), runHour, 15, 0, 0, time.UTC)
				snap := &model.Snapshot{
					Format: model.FormatVersion, Provider: p.id, Template: p.id,
					Run: run, Zones: map[string]*model.Series{},
				}
				for _, z := range zones {
					history := z.days
					if p.lateInZone == z.id {
						history = lateDays
					}
					if back > history {
						continue
					}
					if p.avail < 1 && rng(p.id, z.id, issue.Format("2006-01-02"), "avail").Float64() > p.avail {
						continue
					}
					snap.Zones[z.id] = series(p, z, issue, run, loc)
				}
				if len(snap.Zones) > 0 {
					snaps = append(snaps, snap)
				}
			}
		}
	}
	return reg, snaps
}

// series builds what a provider delivers in one run: published prices up to
// the last auctioned day, its forecast after that.
func series(p provider, z zone, issue, run time.Time, loc *time.Location) *model.Series {
	start := run.Truncate(time.Hour).Add(time.Hour)
	end := time.Date(issue.Year(), issue.Month(), issue.Day()+p.days+1, 0, 0, 0, 0, loc)

	// the auction result for tomorrow is known in the afternoon run only
	publishedDays := 0
	if run.Hour() >= 13 {
		publishedDays = 1
	}
	publishedUntil := time.Date(issue.Year(), issue.Month(), issue.Day()+publishedDays+1, 0, 0, 0, 0, loc)

	s := &model.Series{Fetched: run.Add(40 * time.Second), Unit: "EUR/kWh", Start: start}
	var est strings.Builder
	for t := start; t.Before(end); t = t.Add(time.Hour) {
		v := truth(z, t, loc)
		flag := byte('0')
		if !t.Before(publishedUntil) {
			v = forecast(p, z, issue, t, loc)
			flag = '1'
		}
		v = model.Round(v, 5)
		s.Values = append(s.Values, &v)
		est.WriteByte(flag)
	}
	s.Est = est.String()
	s.Slots = len(s.Values) * 4
	return s
}

// truth is the made-up market price of an hour.
func truth(z zone, t time.Time, loc *time.Location) float64 {
	l := t.In(loc)
	day := l.Format("2006-01-02")
	return dayLevel(z, l) + shape(z, day, l.Hour()) + rng(z.id, day, "hour", string(rune('a'+l.Hour()))).NormFloat64()*0.003
}

// dayLevel follows a slow random walk around the zone's mean, lower at weekends.
func dayLevel(z zone, l time.Time) float64 {
	level := 0.0
	for back := 20; back >= 0; back-- {
		d := l.AddDate(0, 0, -back)
		level = 0.78*level + rng(z.id, d.Format("2006-01-02"), "level").NormFloat64()*0.011
	}
	if wd := l.Weekday(); wd == time.Saturday || wd == time.Sunday {
		level -= 0.012
	}
	return z.level + level
}

// shape is the daily pattern: cheap night, morning and evening peak, and a
// midday dip that is deep on some days.
func shape(z zone, day string, hour int) float64 {
	h := float64(hour)
	morning := 0.022 * math.Exp(-math.Pow(h-8, 2)/6)
	evening := 0.030 * math.Exp(-math.Pow(h-18.5, 2)/7)
	night := -0.018 * math.Exp(-math.Pow(h-3, 2)/10)
	dip := -(0.010 + 0.035*rng(z.id, day, "dip").Float64()) * math.Exp(-math.Pow(h-13, 2)/8)
	return morning + evening + night + dip
}

// forecast is the truth seen through the provider's errors, which grow with the lead.
func forecast(p provider, z zone, issue, t time.Time, loc *time.Location) float64 {
	l := t.In(loc)
	day := l.Format("2006-01-02")
	lead := int(math.Round(time.Date(l.Year(), l.Month(), l.Day(), 12, 0, 0, 0, loc).Sub(issue.Add(12*time.Hour)).Hours() / 24))
	growth := 1 + 0.35*float64(lead-1)

	level := dayLevel(z, l)
	pattern := truth(z, t, loc) - level

	issued := issue.Format("2006-01-02")
	levelErr := rng(p.id, z.id, issued, day, "level").NormFloat64() * p.sigma * growth
	hourErr := rng(p.id, z.id, issued, day, string(rune('a'+l.Hour()))).NormFloat64() * p.sigma * 0.5 * growth
	amp := p.amp - 0.03*float64(lead-1)

	return level + amp*pattern + p.bias + levelErr + hourErr
}

// rng returns a random source that depends only on the given words.
func rng(words ...string) *rand.Rand {
	h := fnv.New64a()
	for _, w := range words {
		_, _ = h.Write([]byte(w))
		_, _ = h.Write([]byte{0})
	}
	return rand.New(rand.NewPCG(h.Sum64(), 0x9e3779b97f4a7c15))
}
