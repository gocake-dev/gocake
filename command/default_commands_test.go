package command_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
)

type stubApp struct{}

func (stubApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }
func (stubApp) Handle(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse(), nil
}

func TestAddDefaultCommands(t *testing.T) {
	routes := routing.NewRouteCollection()
	source := migrations.NewSource()
	c := command.AddDefaultCommands(console.NewCommandCollection(), stubApp{}, routes, source)

	expected := []string{
		"version",
		"inspect",
		"capabilities show",
		"server",
		"dev",
		"routes",
		"migrations migrate",
		"migrations status",
		"migrations rollback",
		"migrations create",
		"deploy check",
		"deploy init",
		"deploy run",
		"bake model",
		"bake controller",
		"bake template",
		"bake all",
		"bake migration",
		"bake test",
		"bake command",
		"bake middleware",
		"bake component",
		"bake helper",
		"bake behavior",
		"bake form",
		"bake mailer",
		"bake cell",
		"bake enum",
		"bake fixture",
	}
	for _, name := range expected {
		if !c.Has(name) {
			t.Errorf("AddDefaultCommands missing command %q", name)
		}
	}

	// Optional arguments (nil app/routes/migrationSource) are skipped gracefully.
	minimal := command.AddDefaultCommands(console.NewCommandCollection(), nil, nil, nil)
	if minimal.Has("server") || minimal.Has("dev") || minimal.Has("routes") || minimal.Has("migrations migrate") {
		t.Errorf("expected nil optional commands to be omitted, got keys: %v", minimal.Keys())
	}
	if !minimal.Has("version") || !minimal.Has("inspect") || !minimal.Has("capabilities show") || !minimal.Has("bake model") ||
		!minimal.Has("deploy check") || !minimal.Has("deploy init") || !minimal.Has("deploy run") {
		t.Errorf("expected version, inspect, deploy, and bake commands to be registered, got keys: %v", minimal.Keys())
	}
}

type samplePluginMigration struct{ migrations.BaseMigration }

func (*samplePluginMigration) Change(context.Context) error { return nil }

type samplePluginCmd struct{ console.BaseCommand }

func (*samplePluginCmd) Execute(context.Context, *console.Arguments, *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}

type cliWiringPlugin struct {
	*core.BasePlugin
}

func (p *cliWiringPlugin) Migrations(src *migrations.Source) {
	src.Add(20260101000001, &samplePluginMigration{})
}

func (p *cliWiringPlugin) Console(cmds *console.CommandCollection) *console.CommandCollection {
	return cmds.Add("crm sync", &samplePluginCmd{})
}

func TestAddDefaultCommandsAutoWiresPluginMigrationsAndConsole(t *testing.T) {
	app := cakehttp.NewBaseApplication("", nil, nil)
	if err := app.AddPlugin(&cliWiringPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "CrmPlugin"}),
	}); err != nil {
		t.Fatal(err)
	}
	source := migrations.NewSource()
	cmds := command.AddDefaultCommands(console.NewCommandCollection(), app, routing.NewRouteCollection(), source)

	if _, ok := source.Plugin("CrmPlugin"); !ok {
		t.Fatal("AddDefaultCommands did not wire plugin migrations")
	}
	if !cmds.Has("crm sync") {
		t.Fatalf("AddDefaultCommands did not wire plugin console command; keys=%v", cmds.Keys())
	}
}
