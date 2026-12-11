package migrations

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/event"
)

// RollbackCommand reverts applied migrations (`cake migrations rollback`):
// the last one, or those after a target version, a date or a count. It
// ports the plugin's RollbackCommand; an application adds it to its
// commands:
//
//	commands.Add("migrations rollback", migrations.NewRollbackCommand(source))
type RollbackCommand struct {
	console.BaseCommand
	event.Dispatcher
	source     *Source
	baseDir    string
	pluginDirs map[string]string
	// now is the clock the command times itself with.
	now func() time.Time
}

// NewRollbackCommand returns the command for the migrations of source.
func NewRollbackCommand(source *Source) *RollbackCommand {
	return &RollbackCommand{source: source, now: time.Now}
}

// SetBaseDir sets the base config directory used when writing lock files.
func (c *RollbackCommand) SetBaseDir(dir string) *RollbackCommand {
	c.baseDir = dir
	return c
}

// SetPluginDir maps plugin to its root directory for lock file dumps.
func (c *RollbackCommand) SetPluginDir(plugin, dir string) *RollbackCommand {
	if c.pluginDirs == nil {
		c.pluginDirs = map[string]string{}
	}
	c.pluginDirs[plugin] = dir
	return c
}

// Description describes the command in the help listing.
func (c *RollbackCommand) Description() string {
	return "Revert the last migration, or those after a target."
}

// BuildOptionParser defines the command's options.
func (c *RollbackCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Rollback migrations to a specific migration",
		"",
		"Reverts the last migration or optionally to a specific migration",
		"",
		"<info>migrations rollback --connection secondary</info>",
		"<info>migrations rollback --connection secondary --target 003</info>",
	).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to rollback migrations for"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "The folder where your migrations are"},
		console.OptionConfig{Name: "target", Short: "t", Help: "The target version to rollback to: a version, 0 or all for every migration, or the name of an applied migration."},
		console.OptionConfig{Name: "date", Short: "d", Help: "The date to rollback to"},
		console.OptionConfig{Name: "count", Short: "k", Help: "The number of migrations to rollback"},
		console.OptionConfig{Name: "fake", Boolean: true, Help: "Mark any migrations selected as run, but don't actually execute them"},
		console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force rollback to ignore breakpoints"},
		console.OptionConfig{Name: "dry-run", Short: "x", Boolean: true, Help: "Dump queries to stdout instead of running them."},
		console.OptionConfig{Name: "no-lock", Boolean: true, Help: "If present, no lock file will be generated after migrating"},
	)
}

// Execute dispatches Migration.beforeRollback, reverts the migrations,
// writes the lock file unless --no-lock or --dry-run is set, and dispatches
// Migration.afterRollback.
func (c *RollbackCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	ev, err := c.DispatchEvent(ctx, "Migration.beforeRollback", nil, c)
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
	code := c.executeRollback(ctx, args, io)
	_, _ = c.DispatchEvent(ctx, "Migration.afterRollback", nil, c)
	return code, nil
}

func (c *RollbackCommand) executeRollback(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) int {
	start := c.now()
	if err := c.rollback(ctx, args, io); err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}
	io.Comment(fmt.Sprintf("All Done. Took %.4fs", c.now().Sub(start).Seconds()))
	io.Out("")

	noLock, _ := args.BooleanOption("no-lock")
	dryRun, _ := args.BooleanOption("dry-run")
	if !noLock && !dryRun {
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
	return console.CodeSuccess
}

func (c *RollbackCommand) rollback(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) error {
	opt := func(name string) string {
		v, _ := args.Option(name)
		return v
	}
	name, target, date := opt("connection"), opt("target"), opt("date")
	plugin, folder := opt("plugin"), opt("source")
	fake, err := args.BooleanOption("fake")
	if err != nil {
		return err
	}
	force, err := args.BooleanOption("force")
	if err != nil {
		return err
	}
	dryRun, err := args.BooleanOption("dry-run")
	if err != nil {
		return err
	}
	count := 0
	if args.HasOption("count") {
		count, err = strconv.Atoi(opt("count"))
		if err != nil || count < 1 {
			return fmt.Errorf("%w: count must be > 0", ErrInvalidArgument)
		}
	}
	if count > 0 && date != "" {
		return fmt.Errorf("%w: can only use one of `--count` or `--date` options at a time", ErrInvalidArgument)
	}
	if target != "" && target != "0" && date != "" {
		return fmt.Errorf("%w: can only use one of `--target` or `--date` options at a time", ErrInvalidArgument)
	}
	targetMustMatch := true
	if date != "" {
		if target, err = targetFromDate(date); err != nil {
			return err
		}
		targetMustMatch = false
	}

	src, err := resolveSource(c.source, plugin, folder)
	if err != nil {
		return err
	}
	opts := Options{
		"plugin":     plugin,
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
	io.Verbose("<info>using connection</info> " + name)
	io.Verbose("<info>ordering by</info> creation time")
	if dryRun {
		io.Info("DRY-RUN mode enabled")
	}
	if fake {
		io.Out("<warning>warning</warning> performing fake rollbacks")
	}
	if count > 0 {
		return manager.RollbackByCount(ctx, count, force, fake)
	}
	return manager.Rollback(ctx, target, force, targetMustMatch, fake)
}

var digitDate = regexp.MustCompile(`^\d{4,14}$`)

// versionLayout is the time layout of a migration version.
const versionLayout = "20060102150405"

// targetFromDate turns a date written YYYY[MM[DD[HH[II[SS]]]]] into the
// version (YYYYMMDDHHIISS) that `migrations rollback --date` reverts to.
// A missing month or day is 01, a missing time 00. Like PHP's DateTime, an
// out-of-range part carries over: month 13 of 2023 is January 2024. Any
// other text is an error wrapping ErrInvalidArgument.
func targetFromDate(date string) (string, error) {
	t, ok := digitsDate(date)
	if !ok {
		return "", fmt.Errorf("%w: invalid date. Format is YYYY[MM[DD[HH[II[SS]]]]]", ErrInvalidArgument)
	}
	return t.Format(versionLayout), nil
}

// digitsDate reads a date written YYYY[MM[DD[HH[II[SS]]]]], carrying an
// out-of-range part over as PHP's DateTime does.
func digitsDate(date string) (time.Time, bool) {
	suffix := map[int]string{14: "", 12: "00", 10: "0000", 8: "000000", 6: "01000000", 4: "0101000000"}
	s, ok := suffix[len(date)]
	if !digitDate.MatchString(date) || !ok {
		return time.Time{}, false
	}
	full := date + s
	part := func(from, to int) int {
		n, _ := strconv.Atoi(full[from:to]) // digits only, checked above
		return n
	}
	return time.Date(part(0, 4), time.Month(part(4, 6)), part(6, 8), part(8, 10), part(10, 12), part(12, 14), 0, time.UTC), true
}

// dateLayouts are the written dates `migrations migrate --date` accepts
// besides the digit forms of digitsDate.
var dateLayouts = []string{"2006-01-02", "2006-01-02 15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339}

// parseMigrateDate reads the date of `migrations migrate --date`:
// YYYY-MM-DD, optionally followed by HH:MM[:SS] (after a space or a T,
// RFC 3339 with a zone included), or the digit forms of targetFromDate.
// The plugin hands the text to PHP's DateTime, which reads many more
// forms; any other text is an error wrapping ErrInvalidArgument.
func parseMigrateDate(date string) (time.Time, error) {
	if t, ok := digitsDate(date); ok {
		return t, nil
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, date); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: invalid date %q. Format is YYYY-MM-DD[ HH:MM[:SS]] or YYYY[MM[DD[HH[II[SS]]]]]", ErrInvalidArgument, date)
}
