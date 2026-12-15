package migrations

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/event"
)

// MigrateCommand applies an application's pending migrations (`cake
// migrations migrate`). It ports the plugin's MigrateCommand; an
// application adds it to its commands:
//
//	commands.Add("migrations migrate", migrations.NewMigrateCommand(source))
type MigrateCommand struct {
	console.BaseCommand
	event.Dispatcher
	source     *Source
	baseDir    string
	pluginDirs map[string]string
	// now is the clock the command times itself with.
	now func() time.Time
}

// NewMigrateCommand returns the command for the migrations of source.
func NewMigrateCommand(source *Source) *MigrateCommand {
	return &MigrateCommand{source: source, now: time.Now}
}

// SetBaseDir sets the base config directory used when writing lock files.
func (c *MigrateCommand) SetBaseDir(dir string) *MigrateCommand {
	c.baseDir = dir
	return c
}

// SetPluginDir maps plugin to its root directory for lock file dumps.
func (c *MigrateCommand) SetPluginDir(plugin, dir string) *MigrateCommand {
	if c.pluginDirs == nil {
		c.pluginDirs = map[string]string{}
	}
	c.pluginDirs[plugin] = dir
	return c
}

// Description describes the command in the help listing.
func (c *MigrateCommand) Description() string {
	return "Apply the migrations that have not run yet."
}

// BuildOptionParser defines the command's options.
func (c *MigrateCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Apply migrations to a SQL datasource",
		"",
		"Will run all available migrations, optionally up to a specific version",
		"",
		"Migrations run in version order; each one that runs is recorded in the phinxlog table, so running the command again does nothing.",
		"",
		"<info>migrations migrate --connection secondary</info>",
		"<info>migrations migrate --connection secondary --target 003</info>",
	).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to run migrations for"},
		console.OptionConfig{Name: "all", Short: "a", Boolean: true, Help: "Run application migrations and all registered plugin migrations"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use."},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "The folder where your migrations are"},
		console.OptionConfig{Name: "target", Short: "t", Help: "The version to migrate to."},
		console.OptionConfig{Name: "date", Short: "d", Help: "The date to migrate to: the migrations before it are applied (YYYY-MM-DD[ HH:MM[:SS]] or YYYY[MM[DD[HH[II[SS]]]]])."},
		console.OptionConfig{Name: "count", Short: "k", Help: "The number of migrations to run."},
		console.OptionConfig{Name: "fake", Boolean: true, Help: "Record the selected migrations as run without running them."},
		console.OptionConfig{Name: "dry-run", Short: "x", Boolean: true, Help: "Dump queries to stdout instead of executing them"},
		console.OptionConfig{Name: "no-lock", Boolean: true, Help: "If present, no lock file will be generated after migrating"},
	)
}

// Execute dispatches Migration.beforeMigrate, runs the migrations, writes
// the schema lock file unless --no-lock or --dry-run is set, and dispatches
// Migration.afterMigrate.
func (c *MigrateCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	ev, err := c.DispatchEvent(ctx, "Migration.beforeMigrate", nil, c)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	if ev.IsStopped() {
		if ok, _ := ev.Result().(bool); ok {
			return console.CodeSuccess, nil
		}
		return console.CodeError, nil
	}
	code := c.executeMigrations(ctx, args, io)
	_, _ = c.DispatchEvent(ctx, "Migration.afterMigrate", nil, c)
	return code, nil
}

func (c *MigrateCommand) executeMigrations(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) int {
	start := c.now()
	if err := c.migrate(ctx, args, io); err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}
	io.Comment(fmt.Sprintf("All Done. Took %.4fs", c.now().Sub(start).Seconds()))
	io.Out("")

	noLock, _ := args.BooleanOption("no-lock")
	dryRun, _ := args.BooleanOption("dry-run")
	if !noLock && !dryRun {
		return c.runDump(ctx, args, io)
	}
	return console.CodeSuccess
}

func (c *MigrateCommand) runDump(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) int {
	dump := NewDumpCommand()
	if c.baseDir != "" {
		dump.SetBaseDir(c.baseDir)
	}
	for p, dir := range c.pluginDirs {
		dump.SetPluginDir(p, dir)
	}
	code, err := dump.Execute(ctx, args, io)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}
	return code
}

func (c *MigrateCommand) migrate(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) error {
	name, err := args.Option("connection")
	if err != nil {
		return err
	}
	plugin, _ := args.Option("plugin")
	runAll, _ := args.BooleanOption("all")
	folder, _ := args.Option("source")
	if runAll && plugin != "" {
		return fmt.Errorf("%w: cannot use both `--all` and `--plugin`", ErrInvalidArgument)
	}
	dryRun, err := args.BooleanOption("dry-run")
	if err != nil {
		return err
	}
	var target *int64
	if args.HasOption("target") {
		raw, err := args.Option("target")
		if err != nil {
			return err
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("%w: the target %q is not a version", ErrInvalidArgument, raw)
		}
		target = &v
	}
	fake, err := args.BooleanOption("fake")
	if err != nil {
		return err
	}
	count := 0
	if args.HasOption("count") {
		raw, _ := args.Option("count")
		if count, err = strconv.Atoi(raw); err != nil || count < 1 {
			return fmt.Errorf("%w: count must be > 0", ErrInvalidArgument)
		}
	}
	date, _ := args.Option("date")
	if count > 0 && date != "" {
		return fmt.Errorf("%w: can only use one of `--count` or `--date` options at a time", ErrInvalidArgument)
	}
	if target != nil && *target != 0 && date != "" {
		return fmt.Errorf("%w: can only use one of `--target` or `--date` options at a time", ErrInvalidArgument)
	}
	var until time.Time
	if date != "" {
		if until, err = parseMigrateDate(date); err != nil {
			return err
		}
	}

	runOne := func(plugName string) error {
		src, err := resolveSource(c.source, plugName, folder)
		if err != nil {
			return err
		}
		opts := Options{
			"plugin":     plugName,
			"source":     folder,
			"connection": name,
			"dry-run":    dryRun,
		}
		if c.baseDir != "" {
			opts["base_dir"] = c.baseDir
		}
		manager, err := NewManagerFactory(opts).CreateManager(ctx, io, src, nil)
		if err != nil {
			return err
		}
		if plugName != "" {
			io.Info("Migrating plugin " + plugName)
		}
		if dryRun {
			io.Info("DRY-RUN mode enabled")
		}
		io.Verbose("<info>using connection</info> " + name)
		io.Verbose("<info>ordering by</info> creation time")
		if fake {
			io.Out("<warning>warning</warning> performing fake migrations")
		}
		if date != "" {
			return manager.MigrateToDate(ctx, until, fake)
		}
		return manager.Migrate(ctx, MigrateOptions{Target: target, Fake: fake, Count: count})
	}

	if runAll {
		if c.source != nil && len(c.source.Migrations()) > 0 {
			if err := runOne(""); err != nil {
				return err
			}
		}
		if c.source != nil {
			for _, p := range c.source.Plugins() {
				if err := runOne(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return runOne(plugin)
}
