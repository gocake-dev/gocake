package command_test

import (
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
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
	if !minimal.Has("version") || !minimal.Has("inspect") || !minimal.Has("bake model") ||
		!minimal.Has("deploy check") || !minimal.Has("deploy init") || !minimal.Has("deploy run") {
		t.Errorf("expected version, inspect, deploy, and bake commands to be registered, got keys: %v", minimal.Keys())
	}
}
