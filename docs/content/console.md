---
title: "Console & Built-in Commands"
linkTitle: "Console"
group: "The Basics"
weight: 30
description: "Building CLI commands with console.OptionParser, Arguments, ConsoleIo, built-in framework commands, and consoletest."
---

The packages `github.com/gocake-dev/gocake/console`,
`github.com/gocake-dev/gocake/command`, and
`github.com/gocake-dev/gocake/console/consoletest` port CakePHP 5's
`Cake\Console` and `Cake\Command` layers.

| CakePHP | gocake |
|---|---|
| `class GreetCommand extends Command` | `type GreetCommand struct { console.BaseCommand }` |
| `ConsoleOptionParser` | `console.OptionParser` |
| `Arguments` / `ConsoleIo` | `console.Arguments` / `console.ConsoleIo` |
| `CommandRunner` | `console.NewCommandRunner(app, "cake")` |
| `Cake\Command\*` | `github.com/gocake-dev/gocake/command` |
| `StubConsoleOutput` / `StubConsoleInput` | `github.com/gocake-dev/gocake/console/consoletest` |

## Writing and registering a command

Embed `console.BaseCommand`, declare arguments and options in
`BuildOptionParser`, implement `Execute`, and register both custom and built-in
commands (`command.NewServerCommand`, `command.NewRoutesCommand`,
`command.NewCacheClearCommand`, `command.NewI18nCommand`, `command.NewPlugin*Command`)
in `Console(*console.CommandCollection)`:

```go
// GreetCommand greets the named user from the command line.
type GreetCommand struct {
	console.BaseCommand
}

// BuildOptionParser registers the required name argument and --loud option.
func (c *GreetCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	p.SetDescription("Greet a user.")
	p.AddArgument(console.ArgumentConfig{Name: "name", Help: "Person to greet", Required: true})
	p.AddOption(console.OptionConfig{Name: "loud", Short: "l", Boolean: true, Help: "Uppercase greeting"})
	return p
}

// Execute writes the greeting to io.
func (c *GreetCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	msg := "Hello, " + name
	if loud, _ := args.BooleanOption("loud"); loud {
		msg += "!"
	}
	io.Out(msg)
	return console.CodeSuccess, nil
}

// App registers GreetCommand alongside built-in framework commands.
type App struct{}

// Console attaches GreetCommand and the built-in plugin list command.
func (App) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("greet", &GreetCommand{}).
		Add("plugin loaded", command.NewPluginLoadedCommand(core.NewPluginCollection(nil)))
}
```

## Registering All Default Application Commands

Use `command.AddDefaultCommands` to register `version`, `server`, `routes`,
`migrations migrate`/`status`/`rollback`/`create`, and every `bake *` command
in a single call:

```go
// RegisterDefaultCommands registers version, server, routes, migrations, and
// all bake * commands alongside application commands in one call.
func RegisterDefaultCommands(c *console.CommandCollection, app cakehttp.Application, routes *routing.RouteCollection, src *migrations.Source) *console.CommandCollection {
	return command.AddDefaultCommands(c, app, routes, src).
		Add("greet", &GreetCommand{})
}
```
