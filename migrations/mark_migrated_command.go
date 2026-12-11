package migrations

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/console"
)

// MarkMigratedCommand marks migrations as applied without running them
// (`cake migrations mark_migrated`). It ports the plugin's
// MarkMigratedCommand.
type MarkMigratedCommand struct {
	console.BaseCommand
	source *Source
}

// NewMarkMigratedCommand returns the command for source.
func NewMarkMigratedCommand(source *Source) *MarkMigratedCommand {
	return &MarkMigratedCommand{source: source}
}

// Description describes the command in the help listing.
func (c *MarkMigratedCommand) Description() string {
	return "Mark one or more migrations as applied without running them."
}

// BuildOptionParser defines the command's arguments and options.
func (c *MarkMigratedCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Mark a migration as applied",
		"",
		"Can mark one or more migrations as applied without applying the changes in the migration.",
		"",
		"<info>migrations mark_migrated --connection secondary</info>",
		"Mark all migrations as applied",
		"",
		"<info>migrations mark_migrated --connection secondary --target 003</info>",
		"mark migrations as applied up to the 003",
		"",
		"<info>migrations mark_migrated --target 003 --only</info>",
		"mark only 003 as applied.",
		"",
		"<info>migrations mark_migrated --target 003 --exclude</info>",
		"mark up to 003, but not 003 as applied.",
	).AddArgument(console.ArgumentConfig{
		Name:     "version",
		Help:     "Optional version number (or 'all' / '*') to mark as migrated.",
		Required: false,
	}).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to mark migrations for"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "The folder where your migrations are"},
		console.OptionConfig{Name: "target", Short: "t", Help: "Migrations from the beginning to the provided version will be marked as applied."},
		console.OptionConfig{Name: "only", Short: "o", Boolean: true, Help: "If present, only the target migration will be marked as applied."},
		console.OptionConfig{Name: "exclude", Short: "x", Boolean: true, Help: "If present, migrations from the beginning until the target version but not including the target will be marked as applied."},
	)
}

// Execute marks the selected migrations as applied.
func (c *MarkMigratedCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	only, err := args.BooleanOption("only")
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	exclude, err := args.BooleanOption("exclude")
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	target, _ := args.Option("target")
	if (only && exclude) || ((only || exclude) && target == "") {
		io.Err("<error>You should use `--exclude` OR `--only` (not both) along with a `--target` !</error>")
		return console.CodeError, nil
	}

	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	connName, _ := args.Option("connection")
	versionArg, _ := args.Argument("version")

	src, err := resolveSource(c.source, plugin, folder)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	factory := NewManagerFactory(Options{
		"plugin":     plugin,
		"source":     folder,
		"connection": connName,
	})
	mgr, err := factory.CreateManager(ctx, io, src, nil)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	versions, err := mgr.VersionsToMark(versionArg, target, only, exclude)
	if err != nil {
		io.Err(fmt.Sprintf("<error>%s</error>", err.Error()))
		return console.CodeError, nil
	}
	lines, err := mgr.MarkVersionsAsMigrated(ctx, versions)
	for _, line := range lines {
		io.Out(line)
	}
	if err != nil {
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}
