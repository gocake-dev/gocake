package routing

import (
	"fmt"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
	"maps"
)

// RoutesPlugin is a plugin that connects routes, CakePHP's
// PluginInterface::routes. CakePHP's default runs the plugin's
// config/routes.php; Go cannot load code from a file, so the plugin
// type's Routes method plays that file's part, and a plugin without one
// connects nothing.
type RoutesPlugin interface {
	core.Plugin
	Routes(routes *RouteBuilder)
}

// PluginRoutes runs the Routes method of every plugin of plugins whose
// routes hook is enabled, in order, with routes, and returns routes:
// CakePHP's BaseApplication::pluginRoutes. An application calls it after
// connecting its own routes.
func PluginRoutes(plugins *core.PluginCollection, routes *RouteBuilder) *RouteBuilder {
	for p := range plugins.With(core.HookRoutes) {
		if r, ok := p.(RoutesPlugin); ok {
			r.Routes(routes)
		}
	}
	return routes
}

// Plugin opens a scope whose routes dispatch to the named plugin.
func (b *RouteBuilder) Plugin(name string, params map[string]string, fn func(*RouteBuilder)) *RouteBuilder {
	path := "/" + utility.Dasherize(name)
	d := maps.Clone(params)
	if d == nil {
		d = map[string]string{}
	}
	if val, ok := d["path"]; ok {
		path = val
		delete(d, "path")
	}
	d["plugin"] = name
	return b.Scope(path, d, fn)
}

// LoadPlugin connects a loaded plugin's routes now and disables its later automatic routes hook.
func (b *RouteBuilder) LoadPlugin(plugins *core.PluginCollection, name string) error {
	if !plugins.Has(name) {
		return fmt.Errorf("%w: plugin %q could not be found", core.ErrMissingPlugin, name)
	}
	p, err := plugins.Get(name)
	if err != nil {
		return err
	}
	if r, ok := p.(RoutesPlugin); ok {
		r.Routes(b)
	}
	p.Disable(core.HookRoutes)
	return nil
}
