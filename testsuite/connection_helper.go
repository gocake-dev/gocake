package testsuite

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// ConnectionHelper manages database connections and tables during test runs,
// porting CakePHP 5's TestSuite\ConnectionHelper.
type ConnectionHelper struct{}

// NewConnectionHelper returns a ConnectionHelper.
func NewConnectionHelper() *ConnectionHelper {
	return &ConnectionHelper{}
}

// AddTestAliases aliases "default" to "test" and aliases every configured
// non-default connection to its "test_<name>" counterpart (or vice versa when
// only "test_<name>" is configured), porting ConnectionHelper::addTestAliases.
func (h *ConnectionHelper) AddTestAliases() {
	datasource.Alias("test", "default")
	for _, name := range datasource.Configured() {
		if name == "test" || name == "default" {
			continue
		}
		if strings.HasPrefix(name, "test_") {
			original := strings.TrimPrefix(name, "test_")
			datasource.Alias(name, original)
		} else {
			datasource.Alias("test_"+name, name)
		}
	}
}

// EnableQueryLogging enables query logging on the named connections (or all
// configured connections when none are given). If a connection has no logger
// configured yet, a default database.NewQueryLogger is attached first.
func (h *ConnectionHelper) EnableQueryLogging(connections ...string) {
	if len(connections) == 0 {
		connections = datasource.Configured()
	}
	for _, name := range connections {
		c, err := datasource.Get(name)
		if err != nil {
			continue
		}
		dbConn, ok := c.(*database.Connection)
		if !ok {
			continue
		}
		if dbConn.Logger() == nil {
			dbConn.SetLogger(database.NewQueryLogger(slog.Default().Handler(), name))
		}
		dbConn.EnableQueryLogging()
	}
}

// DropTables drops tables from connectionName, porting
// ConnectionHelper::dropTables. When tables is empty, all non-view tables
// (except PostGIS's spatial_ref_sys) are dropped. Foreign-key constraints are
// dropped before tables so dependencies do not block drops.
func (h *ConnectionHelper) DropTables(ctx context.Context, connectionName string, tables ...string) error {
	conn, err := getDatabaseConnection(connectionName)
	if err != nil {
		return err
	}
	col, err := schema.NewCollection(conn)
	if err != nil {
		return err
	}
	allTables, err := col.ListTablesWithoutViews(ctx)
	if err != nil {
		return err
	}
	var target []string
	for _, tbl := range allTables {
		if tbl == "spatial_ref_sys" {
			continue
		}
		if len(tables) > 0 && !slices.Contains(tables, tbl) {
			continue
		}
		target = append(target, tbl)
	}
	schemas := make([]*schema.TableSchema, 0, len(target))
	for _, tbl := range target {
		ts, err := col.Describe(ctx, tbl)
		if err != nil {
			return err
		}
		schemas = append(schemas, ts)
	}
	for _, ts := range schemas {
		stmts, err := ts.DropConstraintSQL(conn)
		if err != nil {
			return err
		}
		for _, sqlStr := range stmts {
			if _, err := conn.Execute(ctx, sqlStr); err != nil {
				return err
			}
		}
	}
	for _, ts := range schemas {
		stmts, err := ts.DropSQL(conn)
		if err != nil {
			return err
		}
		for _, sqlStr := range stmts {
			if _, err := conn.Execute(ctx, sqlStr); err != nil {
				return err
			}
		}
	}
	return nil
}

// TruncateTables truncates tables on connectionName inside
// RunWithoutConstraints, porting ConnectionHelper::truncateTables. When tables
// is empty, all non-view tables are truncated.
func (h *ConnectionHelper) TruncateTables(ctx context.Context, connectionName string, tables ...string) error {
	conn, err := getDatabaseConnection(connectionName)
	if err != nil {
		return err
	}
	col, err := schema.NewCollection(conn)
	if err != nil {
		return err
	}
	allTables, err := col.ListTablesWithoutViews(ctx)
	if err != nil {
		return err
	}
	var target []string
	for _, tbl := range allTables {
		if len(tables) > 0 && !slices.Contains(tables, tbl) {
			continue
		}
		target = append(target, tbl)
	}
	schemas := make([]*schema.TableSchema, 0, len(target))
	for _, tbl := range target {
		ts, err := col.Describe(ctx, tbl)
		if err != nil {
			return err
		}
		schemas = append(schemas, ts)
	}
	return h.RunWithoutConstraints(ctx, conn, func(ctx context.Context, c *database.Connection) error {
		for _, ts := range schemas {
			stmts, err := ts.TruncateSQL(ctx, c)
			if err != nil {
				return err
			}
			for _, sqlStr := range stmts {
				if _, err := c.Execute(ctx, sqlStr); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RunWithoutConstraints executes fn on conn with foreign-key checks disabled,
// wrapping in a transaction only when the driver does not support
// FeatureDisableConstraintWithoutTransaction (e.g. PostgreSQL), porting
// ConnectionHelper::runWithoutConstraints.
func (h *ConnectionHelper) RunWithoutConstraints(ctx context.Context, conn *database.Connection, fn func(context.Context, *database.Connection) error) error {
	return conn.DisableConstraints(ctx, func(ctx context.Context) error {
		return fn(ctx, conn)
	})
}

func getDatabaseConnection(name string) (*database.Connection, error) {
	c, err := datasource.Get(name)
	if err != nil {
		return nil, err
	}
	dbConn, ok := c.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("%w: connection %q is not a *database.Connection", ErrTestSuite, name)
	}
	return dbConn, nil
}
