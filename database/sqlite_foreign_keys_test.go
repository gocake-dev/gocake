package database_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

func TestSqliteForeignKeysEnabledByDefault(t *testing.T) {
	ctx := context.Background()
	dsn := "sqlite:///" + filepath.Join(t.TempDir(), "fk.sqlite")
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := database.NewConnection(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	var fk int
	if err := queryInt(ctx, conn, "PRAGMA foreign_keys", &fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1 by default", fk)
	}

	for _, stmt := range []string{
		"CREATE TABLE parents (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)",
		"CREATE TABLE children (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER NOT NULL REFERENCES parents(id) ON DELETE RESTRICT)",
		"INSERT INTO parents (name) VALUES ('Acme')",
		"INSERT INTO children (parent_id) VALUES (1)",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	_, err = conn.Execute(ctx, "DELETE FROM parents WHERE id = 1")
	if err == nil {
		t.Fatal("deleting referenced parent succeeded; want foreign key violation")
	}
	if !database.IsForeignKeyViolation(err) {
		t.Fatalf("IsForeignKeyViolation(%v) = false, want true", err)
	}

	var count int
	if err := queryInt(ctx, conn, "SELECT COUNT(*) FROM parents WHERE id = 1", &count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("parent row count = %d, want 1", count)
	}
}

func TestSqliteForeignKeysOptOut(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		cfg  func(t *testing.T) map[string]any
	}{
		{
			name: "map_bool_false",
			cfg: func(t *testing.T) map[string]any {
				cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "optout.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				cfg["foreign_keys"] = false
				return cfg
			},
		},
		{
			name: "dsn_query_false",
			cfg: func(t *testing.T) map[string]any {
				cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "optout2.sqlite") + "?foreign_keys=false")
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := database.NewConnection(tc.cfg(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			var fk int
			if err := queryInt(ctx, conn, "PRAGMA foreign_keys", &fk); err != nil {
				t.Fatal(err)
			}
			if fk != 0 {
				t.Fatalf("PRAGMA foreign_keys = %d, want 0 when opted out", fk)
			}
		})
	}
}

func queryInt(ctx context.Context, conn *database.Connection, sql string, dst *int) error {
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return rows.Err()
	}
	return rows.Scan(dst)
}

func TestIsForeignKeyViolation(t *testing.T) {
	if !database.IsForeignKeyViolation(&mysql.MySQLError{Number: 1451}) {
		t.Error("expected MySQL 1451 to be a foreign key violation")
	}
	if !database.IsForeignKeyViolation(&mysql.MySQLError{Number: 1452}) {
		t.Error("expected MySQL 1452 to be a foreign key violation")
	}
	if !database.IsForeignKeyViolation(&pgconn.PgError{Code: "23503"}) {
		t.Error("expected PostgreSQL 23503 to be a foreign key violation")
	}
	if database.IsForeignKeyViolation(&mysql.MySQLError{Number: 1062}) {
		t.Error("MySQL unique violation 1062 must not match IsForeignKeyViolation")
	}
	if database.IsForeignKeyViolation(&pgconn.PgError{Code: "23505"}) {
		t.Error("PostgreSQL unique violation 23505 must not match IsForeignKeyViolation")
	}
}

func TestSqliteWALAndBusyTimeoutDefaults(t *testing.T) {
	ctx := context.Background()
	queryStr := func(conn *database.Connection, sql string) string {
		t.Helper()
		rows, err := conn.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			t.Fatalf("%s: no rows (%v)", sql, rows.Err())
		}
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// File-backed SQLite defaults to WAL + 5000ms busy_timeout.
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "wal.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := database.NewConnection(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if got := strings.ToLower(queryStr(conn, "PRAGMA journal_mode")); got != "wal" {
		t.Errorf("default file-backed journal_mode = %q, want wal", got)
	}
	var bt int
	if err := queryInt(ctx, conn, "PRAGMA busy_timeout", &bt); err != nil || bt != 5000 {
		t.Errorf("default busy_timeout = %d (%v), want 5000", bt, err)
	}

	// Explicit overrides via DSN query parameters.
	cfg2, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "del.sqlite") + "?journal_mode=DELETE&busy_timeout=2000")
	if err != nil {
		t.Fatal(err)
	}
	conn2, err := database.NewConnection(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn2.Close() })
	if got := strings.ToLower(queryStr(conn2, "PRAGMA journal_mode")); got != "delete" {
		t.Errorf("overridden journal_mode = %q, want delete", got)
	}
	if err := queryInt(ctx, conn2, "PRAGMA busy_timeout", &bt); err != nil || bt != 2000 {
		t.Errorf("overridden busy_timeout = %d (%v), want 2000", bt, err)
	}

	// In-memory SQLite stays in memory journal mode.
	memCfg, err := datasource.ParseDSN("sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	memConn, err := database.NewConnection(memCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memConn.Close() })
	if got := strings.ToLower(queryStr(memConn, "PRAGMA journal_mode")); got != "memory" {
		t.Errorf("in-memory journal_mode = %q, want memory", got)
	}
}
