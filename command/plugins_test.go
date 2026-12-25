package command_test

import (
	"context"
	"html/template"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/realtime"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

type fullStackPlugin struct {
	*core.BasePlugin
	bootstrapped  bool
	eventFired    bool
	realtimeWired bool
}

func (p *fullStackPlugin) Bootstrap(_ context.Context, _ *core.PluginCollection) error {
	p.bootstrapped = true
	return nil
}

func (p *fullStackPlugin) Services(_ context.Context, c *core.Container) error {
	core.ProvideShared[string](c, "audit.tag", func(context.Context, *core.Container) (string, error) {
		return "enabled", nil
	})
	return nil
}

func (p *fullStackPlugin) Events(em *event.Manager) *event.Manager {
	em.On("Audit.ping", event.Func(func(context.Context, *event.Event) error {
		p.eventFired = true
		return nil
	}))
	return em
}

func (p *fullStackPlugin) Routes(rb *routing.RouteBuilder) {
	rb.Connect("/audit", map[string]string{"controller": "Audit", "action": "index"}, routing.RouteOptions{})
}

func (p *fullStackPlugin) Templates() fs.FS {
	return fstest.MapFS{"Audit/index.html": {Data: []byte("<p>audit</p>")}}
}

func (p *fullStackPlugin) Slots(t *view.Templates) {
	t.RegisterSlot("scaffold.view.sidebar", view.SlotContribution{
		Render: func(context.Context, *view.View, ...any) (template.HTML, error) {
			return "<aside>audit</aside>", nil
		},
	})
}

func (p *fullStackPlugin) Migrations(src *migrations.Source) {
	src.Add(20260101000002, &samplePluginMigration{})
}

func (p *fullStackPlugin) Permissions(reg *authorization.PermissionRegistry) {
	reg.Register(authorization.PermissionDef{Key: "audit.view", Group: "Audit", Label: "View Audit"})
}

func (p *fullStackPlugin) Jobs(reg *jobs.Registry) {
	jobs.Register(reg, "audit.export", func(context.Context, map[string]any) error { return nil })
}

func (p *fullStackPlugin) Realtime(hub *realtime.Hub) {
	p.realtimeWired = hub != nil
}

func (p *fullStackPlugin) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req)
	}))
}

func (p *fullStackPlugin) Console(cmds *console.CommandCollection) *console.CommandCollection {
	return cmds.Add("audit prune", &samplePluginCmd{})
}

func TestWirePluginsFullStackAndIdempotentWithAddDefaultCommands(t *testing.T) {
	ctx := context.Background()
	app := cakehttp.NewBaseApplication("", nil, nil)
	plug := &fullStackPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Audit"})}
	if err := app.AddPlugin(plug); err != nil {
		t.Fatal(err)
	}

	routes := routing.NewRouteCollection()
	templates := view.NewTemplates(fstest.MapFS{}, false)
	migSource := migrations.NewSource()
	perms := authorization.NewPermissionRegistry()
	jobReg := jobs.NewRegistry()
	hub := realtime.NewHub()
	defer func() { _ = hub.Close() }()
	mw := cakehttp.NewMiddlewareQueue()
	cmds := console.NewCommandCollection()
	container := core.NewContainer(nil)
	em := event.NewManager()

	if err := command.WirePlugins(ctx, app.Plugins(), command.PluginTargets{
		Container:   container,
		Events:      em,
		Routes:      routes,
		Templates:   templates,
		Migrations:  migSource,
		Permissions: perms,
		Jobs:        jobReg,
		Realtime:    hub,
		Middleware:  mw,
		Commands:    cmds,
	}); err != nil {
		t.Fatalf("WirePlugins: %v", err)
	}

	if !plug.bootstrapped {
		t.Error("plugin Bootstrap did not run")
	}
	if v, err := core.Service[string](ctx, container, "audit.tag"); err != nil || v != "enabled" {
		t.Errorf("container service = %q, %v", v, err)
	}
	if err := em.Dispatch(ctx, event.New("Audit.ping", nil, nil)); err != nil || !plug.eventFired {
		t.Errorf("event not wired: fired=%v err=%v", plug.eventFired, err)
	}
	if _, err := routes.Parse("/audit", "GET", nil); err != nil {
		t.Errorf("plugin route /audit not registered: %v", err)
	}
	if !templates.HasSlot("scaffold.view.sidebar") {
		t.Error("plugin slot not registered")
	}
	if _, ok := migSource.Plugin("Audit"); !ok {
		t.Error("plugin migrations not registered")
	}
	if !perms.Has("audit.view") {
		t.Error("plugin permissions not registered")
	}
	if !jobReg.Has("audit.export") {
		t.Error("plugin jobs not registered")
	}
	if !plug.realtimeWired {
		t.Error("plugin realtime not wired")
	}
	if mw.Count() != 1 {
		t.Errorf("middleware count = %d, want 1", mw.Count())
	}
	if !cmds.Has("audit prune") {
		t.Error("plugin console command not registered")
	}

	// Calling AddDefaultCommands afterward must not panic on already-registered plugin migrations.
	command.AddDefaultCommands(cmds, app, routes, migSource)
	if !cmds.Has("migrations migrate") || !cmds.Has("audit prune") {
		t.Errorf("AddDefaultCommands after WirePlugins missing commands: %v", cmds.Keys())
	}
}
