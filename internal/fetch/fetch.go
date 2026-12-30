// Package fetch reads a price forecast through evcc's own tariff template.
//
// Nothing provider specific lives here. The template is rendered and its
// forecast source is run by evcc's packages, so the result is exactly the
// series an evcc installation would get with the same settings.
package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"strings"

	"forecast-comparison/internal/model"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/templates"
)

const evccModule = "github.com/evcc-io/evcc"

// Rates returns the forecast series of the named evcc tariff template.
func Rates(ctx context.Context, template string, params map[string]any) ([]model.Rate, error) {
	other := maps.Clone(params)
	if other == nil {
		other = map[string]any{}
	}
	other["template"] = template

	instance, err := templates.RenderInstance(templates.Tariff, other)
	if err != nil {
		return nil, fmt.Errorf("render template: %w", err)
	}

	raw, ok := instance.Other["forecast"]
	if !ok {
		return nil, errors.New("template has no forecast source")
	}

	var cfg plugin.Config
	if err := util.DecodeOther(raw, &cfg); err != nil {
		return nil, fmt.Errorf("forecast source: %w", err)
	}

	get, err := cfg.StringGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("forecast source: %w", err)
	}

	s, err := get()
	if err != nil {
		return nil, err
	}

	var rates api.Rates
	if err := json.Unmarshal([]byte(s), &rates); err != nil {
		return nil, fmt.Errorf("parse rates: %w", err)
	}
	rates.Sort()

	res := make([]model.Rate, 0, len(rates))
	for _, r := range rates {
		res = append(res, model.Rate{Start: r.Start, End: r.End, Value: r.Value, Estimate: r.Estimate})
	}
	return res, nil
}

// Choices returns the fixed list of values an evcc template offers for a
// parameter. It is empty when the template reads the list from the provider.
func Choices(template, param string) ([]string, error) {
	tmpl, err := templates.ByName(templates.Tariff, template)
	if err != nil {
		return nil, err
	}
	_, p := tmpl.ParamByName(param)
	return p.Choice, nil
}

// ForecastTemplates returns the names of evcc's price templates whose
// definition marks forecast slots. It is a hint for new providers, not a rule:
// a template can deliver a forecast without marking it.
func ForecastTemplates() []string {
	var res []string
	for _, tmpl := range templates.ByClass(templates.Tariff) {
		if tmpl.Group == "price" && strings.Contains(tmpl.Render, "estimate") {
			res = append(res, tmpl.Template)
		}
	}
	return res
}

// EvccVersion returns the version of the evcc module this binary was built with.
func EvccVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == evccModule {
			return dep.Version
		}
	}
	return ""
}

// Redact removes a secret from a message before it is logged or stored.
func Redact(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "***")
		}
	}
	return msg
}
