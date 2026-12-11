package migrations

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// CacheClearCommand clears schema metadata cache entries for a connection
// (`migrations orm_cache_clear` / `orm-cache-clear`). It ports
// Migrations\Command\Phinx\CacheClear and MigrationsCacheClearCommand.
type CacheClearCommand struct {
	console.BaseCommand
}

// NewCacheClearCommand returns a CacheClearCommand.
func NewCacheClearCommand() *CacheClearCommand { return &CacheClearCommand{} }

// Description describes the command in the help listing.
func (c *CacheClearCommand) Description() string {
	return "Clear all metadata caches for the connection."
}

// BuildOptionParser defines the command's arguments and options.
func (c *CacheClearCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Clear all metadata caches for the connection. If a table name is provided, only that table will be removed.",
	).AddOption(console.OptionConfig{
		Name:    "connection",
		Short:   "c",
		Default: "default",
		Help:    "The connection to clear metadata cache data for.",
	}).AddArgument(console.ArgumentConfig{
		Name:     "name",
		Help:     "A specific table you want to clear cached data for.",
		Required: false,
	})
}

// Execute clears the schema metadata cache.
func (c *CacheClearCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, _ := args.Option("connection")
	cc, err := cachedCollectionFor(connName)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	name, _ := args.Argument("name")
	var tables []string
	if name != "" {
		tables = []string{name}
	} else {
		tables, err = cc.ListTables(ctx)
		if err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError, nil
		}
	}
	cacher := cc.Cacher()
	for _, table := range tables {
		io.Out(fmt.Sprintf("Clearing metadata cache for %s", table))
		if err := cacher.Delete(ctx, cc.CacheKey(table)); err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError, nil
		}
	}
	io.Out("<info>Cache clear complete</info>")
	return console.CodeSuccess, nil
}

// CacheBuildCommand warms schema metadata cache entries for a connection
// (`migrations orm_cache_build` / `orm-cache-build`). It ports
// Migrations\Command\Phinx\CacheBuild and MigrationsCacheBuildCommand.
type CacheBuildCommand struct {
	console.BaseCommand
}

// NewCacheBuildCommand returns a CacheBuildCommand.
func NewCacheBuildCommand() *CacheBuildCommand { return &CacheBuildCommand{} }

// Description describes the command in the help listing.
func (c *CacheBuildCommand) Description() string {
	return "Build all metadata caches for the connection."
}

// BuildOptionParser defines the command's arguments and options.
func (c *CacheBuildCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Build all metadata caches for the connection. If a table name is provided, only that table will be cached.",
	).AddOption(console.OptionConfig{
		Name:    "connection",
		Short:   "c",
		Default: "default",
		Help:    "The connection to build metadata cache data for.",
	}).AddArgument(console.ArgumentConfig{
		Name:     "name",
		Help:     "A specific table you want to refresh cached data for.",
		Required: false,
	})
}

// Execute builds the schema metadata cache.
func (c *CacheBuildCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, _ := args.Option("connection")
	cc, err := cachedCollectionFor(connName)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	name, _ := args.Argument("name")
	var tables []string
	if name != "" {
		tables = []string{name}
	} else {
		tables, err = cc.ListTables(ctx)
		if err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError, nil
		}
	}
	for _, table := range tables {
		io.Out("Building metadata cache for " + table)
		if _, err := cc.Refresh(ctx, table); err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError, nil
		}
	}
	io.Out("<info>Cache build complete</info>")
	return console.CodeSuccess, nil
}

func cachedCollectionFor(connName string) (*schema.CachedCollection, error) {
	if connName == "" {
		connName = "default"
	}
	conn, err := datasource.Get(connName)
	if err != nil {
		return nil, err
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("%w: connection %q is not a database connection", ErrInvalidArgument, connName)
	}
	desc, err := schema.CollectionFor(db)
	if err != nil {
		return nil, err
	}
	cc, ok := desc.(*schema.CachedCollection)
	if !ok {
		return nil, fmt.Errorf("%w: connection %q does not have metadata caching enabled", ErrInvalidArgument, connName)
	}
	return cc, nil
}
