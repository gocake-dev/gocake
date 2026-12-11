package migrations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gocake-dev/gocake/console"
)

// StatusCommand lists every migration as up or down (`cake migrations
// status`), in text or JSON. It ports the plugin's StatusCommand; an
// application adds it to its commands:
//
//	commands.Add("migrations status", migrations.NewStatusCommand(source))
type StatusCommand struct {
	console.BaseCommand
	source *Source
}

// NewStatusCommand returns the command for the migrations of source.
func NewStatusCommand(source *Source) *StatusCommand {
	return &StatusCommand{source: source}
}

// Description describes the command in the help listing.
func (c *StatusCommand) Description() string {
	return "List every migration and whether it has run."
}

// BuildOptionParser defines the command's options.
func (c *StatusCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"The <info>status</info> command prints a list of all migrations, along with their current status",
		"",
		"<info>migrations status -c secondary</info>",
		"<info>migrations status -c secondary  -f json</info>",
		"<info>migrations status --cleanup</info>",
		"Remove *MISSING* migrations from the phinxlog table",
	).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to check migrations status for"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "The folder where your migrations are"},
		console.OptionConfig{Name: "format", Short: "f", Default: "text", Choices: []string{"text", "json"}, Help: "The output format: text or json. Defaults to text."},
		console.OptionConfig{Name: "cleanup", Boolean: true, Help: "Remove MISSING migrations from the phinxlog table"},
	)
}

// Execute prints the status, or with --cleanup forgets the applied
// versions whose migration is missing.
func (c *StatusCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	if err := c.status(ctx, args, io); err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}

func (c *StatusCommand) status(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) error {
	name, err := args.Option("connection")
	if err != nil {
		return err
	}
	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	format, err := args.Option("format")
	if err != nil {
		return err
	}
	cleanup, err := args.BooleanOption("cleanup")
	if err != nil {
		return err
	}
	src, err := resolveSource(c.source, plugin, folder)
	if err != nil {
		return err
	}
	manager, err := NewManagerFactory(Options{
		"plugin":     plugin,
		"source":     folder,
		"connection": name,
	}).CreateManager(ctx, io, src, nil)
	if err != nil {
		return err
	}
	if cleanup {
		removed, err := manager.CleanupMissingMigrations(ctx)
		if err != nil {
			return err
		}
		if removed == 0 {
			io.Out("<info>No missing migrations to clean up.</info>")
		} else {
			io.Out(fmt.Sprintf("<info>Removed %d missing migration(s) from migration log.</info>", removed))
		}
		return nil
	}

	migrations, err := manager.Status(ctx)
	if err != nil {
		return err
	}
	if format == "json" {
		if migrations == nil {
			migrations = []MigrationStatus{}
		}
		var data []byte
		if verbose, _ := args.BooleanOption("verbose"); verbose {
			data, err = json.MarshalIndent(migrations, "", "    ")
		} else {
			data, err = json.Marshal(migrations)
		}
		if err != nil {
			return err
		}
		io.Out(string(data))
		return nil
	}
	display(migrations, io)
	return nil
}

// display prints the status as the plugin's Phinx backend does: a header
// and one line per migration, "up" or "down", its version and its name.
func display(migrations []MigrationStatus, io *console.ConsoleIo) {
	if len(migrations) == 0 {
		io.Out("")
		io.Out("There are no available migrations. Try creating one using the <info>create</info> command.")
		io.Out("")
		return
	}
	width := 0
	for _, m := range migrations {
		width = max(width, len(m.Name))
	}
	io.Out("")
	io.Out(" Status  Migration ID    Migration Name ")
	io.Out("-----------------------------------------")
	for _, m := range migrations {
		status := "   <error>down</error> "
		if m.Status == "up" {
			status = "     <info>up</info> "
		}
		name := " <error>** MISSING **</error>"
		if m.Name != "" {
			name = " <comment>" + m.Name + strings.Repeat(" ", width-len(m.Name)) + " </comment>"
		}
		if m.Missing {
			name += " <error>** MISSING **</error>"
		}
		io.Out(status + fmt.Sprintf(" %14d ", m.ID) + name)
		if m.Breakpoint {
			io.Out("         <error>BREAKPOINT SET</error>")
		}
	}
	io.Out("")
}
