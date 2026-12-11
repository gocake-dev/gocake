package migrations

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/event"
)

// SeedCommand runs database seeders (`cake migrations seed`). It ports the
// plugin's SeedCommand, firing Migration.beforeSeed and Migration.afterSeed
// events.
type SeedCommand struct {
	console.BaseCommand
	event.Dispatcher
	seeds *SeedSource
	now   func() time.Time
}

// NewSeedCommand returns the command for seeds.
func NewSeedCommand(seeds *SeedSource) *SeedCommand {
	return &SeedCommand{seeds: seeds, now: time.Now}
}

// Description describes the command in the help listing.
func (c *SeedCommand) Description() string {
	return "Seed the database with data."
}

// BuildOptionParser defines the command's options.
func (c *SeedCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Seed the database with data",
		"",
		"Runs a seeder script that can populate the database with data, or run mutations",
		"",
		"<info>migrations seed --connection secondary --seed UserSeed</info>",
		"",
		"The `--seed` option can be supplied multiple times to run more than one seed",
	).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to run seeds in"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "dry-run", Short: "x", Boolean: true, Help: "Dump queries to stdout instead of executing them"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultSeedFolder, Help: "The folder where your seeds are."},
		console.OptionConfig{Name: "seed", Multiple: true, Help: "The name of the seed that you want to run."},
	)
}

// Execute dispatches Migration.beforeSeed, runs the selected seeds, and
// dispatches Migration.afterSeed.
func (c *SeedCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	ev, err := c.DispatchEvent(ctx, "Migration.beforeSeed", nil, c)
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
	code := c.executeSeeds(ctx, args, io)
	_, _ = c.DispatchEvent(ctx, "Migration.afterSeed", nil, c)
	return code, nil
}

func (c *SeedCommand) executeSeeds(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) int {
	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	connName, _ := args.Option("connection")
	dryRun, err := args.BooleanOption("dry-run")
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}

	seeds, err := resolveSeedSource(c.seeds, plugin, folder)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}

	factory := NewManagerFactory(Options{
		"plugin":     plugin,
		"source":     folder,
		"connection": connName,
		"dry-run":    dryRun,
	})
	mgr, err := factory.CreateManager(ctx, io, nil, seeds)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}

	if dryRun {
		io.Info("DRY-RUN mode enabled")
	}
	io.Verbose("<info>using connection</info> " + connName)
	io.Verbose("<info>ordering by</info> " + mgr.Config().VersionOrder() + " time")

	selected, err := args.ArrayOption("seed")
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError
	}
	start := c.now()
	if len(selected) == 0 {
		if err := mgr.Seed(ctx, ""); err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError
		}
	} else {
		for _, name := range selected {
			for _, part := range strings.Split(name, ",") {
				trimmed := strings.TrimSpace(part)
				if trimmed == "" {
					continue
				}
				if err := mgr.Seed(ctx, trimmed); err != nil {
					io.Err("<error>" + err.Error() + "</error>")
					return console.CodeError
				}
			}
		}
	}
	io.Comment(fmt.Sprintf("All Done. Took %.4fs", c.now().Sub(start).Seconds()))
	return console.CodeSuccess
}
