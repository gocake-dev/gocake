package realtime_test

import (
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/realtime"
)

type sampleRealtimePlugin struct {
	*core.BasePlugin
	seen *[]string
}

func (p *sampleRealtimePlugin) Realtime(hub *realtime.Hub) {
	if hub != nil && p.seen != nil {
		*p.seen = append(*p.seen, p.Name())
	}
}

func TestPluginRealtime(t *testing.T) {
	autoHub := realtime.PluginRealtime(nil, nil)
	if autoHub == nil {
		t.Fatal("expected non-nil hub when nil passed")
	}
	_ = autoHub.Close()

	var seen []string
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Bare"})); err != nil {
		t.Fatal(err)
	}
	chat := &sampleRealtimePlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Chat"}),
		seen:       &seen,
	}
	disabled := &sampleRealtimePlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{
			Name:  "Muted",
			Hooks: map[core.Hook]bool{core.HookRealtime: false},
		}),
		seen: &seen,
	}
	if err := plugins.Add(chat); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Add(disabled); err != nil {
		t.Fatal(err)
	}

	hub := realtime.NewHub()
	defer func() { _ = hub.Close() }()

	if got := realtime.PluginRealtime(plugins, hub); got != hub {
		t.Fatalf("PluginRealtime returned %p, want %p", got, hub)
	}
	if !slices.Equal(seen, []string{"Chat"}) {
		t.Fatalf("wired realtime plugins = %v, want [Chat]", seen)
	}

	seen = nil
	chat.Disable(core.HookRealtime)
	realtime.PluginRealtime(plugins, hub)
	if len(seen) != 0 {
		t.Fatalf("wired realtime plugins with HookRealtime disabled = %v, want empty", seen)
	}
}
