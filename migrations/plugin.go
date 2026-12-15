package migrations

import (
	"context"
	"maps"

	"github.com/gocake-dev/gocake/core"
)

// MigrationsPlugin is a plugin that registers database migrations under its
// own isolated plugin source so adding or upgrading a plugin never forces
// downstream applications to renumber their own SQL migrations.
type MigrationsPlugin interface {
	core.Plugin
	Migrations(src *Source)
}

// PluginMigrations iterates every plugin in plugins whose core.HookMigrations
// hook is enabled, gives each MigrationsPlugin its own isolated *Source under
// dst (via dst.AddPlugin(p.Name(), sub)), and returns dst.
//
// Each plugin's migrations run against its own schema log table
// (<plugin>_phinxlog) when invoked with Options{"plugin": p.Name()} or via
// Migrations.MigrateAll.
func PluginMigrations(plugins *core.PluginCollection, dst *Source) *Source {
	if dst == nil {
		dst = NewSource()
	}
	if plugins == nil {
		return dst
	}
	for p := range plugins.With(core.HookMigrations) {
		mp, ok := p.(MigrationsPlugin)
		if !ok {
			continue
		}
		if _, exists := dst.Plugin(p.Name()); exists {
			continue
		}
		sub := NewSource()
		mp.Migrations(sub)
		dst.AddPlugin(p.Name(), sub)
	}
	return dst
}

// MigrateAll runs the application's own pending migrations (when present) and
// then runs pending migrations for every plugin registered on the underlying
// Source, each tracked in its own <plugin>_phinxlog schema table.
func (m *Migrations) MigrateAll(ctx context.Context, opts Options) (bool, error) {
	baseOpts := Options{}
	maps.Copy(baseOpts, opts)
	delete(baseOpts, "plugin")

	if m.source != nil && len(m.source.Migrations()) > 0 {
		if ok, err := m.Migrate(ctx, baseOpts); err != nil || !ok {
			return ok, err
		}
	}
	if m.source == nil {
		return true, nil
	}
	for _, pluginName := range m.source.Plugins() {
		plugOpts := Options{}
		maps.Copy(plugOpts, baseOpts)
		plugOpts["plugin"] = pluginName
		if ok, err := m.Migrate(ctx, plugOpts); err != nil || !ok {
			return ok, err
		}
	}
	return true, nil
}
