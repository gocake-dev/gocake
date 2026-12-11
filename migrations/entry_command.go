package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/console"
)

// EntryCommand is the `migrations` entry-point command that prints help and
// lists available migrations subcommands. It ports Migrations\Command\EntryCommand.
type EntryCommand struct {
	console.BaseCommand
	commands *console.CommandCollection
}

var _ console.CommandCollectionAware = (*EntryCommand)(nil)

// NewEntryCommand returns an EntryCommand.
func NewEntryCommand() *EntryCommand { return &EntryCommand{} }

// SetCommandCollection implements console.CommandCollectionAware.
func (c *EntryCommand) SetCommandCollection(commands *console.CommandCollection) {
	c.commands = commands
}

// Description describes the command in the help listing.
func (c *EntryCommand) Description() string {
	return "Manage database migrations and seeds."
}

// BuildOptionParser configures the entry command's parser and help text,
// listing every registered `migrations *` subcommand.
func (c *EntryCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	lines := []string{
		"Migrations provides commands for managing your application's database schema and initial data.",
		"",
		"Using <info>builtin</info> backend.",
	}
	if c.commands != nil {
		var names []string
		for _, name := range c.commands.Keys() {
			if strings.HasPrefix(name, "migrations ") {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		if len(names) > 0 {
			lines = append(lines, "", "Available commands:")
			for _, name := range names {
				lines = append(lines, " - "+name)
			}
		}
	}
	return p.SetDescription(lines...).AddArgument(console.ArgumentConfig{
		Name:     "subcommand",
		Help:     "The migrations subcommand to run.",
		Required: false,
	})
}

// Execute reports a missing or unknown subcommand.
func (c *EntryCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	if sub, err := args.ArgumentAt(0); err == nil && sub != "" {
		io.Err(fmt.Sprintf("<error>Could not find migrations command named `%s`. Run `migrations --help` to get a list of commands.</error>", sub))
		return console.CodeError, nil
	}
	io.Err("<warning>No command provided. Run `migrations --help` to get a list of commands.</warning>")
	return console.CodeError, nil
}

// RegisterCommands adds every built-in migrations command to commands (the
// Go counterpart of MigrationsPlugin::console).
func RegisterCommands(commands *console.CommandCollection, source *Source, seeds *SeedSource) *console.CommandCollection {
	return commands.
		Add("migrations", NewEntryCommand()).
		Add("migrations migrate", NewMigrateCommand(source)).
		Add("migrations rollback", NewRollbackCommand(source)).
		Add("migrations status", NewStatusCommand(source)).
		Add("migrations mark_migrated", NewMarkMigratedCommand(source)).
		Add("migrations seed", NewSeedCommand(seeds)).
		Add("migrations dump", NewDumpCommand()).
		Add("migrations orm_cache_clear", NewCacheClearCommand()).
		Add("migrations orm_cache_build", NewCacheBuildCommand())
}
