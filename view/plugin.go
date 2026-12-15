package view

import (
	"io/fs"

	"github.com/gocake-dev/gocake/core"
)

// TemplatesPlugin is a plugin that ships embedded templates (typically an
// embed.FS sub-rooted at templates/). Application overrides placed under
// templates/plugin/<PluginName>/... automatically take precedence over the
// plugin's embedded templates.
type TemplatesPlugin interface {
	core.Plugin
	Templates() fs.FS
}

// CellsPlugin is an optional sibling interface for plugins that register
// view cells when core.HookTemplates is enabled.
type CellsPlugin interface {
	core.Plugin
	Cells(t *Templates)
}

// SlotsPlugin is an optional sibling interface for plugins that contribute
// UI fragments to named template slots when core.HookTemplates is enabled.
type SlotsPlugin interface {
	core.Plugin
	Slots(t *Templates)
}

// PluginTemplates iterates every plugin in plugins whose core.HookTemplates
// hook is enabled, registering each TemplatesPlugin's template filesystem on t
// via t.AddPluginTemplates(p.Name(), fsys) and invoking any CellsPlugin or
// SlotsPlugin hooks.
func PluginTemplates(plugins *core.PluginCollection, t *Templates) *Templates {
	if plugins == nil || t == nil {
		return t
	}
	for p := range plugins.With(core.HookTemplates) {
		if tp, ok := p.(TemplatesPlugin); ok {
			if fsys := tp.Templates(); fsys != nil {
				t.AddPluginTemplates(p.Name(), fsys)
			}
		}
		if cp, ok := p.(CellsPlugin); ok {
			cp.Cells(t)
		}
		if sp, ok := p.(SlotsPlugin); ok {
			sp.Slots(t)
		}
	}
	return t
}
