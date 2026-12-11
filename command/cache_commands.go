package command

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/console"
)

// CacheListCommand lists the names of all configured cache engines
// (`cake cache list`), porting CakePHP's CacheListCommand.
type CacheListCommand struct{ Command }

// Description describes the command in the help listing.
func (c *CacheListCommand) Description() string {
	return "Show a list of configured caches."
}

// BuildOptionParser configures the parser description.
func (c *CacheListCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description())
}

// Execute prints each configured cache name prefixed with "- ".
func (c *CacheListCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	for _, engine := range cache.Configured() {
		io.Out("- " + engine)
	}
	return console.CodeSuccess, nil
}

// CacheClearCommand clears all entries in a single named cache pool
// (`cake cache clear <engine>`), porting CakePHP's CacheClearCommand.
type CacheClearCommand struct{ Command }

// Description describes the command in the help listing.
func (c *CacheClearCommand) Description() string {
	return "Clear all data in a single cache engine."
}

// BuildOptionParser defines the required `engine` argument.
func (c *CacheClearCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddArgument(console.ArgumentConfig{
		Name: "engine",
		Help: "The cache engine to clear. For example, `cake cache clear _cake_model_` will clear the model cache. " +
			"Use `cake cache list` to list available engines.",
		Required: true,
	})
}

// Execute clears the requested cache engine.
func (c *CacheClearCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("engine")
	if err != nil {
		return console.CodeError, err
	}
	io.Out("Clearing " + name)
	if _, err := cache.Pool(name); err != nil {
		io.Error(console.ErrorMessage(err))
		return 0, c.Abort(console.CodeError)
	}
	if err := cache.Clear(ctx, name); err != nil {
		io.Error(err.Error())
		return 0, c.Abort(console.CodeError)
	}
	io.Out("<success>Cleared " + name + " cache</success>")
	return console.CodeSuccess, nil
}

// CacheClearGroupCommand clears a cache group across all matching cache
// configurations, or a single named configuration
// (`cake cache clear_group <group> [config]`), porting CakePHP's
// CacheClearGroupCommand.
type CacheClearGroupCommand struct{ Command }

// Description describes the command in the help listing.
func (c *CacheClearGroupCommand) Description() string {
	return "Clear all data in a single cache group."
}

// BuildOptionParser defines the `group` and optional `config` arguments.
func (c *CacheClearGroupCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name:     "group",
			Help:     `The cache group to clear. For example, ` + "`cake cache clear_group mygroup`" + ` will clear all cache items belonging to group "mygroup".`,
			Required: true,
		}).
		AddArgument(console.ArgumentConfig{
			Name: "config",
			Help: "Name of the configuration to use. Defaults to no value which clears all cache configurations.",
		})
}

// Execute invalidates the group on each matching cache pool.
func (c *CacheClearGroupCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	group, err := args.Argument("group")
	if err != nil {
		return console.CodeError, err
	}
	groupConfigs, err := cache.GroupConfigs(group)
	if err != nil {
		io.Error(fmt.Sprintf("Cache group %q not found", group))
		return console.CodeError, nil
	}

	config, err := args.Argument("config")
	if err != nil {
		return console.CodeError, err
	}
	if config != "" {
		if _, ok := cache.GetConfig(config); !ok {
			io.Error(fmt.Sprintf("Cache config %q not found", config))
			return console.CodeError, nil
		}
	}

	for _, groupConfig := range groupConfigs[group] {
		if config != "" && config != groupConfig {
			continue
		}
		if err := cache.ClearGroup(ctx, group, groupConfig); err != nil {
			io.Error(fmt.Sprintf(
				"Error encountered clearing group %q. Was unable to clear entries for %q.",
				group, groupConfig,
			))
			return 0, c.Abort(console.CodeError)
		}
		io.Success(fmt.Sprintf("Cache %q was cleared.", groupConfig))
	}
	return console.CodeSuccess, nil
}

// CacheClearallCommand clears all configured cache engines
// (`cake cache clear_all`), porting CakePHP's CacheClearallCommand.
type CacheClearallCommand struct{ Command }

// Description describes the command in the help listing.
func (c *CacheClearallCommand) Description() string {
	return "Clear all data in all configured cache engines."
}

// BuildOptionParser configures the parser description.
func (c *CacheClearallCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description())
}

// Execute runs CacheClearCommand for every configured cache engine.
func (c *CacheClearallCommand) Execute(ctx context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	for _, engine := range cache.Configured() {
		if _, err := c.ExecuteCommand(ctx, &CacheClearCommand{}, []string{engine}, io); err != nil {
			return console.CodeError, err
		}
	}
	return console.CodeSuccess, nil
}
