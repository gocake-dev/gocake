package command

import (
	"github.com/gocake-dev/gocake/bake"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
)

// AddDefaultCommands registers the standard GoCake application CLI commands on
// c and returns c for fluent chaining:
//   - version
//   - inspect
//   - server, dev (when app != nil)
//   - routes (when routes != nil)
//   - migrations migrate, migrations status, migrations rollback (when migrationSource != nil)
//   - migrations create, deploy check, deploy init, deploy run, and all bake * commands
func AddDefaultCommands(
	c *console.CommandCollection,
	app cakehttp.Application,
	routes *routing.RouteCollection,
	migrationSource *migrations.Source,
) *console.CommandCollection {
	c.Add("version", &VersionCommand{}).
		Add("inspect", NewInspectCommand(app, routes, migrationSource))
	if app != nil {
		c.Add("server", NewServerCommand(app)).
			Add("dev", NewDevCommand())
	}
	if routes != nil {
		c.Add("routes", NewRoutesCommand(routes))
	}
	if migrationSource != nil {
		c.Add("migrations migrate", migrations.NewMigrateCommand(migrationSource)).
			Add("migrations status", migrations.NewStatusCommand(migrationSource)).
			Add("migrations rollback", migrations.NewRollbackCommand(migrationSource))
	}
	c.Add("migrations create", bake.NewMigrationCommand()).
		Add("deploy check", NewDeployCheckCommand(migrationSource)).
		Add("deploy init", NewDeployInitCommand()).
		Add("deploy run", NewDeployRunCommand(migrationSource))
	return bake.AddCommands(c)
}
