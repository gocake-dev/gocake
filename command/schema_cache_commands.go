package command

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// SchemaCacheBuildCommand refreshes cached table metadata for a database
// connection (`cake schema_cache build [-c connection] [name]`), porting
// CakePHP's SchemacacheBuildCommand.
type SchemaCacheBuildCommand struct{ Command }

// Description describes the command in the help listing.
func (c *SchemaCacheBuildCommand) Description() string {
	return "Build all metadata caches for the connection."
}

// BuildOptionParser defines --connection/-c and optional `name` argument.
func (c *SchemaCacheBuildCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description() + "\n\nIf a table name is provided, only that table will be cached.").
		AddOption(console.OptionConfig{
			Name:    "connection",
			Short:   "c",
			Help:    "The connection to build/clear metadata cache data for.",
			Default: "default",
		}).
		AddArgument(console.ArgumentConfig{
			Name: "name",
			Help: "A specific table you want to refresh cached data for.",
		})
}

// Execute builds schema metadata cache entries for the connection.
func (c *SchemaCacheBuildCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, err := args.Option("connection")
	if err != nil {
		return console.CodeError, err
	}
	sc, err := schemaCacheFor(connName)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	tableName, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	tables, err := sc.Build(ctx, tableName)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	for _, table := range tables {
		io.Verbose(fmt.Sprintf("Cached `%s`", table))
	}
	io.Out("<success>Cache build complete</success>")
	return console.CodeSuccess, nil
}

// SchemaCacheClearCommand clears cached table metadata for a database
// connection (`cake schema_cache clear [-c connection] [name]`), porting
// CakePHP's SchemacacheClearCommand.
type SchemaCacheClearCommand struct{ Command }

// Description describes the command in the help listing.
func (c *SchemaCacheClearCommand) Description() string {
	return "Clear all metadata caches for the connection."
}

// BuildOptionParser defines --connection/-c and optional `name` argument.
func (c *SchemaCacheClearCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description() + "\n\nIf a table name is provided, only that table will be removed.").
		AddOption(console.OptionConfig{
			Name:    "connection",
			Short:   "c",
			Help:    "The connection to build/clear metadata cache data for.",
			Default: "default",
		}).
		AddArgument(console.ArgumentConfig{
			Name: "name",
			Help: "A specific table you want to clear cached data for.",
		})
}

// Execute clears schema metadata cache entries for the connection.
func (c *SchemaCacheClearCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, err := args.Option("connection")
	if err != nil {
		return console.CodeError, err
	}
	sc, err := schemaCacheFor(connName)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	tableName, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	tables, err := sc.Clear(ctx, tableName)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	for _, table := range tables {
		io.Verbose(fmt.Sprintf("Cleared `%s`", table))
	}
	io.Out("<success>Cache clear complete</success>")
	return console.CodeSuccess, nil
}

func schemaCacheFor(connName string) (*schema.Cache, error) {
	raw, err := datasource.Get(connName)
	if err != nil {
		return nil, err
	}
	conn, ok := raw.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("connection `%s` is not a *database.Connection", connName)
	}
	return schema.NewCache(conn)
}
