package realtime

import "github.com/gocake-dev/gocake/core"

// RealtimePlugin is a plugin that registers realtime subscriptions or topic
// handlers on a Hub when core.HookRealtime is enabled.
type RealtimePlugin interface {
	core.Plugin
	Realtime(hub *Hub)
}

// PluginRealtime iterates every plugin in plugins whose core.HookRealtime hook
// is enabled, invoking Realtime(hub) on each RealtimePlugin, and returns hub
// (creating a new Hub if hub is nil).
func PluginRealtime(plugins *core.PluginCollection, hub *Hub) *Hub {
	if hub == nil {
		hub = NewHub()
	}
	if plugins == nil {
		return hub
	}
	for p := range plugins.With(core.HookRealtime) {
		if rp, ok := p.(RealtimePlugin); ok {
			rp.Realtime(hub)
		}
	}
	return hub
}
