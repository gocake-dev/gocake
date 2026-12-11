package view

import (
	"fmt"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
)

// ViewVars provides the Set / ViewBuilder / CreateView methods of CakePHP's
// ViewVarsTrait for controllers, cells, and mailers.
type ViewVars struct {
	builder   *Builder
	Name      string
	Plugin    string
	Request   *cakehttp.ServerRequest
	Response  *cakehttp.Response
	Events    *event.Manager
	Templates *Templates
}

// ViewBuilder returns the builder, creating one lazily on first access.
func (vv *ViewVars) ViewBuilder() *Builder {
	if vv.builder == nil {
		vv.builder = NewBuilder()
	}
	return vv.builder
}

// Set stores a single view variable (chainable).
func (vv *ViewVars) Set(name string, value any) *ViewVars {
	vv.ViewBuilder().SetVar(name, value)
	return vv
}

// SetMap merges data into the view variables (chainable).
func (vv *ViewVars) SetMap(data map[string]any) *ViewVars {
	vv.ViewBuilder().SetVars(data, true)
	return vv
}

// SetCombined pairs keys with vals (as CakePHP's set($keys, $vals) using
// array_combine) and merges them into the view variables.
func (vv *ViewVars) SetCombined(keys []string, vals []any) (*ViewVars, error) {
	if len(keys) != len(vals) {
		return vv, fmt.Errorf("invalid data provided for combine: keys (%d) and values (%d) require same count", len(keys), len(vals))
	}
	data := make(map[string]any, len(keys))
	for i, k := range keys {
		data[k] = vals[i]
	}
	vv.ViewBuilder().SetVars(data, true)
	return vv, nil
}

// CreateView constructs a View from the builder's current configuration. An
// optional viewClass overrides Builder.ClassName for this call.
func (vv *ViewVars) CreateView(viewClass ...string) (*View, error) {
	b := vv.ViewBuilder()
	if len(viewClass) > 0 && viewClass[0] != "" {
		b.SetClassName(viewClass[0])
	}
	if vv.Name != "" {
		b.SetName(vv.Name)
	}
	if vv.Plugin != "" {
		b.SetPlugin(vv.Plugin)
	}
	return b.BuildWith(vv.Templates, vv.Request, vv.Response, vv.Events)
}
