package bake

import "github.com/gocake-dev/gocake/console"

// AddCommands registers all built-in `bake *` code-generation commands on c
// and returns c for chaining.
func AddCommands(c *console.CommandCollection) *console.CommandCollection {
	return c.
		Add("bake model", NewModelCommand()).
		Add("bake controller", NewControllerCommand()).
		Add("bake template", NewTemplateCommand()).
		Add("bake all", NewAllCommand()).
		Add("bake migration", NewMigrationCommand()).
		Add("bake test", NewTestCommand()).
		Add("bake command", NewClassCommand(CommandKind)).
		Add("bake middleware", NewClassCommand(MiddlewareKind)).
		Add("bake component", NewClassCommand(ComponentKind)).
		Add("bake helper", NewClassCommand(HelperKind)).
		Add("bake behavior", NewClassCommand(BehaviorKind)).
		Add("bake form", NewClassCommand(FormKind)).
		Add("bake mailer", NewClassCommand(MailerKind)).
		Add("bake cell", NewClassCommand(CellKind)).
		Add("bake enum", NewClassCommand(EnumKind)).
		Add("bake fixture", NewClassCommand(FixtureKind))
}
