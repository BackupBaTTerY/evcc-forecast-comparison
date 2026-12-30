// Package registry reads the list of providers and bidding zones.
package registry

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Consent states of a provider.
const (
	Granted  = "granted"
	Pending  = "pending"
	Declined = "declined"
)

// Provider is one evcc tariff template that delivers a price forecast.
type Provider struct {
	ID        string            `yaml:"id" json:"id"`
	Name      string            `yaml:"name" json:"name"`
	URL       string            `yaml:"url" json:"url"`
	Template  string            `yaml:"template" json:"template"`
	ZoneParam string            `yaml:"zone_param" json:"-"`
	Params    map[string]any    `yaml:"params" json:"-"`
	Key       Key               `yaml:"key" json:"key"`
	Horizon   Horizon           `yaml:"horizon" json:"horizon"`
	Currency  map[string]string `yaml:"zone_currency" json:"zone_currency,omitempty"`
	Consent   Consent           `yaml:"consent" json:"consent"`
	Note      string            `yaml:"note" json:"note,omitempty"`
	Zones     map[string]string `yaml:"zones" json:"-"`
}

// Key describes how a provider's key reaches the fetch run.
type Key struct {
	Param    string `yaml:"param" json:"-"`
	Env      string `yaml:"env" json:"-"`
	Required bool   `yaml:"required" json:"required"`
	PerZone  bool   `yaml:"per_zone" json:"per_zone,omitempty"`
}

// Horizon is the forecast length a provider states, in hours. Zero is unknown.
type Horizon struct {
	FreeHours int `yaml:"free_hours" json:"free_hours"`
	KeyHours  int `yaml:"key_hours" json:"key_hours"`
}

// Consent records whether a provider agreed to be compared.
type Consent struct {
	Status string `yaml:"status" json:"status"`
	Date   string `yaml:"date" json:"date,omitempty"`
	Ref    string `yaml:"ref" json:"ref,omitempty"`
	Note   string `yaml:"note" json:"note,omitempty"`
}

// Zone is a bidding zone.
type Zone struct {
	ID      string `yaml:"id" json:"id"`
	Country string `yaml:"country" json:"country"`
}

// Registry is the content of providers.yaml and zones.yaml.
type Registry struct {
	Providers   []Provider
	NotCompared map[string]string // evcc templates left out on purpose, with the reason
	Zones       []Zone
	Countries   map[string]map[string]string
}

// Load reads both files.
func Load(providersFile, zonesFile string) (*Registry, error) {
	var p struct {
		Providers   []Provider        `yaml:"providers"`
		NotCompared map[string]string `yaml:"not_compared"`
	}
	if err := readYAML(providersFile, &p); err != nil {
		return nil, err
	}

	var z struct {
		Countries map[string]map[string]string `yaml:"countries"`
		Zones     []Zone                       `yaml:"zones"`
	}
	if err := readYAML(zonesFile, &z); err != nil {
		return nil, err
	}

	r := &Registry{Providers: p.Providers, NotCompared: p.NotCompared, Zones: z.Zones, Countries: z.Countries}
	return r, r.validate()
}

func readYAML(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

func (r *Registry) validate() error {
	known := map[string]bool{}
	for _, z := range r.Zones {
		if known[z.ID] {
			return fmt.Errorf("zone %s listed twice", z.ID)
		}
		if _, ok := r.Countries[z.Country]; !ok {
			return fmt.Errorf("zone %s: unknown country %s", z.ID, z.Country)
		}
		known[z.ID] = true
	}

	ids := map[string]bool{}
	for i := range r.Providers {
		p := &r.Providers[i]
		if p.ID == "" || p.Template == "" {
			return fmt.Errorf("provider %d: id and template are required", i+1)
		}
		if ids[p.ID] {
			return fmt.Errorf("provider %s listed twice", p.ID)
		}
		ids[p.ID] = true

		switch p.Consent.Status {
		case Granted, Pending, Declined:
		case "":
			p.Consent.Status = Pending
		default:
			return fmt.Errorf("provider %s: unknown consent status %q", p.ID, p.Consent.Status)
		}

		for zone := range p.Zones {
			if !known[zone] {
				return fmt.Errorf("provider %s: unknown zone %s", p.ID, zone)
			}
		}
	}
	return nil
}

// Provider returns the provider with the given id.
func (r *Registry) Provider(id string) *Provider {
	for i := range r.Providers {
		if r.Providers[i].ID == id {
			return &r.Providers[i]
		}
	}
	return nil
}

// ZoneIDs returns the provider's zones in a stable order.
func (p *Provider) ZoneIDs() []string {
	ids := make([]string, 0, len(p.Zones))
	for id := range p.Zones {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Unit returns the unit of the provider's prices in a zone.
func (p *Provider) Unit(zone string) string {
	if c := p.Currency[zone]; c != "" {
		return c + "/kWh"
	}
	return "EUR/kWh"
}

// KeyEnv returns the name of the environment variable that holds the key.
func (p *Provider) KeyEnv(zone string) string {
	if p.Key.Env == "" {
		return ""
	}
	if p.Key.PerZone {
		return p.Key.Env + "_" + strings.ToUpper(strings.NewReplacer("-", "_").Replace(zone))
	}
	return p.Key.Env
}
