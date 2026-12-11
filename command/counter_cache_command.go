package command

import (
	"context"
	"strconv"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/orm"
)

// CounterCacheCommand recomputes counter cache columns for a model whose table
// has orm.CounterCacheBehavior attached (`cake counter_cache <model>`),
// porting CakePHP's CounterCacheCommand.
type CounterCacheCommand struct{ Command }

// Description describes the command in the help listing.
func (c *CounterCacheCommand) Description() string {
	return "Update counter cache for a model."
}

// BuildOptionParser defines the required model argument and --assoc, --limit,
// --page options.
func (c *CounterCacheCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name:     "model",
			Help:     "The model to update the counter cache for.",
			Required: true,
		}).
		AddOptions(
			console.OptionConfig{
				Name:  "assoc",
				Short: "a",
				Help:  "The association to update the counter cache for. By default all associations are updated.",
			},
			console.OptionConfig{
				Name:  "limit",
				Short: "l",
				Help:  "The number of records to update per page/iteration",
			},
			console.OptionConfig{
				Name:  "page",
				Short: "p",
				Help:  "The page/iteration number. By default all records will be updated one page at a time.",
			},
		)
}

type behaviorLookup interface {
	HasBehavior(name string) bool
	GetBehavior(name string) (orm.Behavior, error)
}

// Execute fetches the requested model table and updates its CounterCache.
func (c *CounterCacheCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	model, err := args.Argument("model")
	if err != nil {
		return console.CodeError, err
	}
	repo, err := c.FetchTable(model)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	bt, ok := repo.(behaviorLookup)
	if !ok || !bt.HasBehavior("CounterCache") {
		io.Error("The specified model does not have the CounterCache behavior attached.")
		return console.CodeError, nil
	}

	raw, err := bt.GetBehavior("CounterCache")
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	cc, ok := raw.(*orm.CounterCacheBehavior)
	if !ok {
		io.Error("The specified model does not have the CounterCache behavior attached.")
		return console.CodeError, nil
	}

	assoc, _ := args.Option("assoc")
	var limit, page int
	if args.HasOption("limit") {
		if s, err := args.Option("limit"); err == nil && s != "" {
			limit, _ = strconv.Atoi(s)
		}
	}
	if args.HasOption("page") {
		if s, err := args.Option("page"); err == nil && s != "" {
			page, _ = strconv.Atoi(s)
		}
	}

	if err := cc.UpdateCounterCache(ctx, assoc, limit, page); err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	io.Success("Counter cache updated successfully.")
	return console.CodeSuccess, nil
}
