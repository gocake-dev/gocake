package jobs

import "github.com/gocake-dev/gocake/core"

// JobsPlugin is a plugin that registers background job handlers when
// core.HookJobs is enabled.
type JobsPlugin interface {
	core.Plugin
	Jobs(reg *Registry)
}

// PluginJobs iterates every plugin in plugins whose core.HookJobs hook is
// enabled, invoking Jobs(reg) on each JobsPlugin, and returns reg (creating a
// new Registry if reg is nil).
func PluginJobs(plugins *core.PluginCollection, reg *Registry) *Registry {
	if reg == nil {
		reg = NewRegistry()
	}
	if plugins == nil {
		return reg
	}
	for p := range plugins.With(core.HookJobs) {
		if jp, ok := p.(JobsPlugin); ok {
			jp.Jobs(reg)
		}
	}
	return reg
}
