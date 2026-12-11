package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
)

// foreignKeyDescriber is a schema dialect that reads a table's foreign keys.
type foreignKeyDescriber interface {
	DescribeForeignKeys(ctx context.Context, table string) ([]schema.ForeignKey, error)
}

// indexDescriber is a schema dialect that reads a table's indexes.
type indexDescriber interface {
	DescribeIndexes(ctx context.Context, table string) ([]schema.Index, error)
}

// primaryKey returns the table's primary key, or false when it has none.
func primaryKey(ctx context.Context, d indexDescriber, table string) (schema.Index, bool, error) {
	indexes, err := d.DescribeIndexes(ctx, table)
	if err != nil {
		return schema.Index{}, false, err
	}
	for _, ix := range indexes {
		if ix.Type == schema.ConstraintPrimary {
			return ix, true, nil
		}
	}
	return schema.Index{}, false, nil
}

// keyColumnsEqual reports whether a key's columns are exactly columns, in
// order, compared case-insensitively when fold is set.
func keyColumnsEqual(key, columns []string, fold bool) bool {
	if fold {
		return slices.EqualFunc(key, columns, strings.EqualFold)
	}
	return slices.Equal(key, columns)
}

// foreignKeyNamesOn returns the names of the table's foreign keys on
// exactly columns (keyColumnsEqual; the plugin's
// getDropForeignKeyByColumnsInstructions). None is an error wrapping
// ErrInvalidArgument.
func foreignKeyNamesOn(ctx context.Context, d foreignKeyDescriber, table string, columns []string, fold bool) ([]string, error) {
	keys, err := d.DescribeForeignKeys(ctx, table)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, key := range keys {
		if keyColumnsEqual(key.Columns, columns, fold) {
			names = append(names, key.Name)
		}
	}
	if len(names) == 0 {
		shown := columns
		if fold {
			shown = lowerAll(columns)
		}
		return nil, fmt.Errorf("%w: No foreign key on column(s) `%s` exists", ErrInvalidArgument, strings.Join(shown, ", "))
	}
	return names, nil
}

// dropForeignKeyInstructions is the MySQL and PostgreSQL
// getDropForeignKeyInstructions: the ALTER clause drop makes of the key's
// name or, for a key without one, of every key on exactly its columns.
func dropForeignKeyInstructions(ctx context.Context, d foreignKeyDescriber, table string, fk *ForeignKey, fold bool, drop func(name string) string) (alterInstructions, error) {
	names := []string{fk.Name()}
	if fk.Name() == "" {
		var err error
		if names, err = foreignKeyNamesOn(ctx, d, table, fk.Columns(), fold); err != nil {
			return alterInstructions{}, err
		}
	}
	var ins alterInstructions
	for _, name := range names {
		ins.alter = append(ins.alter, drop(name))
	}
	return ins, nil
}

// foreignKeyMatch says how hasForeignKey compares.
type foreignKeyMatch struct {
	// fold compares column names case-insensitively.
	fold bool
	// orColumns also matches a key on the columns when a constraint name
	// is given (SQLite); otherwise a name is looked up alone (MySQL,
	// PostgreSQL).
	orColumns bool
}

// hasForeignKey is the plugin's hasForeignKey of the three adapters: a key
// matches by its constraint name (exactly) or by covering exactly columns,
// in order, as match says.
func hasForeignKey(ctx context.Context, d foreignKeyDescriber, table string, columns []string, constraint string, match foreignKeyMatch) (bool, error) {
	keys, err := d.DescribeForeignKeys(ctx, table)
	if err != nil {
		return false, err
	}
	for _, key := range keys {
		if constraint != "" && key.Name == constraint {
			return true, nil
		}
		if (constraint == "" || match.orColumns) && keyColumnsEqual(key.Columns, columns, match.fold) {
			return true, nil
		}
	}
	return false, nil
}

func lowerAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.ToLower(n)
	}
	return out
}

// quoteAll quotes each name with quote and joins them with sep.
func quoteAll(names []string, quote func(string) string, sep string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quote(n)
	}
	return strings.Join(quoted, sep)
}

// referencedTableName is the name of the table a foreign key points to; a
// key without one is an error wrapping ErrInvalidArgument.
func referencedTableName(fk *ForeignKey) (string, error) {
	if fk.ReferencedTable() == nil {
		return "", fmt.Errorf("%w: foreign key on (%s) has no referenced table", ErrInvalidArgument, strings.Join(fk.Columns(), ", "))
	}
	return fk.ReferencedTable().Name(), nil
}

// subsetOf reports whether every one of names is in of (PHP's empty
// array_diff), compared exactly.
func subsetOf(names, of []string) bool {
	for _, n := range names {
		if !slices.Contains(of, n) {
			return false
		}
	}
	return true
}
