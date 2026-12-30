// Package model holds the data types shared by fetching, storing and scoring.
package model

import (
	"math"
	"sort"
	"strings"
	"time"
)

// FormatVersion is the version of the snapshot and score file formats.
const FormatVersion = 1

// Rate is one price slot as delivered by an evcc tariff.
type Rate struct {
	Start    time.Time
	End      time.Time
	Value    float64
	Estimate bool
}

// Snapshot is what one provider delivered in one run, for all its zones.
type Snapshot struct {
	Format   int                `json:"format"`
	Provider string             `json:"provider"`
	Template string             `json:"template"`
	Evcc     string             `json:"evcc,omitempty"`
	Run      time.Time          `json:"run"`
	KeyUsed  bool               `json:"key_used"`
	Zones    map[string]*Series `json:"zones"`
}

// Series is the hourly price series of one zone.
//
// Values holds one entry per hour starting at Start (UTC); null marks a gap.
// Est has one character per hour: "1" forecast, "0" published price, "-" gap.
type Series struct {
	Fetched time.Time  `json:"fetched"`
	Unit    string     `json:"unit"`
	Start   time.Time  `json:"start"`
	Values  []*float64 `json:"values"`
	Est     string     `json:"est"`
	Slots   int        `json:"slots"`
	Error   string     `json:"error,omitempty"`
}

// At returns the value and the forecast flag for the hour starting at t.
func (s *Series) At(t time.Time) (value float64, estimate, ok bool) {
	if s == nil || len(s.Values) == 0 {
		return 0, false, false
	}
	i := int(t.Sub(s.Start) / time.Hour)
	if i < 0 || i >= len(s.Values) || s.Values[i] == nil {
		return 0, false, false
	}
	return *s.Values[i], i < len(s.Est) && s.Est[i] == '1', true
}

// Hourly turns slots of any length into hourly means. An hour is kept only when
// its slots cover it completely, so a started hour at the beginning is dropped.
// An hour counts as forecast as soon as one of its slots is a forecast.
func Hourly(rates []Rate) (start time.Time, values []*float64, est string) {
	type acc struct {
		sum, dur float64
		est      bool
	}
	hours := map[int64]*acc{}

	for _, r := range rates {
		if !r.End.After(r.Start) || math.IsNaN(r.Value) || math.IsInf(r.Value, 0) {
			continue
		}
		for t := r.Start.UTC().Truncate(time.Hour); t.Before(r.End); t = t.Add(time.Hour) {
			from, to := t, t.Add(time.Hour)
			if r.Start.After(from) {
				from = r.Start
			}
			if r.End.Before(to) {
				to = r.End
			}
			d := to.Sub(from).Seconds()
			if d <= 0 {
				continue
			}
			a := hours[t.Unix()]
			if a == nil {
				a = &acc{}
				hours[t.Unix()] = a
			}
			a.sum += r.Value * d
			a.dur += d
			a.est = a.est || r.Estimate
		}
	}

	var keys []int64
	for k, a := range hours {
		if a.dur >= 3599 && a.dur <= 3601 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return time.Time{}, nil, ""
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	first, last := keys[0], keys[len(keys)-1]
	n := int((last-first)/3600) + 1
	values = make([]*float64, n)
	flags := []byte(strings.Repeat("-", n))
	for _, k := range keys {
		a := hours[k]
		v := Round(a.sum/a.dur, 5)
		i := int((k - first) / 3600)
		values[i] = &v
		if a.est {
			flags[i] = '1'
		} else {
			flags[i] = '0'
		}
	}
	return time.Unix(first, 0).UTC(), values, string(flags)
}

// Round rounds to the given number of decimals.
func Round(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}
