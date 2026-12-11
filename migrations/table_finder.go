package migrations

import (
	"context"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
)

// TableFinder discovers which database tables belong to an application or
// plugin for schema dumps, snapshots and diffs. It ports
// Migrations\Util\TableFinder.
type TableFinder struct {
	connection string
}

// NewTableFinder returns a TableFinder for connection.
func NewTableFinder(connection string) *TableFinder {
	if connection == "" {
		connection = "default"
	}
	return &TableFinder{connection: connection}
}

// FetchTableNames returns every non-view table name in collection.
func (f *TableFinder) FetchTableNames(ctx context.Context, collection schema.Describer) ([]string, error) {
	return collection.ListTablesWithoutViews(ctx)
}

// TableFinderOptions filters the tables returned by TableNames.
type TableFinderOptions struct {
	// Skip lists table names to exclude in addition to phinxlog tables.
	Skip []string
	// Only, when non-empty, restricts results to these table names (used
	// for plugin table-class filtering).
	Only []string
}

// TableNames returns the tables of collection suitable for dumping or
// baking, excluding phinxlog / *_phinxlog tables and any skipped tables.
func (f *TableFinder) TableNames(ctx context.Context, collection schema.Describer, opts TableFinderOptions) ([]string, error) {
	all, err := f.FetchTableNames(ctx, collection)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, name := range all {
		if isPhinxlogTable(name) {
			continue
		}
		if slices.Contains(opts.Skip, name) {
			continue
		}
		if len(opts.Only) > 0 && !slices.Contains(opts.Only, name) {
			continue
		}
		out = append(out, name)
	}
	return out, nil
}

func isPhinxlogTable(name string) bool {
	return name == DefaultSchemaTable ||
		strings.HasSuffix(name, "_"+DefaultSchemaTable) ||
		name == DefaultSchemaTable+"_lock" ||
		strings.HasSuffix(name, "_"+DefaultSchemaTable+"_lock")
}
