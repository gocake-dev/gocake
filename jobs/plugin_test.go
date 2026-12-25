package jobs_test

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/jobs"
)

type sampleJobsPlugin struct {
	*core.BasePlugin
	kind string
}

func (p *sampleJobsPlugin) Jobs(reg *jobs.Registry) {
	jobs.Register(reg, p.kind, func(context.Context, map[string]any) error {
		return nil
	})
}

func TestPluginJobs(t *testing.T) {
	if reg := jobs.PluginJobs(nil, nil); reg == nil {
		t.Fatal("expected non-nil registry when nil passed")
	}

	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Bare"})); err != nil {
		t.Fatal(err)
	}
	enabled := &sampleJobsPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Billing"}),
		kind:       "billing.charge",
	}
	disabled := &sampleJobsPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{
			Name:  "Legacy",
			Hooks: map[core.Hook]bool{core.HookJobs: false},
		}),
		kind: "legacy.sync",
	}
	if err := plugins.Add(enabled); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Add(disabled); err != nil {
		t.Fatal(err)
	}

	reg := jobs.PluginJobs(plugins, jobs.NewRegistry())
	if !slices.Equal(reg.Kinds(), []string{"billing.charge"}) {
		t.Fatalf("registered kinds = %v, want [billing.charge]", reg.Kinds())
	}

	enabled.Disable(core.HookJobs)
	reg2 := jobs.PluginJobs(plugins, jobs.NewRegistry())
	if len(reg2.Kinds()) != 0 {
		t.Fatalf("registered kinds with HookJobs disabled = %v, want empty", reg2.Kinds())
	}
}
