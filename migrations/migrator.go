package migrations

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// MigratorSet configures one set of migrations for Migrator.Run / RunMany.
type MigratorSet struct {
	// Connection is the datasource name (defaults to "test").
	Connection string
	// Source overrides the Migrator's default Source for this set when non-nil.
	Source *Source
	// Plugin selects a named plugin sub-source.
	Plugin string
	// Folder selects a custom --source folder sub-source.
	Folder string
	// Skip is a list of filepath.Match (fnmatch) table name patterns to
	// exclude from dropping and truncation.
	Skip []string
}

// Migrator prepares test databases by inspecting migration status, dropping
// and re-applying tables when down or missing migrations exist, and
// optionally truncating tables afterwards. It ports
// Migrations\TestSuite\Migrator.
type Migrator struct {
	source *Source
}

// NewMigrator returns a Migrator using source as the default migration set.
func NewMigrator(source *Source) *Migrator {
	return &Migrator{source: source}
}

// Run prepares one migration set, truncating tables afterwards when
// truncateTables is true.
func (m *Migrator) Run(ctx context.Context, set MigratorSet, truncateTables bool) error {
	return m.RunMany(ctx, []MigratorSet{set}, truncateTables)
}

// RunMany prepares multiple migration sets across connections or plugins.
// Connections whose status has down or missing migrations have their
// non-skipped tables dropped and their phinxlog tables truncated before all
// sets migrate; connections where every migration is already up skip the
// drop. When truncateTables is true, non-phinx tables are truncated after
// migrating.
func (m *Migrator) RunMany(ctx context.Context, sets []MigratorSet, truncateTables bool) error {
	type connEntry struct {
		name string
		skip []string
	}
	seenConns := map[string]*connEntry{}
	var connOrder []string
	toDrop := map[string]bool{}

	resolvedSets := make([]MigratorSet, len(sets))
	for i, set := range sets {
		if set.Connection == "" {
			set.Connection = "test"
		}
		if set.Source == nil {
			set.Source = m.source
		}
		resolvedSets[i] = set

		if _, ok := seenConns[set.Connection]; !ok {
			seenConns[set.Connection] = &connEntry{name: set.Connection, skip: slices.Clone(set.Skip)}
			connOrder = append(connOrder, set.Connection)
		} else if len(set.Skip) > 0 {
			seenConns[set.Connection].skip = append(seenConns[set.Connection].skip, set.Skip...)
		}

		if !toDrop[set.Connection] {
			drop, err := m.shouldDropTables(ctx, set)
			if err != nil {
				return err
			}
			if drop {
				toDrop[set.Connection] = true
			}
		}
	}

	for _, name := range connOrder {
		if toDrop[name] {
			if err := m.DropTables(ctx, name, seenConns[name].skip); err != nil {
				return err
			}
		}
	}

	for _, set := range resolvedSets {
		opts := Options{
			"connection": set.Connection,
			"plugin":     set.Plugin,
			"source":     set.Folder,
		}
		fac := NewMigrations(opts, set.Source, nil)
		ok, err := fac.Migrate(ctx, nil)
		if err != nil || !ok {
			return fmt.Errorf("migrator: could not apply migrations for %q: %w", set.Connection, err)
		}
	}

	if truncateTables {
		for _, name := range connOrder {
			if err := m.Truncate(ctx, name, seenConns[name].skip); err != nil {
				return err
			}
		}
	}
	return nil
}

// Truncate deletes all rows from every non-phinxlog table on connection
// except those matching skip patterns.
func (m *Migrator) Truncate(ctx context.Context, connection string, skip []string) error {
	db, adapter, err := migratorDB(connection)
	if err != nil {
		return err
	}
	tables, err := nonPhinxTables(ctx, db, skip)
	if err != nil {
		return err
	}
	return db.DisableConstraints(ctx, func(ctx context.Context) error {
		for _, tbl := range tables {
			if err := adapter.TruncateTable(ctx, tbl); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropTables drops every non-phinxlog table on connection (except skip
// patterns) and truncates every *phinxlog* table.
func (m *Migrator) DropTables(ctx context.Context, connection string, skip []string) error {
	db, adapter, err := migratorDB(connection)
	if err != nil {
		return err
	}
	dropList, err := nonPhinxTables(ctx, db, skip)
	if err != nil {
		return err
	}
	phinxList, err := phinxTables(ctx, db)
	if err != nil {
		return err
	}
	return db.DisableConstraints(ctx, func(ctx context.Context) error {
		for _, tbl := range dropList {
			if err := adapter.DropTable(ctx, tbl); err != nil {
				return err
			}
		}
		for _, tbl := range phinxList {
			if err := adapter.TruncateTable(ctx, tbl); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *Migrator) shouldDropTables(ctx context.Context, set MigratorSet) (bool, error) {
	opts := Options{
		"connection": set.Connection,
		"plugin":     set.Plugin,
		"source":     set.Folder,
	}
	statuses, err := NewMigrations(opts, set.Source, nil).Status(ctx, nil)
	if err != nil {
		return false, err
	}
	for _, st := range statuses {
		if st.Status == "down" || (st.Status == "up" && st.Missing) {
			return true, nil
		}
	}
	return false, nil
}

func migratorDB(connection string) (*database.Connection, Adapter, error) {
	conn, err := datasource.Get(connection)
	if err != nil {
		return nil, nil, err
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		return nil, nil, fmt.Errorf("%w: connection %q is not a database connection", ErrInvalidArgument, connection)
	}
	adapter, err := NewAdapter(db, "")
	if err != nil {
		return nil, nil, err
	}
	return db, adapter, nil
}

func phinxTables(ctx context.Context, db *database.Connection) ([]string, error) {
	coll, err := schema.NewCollection(db)
	if err != nil {
		return nil, err
	}
	tables, err := coll.ListTables(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, tbl := range tables {
		if strings.Contains(tbl, DefaultSchemaTable) {
			out = append(out, tbl)
		}
	}
	return out, nil
}

func nonPhinxTables(ctx context.Context, db *database.Connection, skip []string) ([]string, error) {
	coll, err := schema.NewCollection(db)
	if err != nil {
		return nil, err
	}
	tables, err := coll.ListTables(ctx)
	if err != nil {
		return nil, err
	}
	patterns := append(slices.Clone(skip), "*phinxlog*")
	var out []string
	for _, tbl := range tables {
		if matchesAnyPattern(tbl, patterns) {
			continue
		}
		out = append(out, tbl)
	}
	return out, nil
}

func matchesAnyPattern(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, err := filepath.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}
