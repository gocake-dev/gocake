package database_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gocake-dev/gocake/database"
)

func TestUniqueViolationTargetAcrossDrivers(t *testing.T) {
	t.Run("postgres_single_composite_expression_and_pkey", func(t *testing.T) {
		pgEmail := fmt.Errorf("wrap: %w", &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "idx_users_email",
			Detail:         "Key (email)=(ann@example.com) already exists.",
		})
		cols, constraint, isPrimary, ok := database.UniqueViolationTarget(pgEmail)
		if !ok || isPrimary || constraint != "idx_users_email" || !slices.Equal(cols, []string{"email"}) {
			t.Fatalf("pgEmail = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}

		pgComposite := &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "idx_tools_team_serial",
			Detail:         "Key (team_id, serial)=(1, S1) already exists.",
		}
		cols, constraint, isPrimary, ok = database.UniqueViolationTarget(pgComposite)
		if !ok || isPrimary || constraint != "idx_tools_team_serial" || !slices.Equal(cols, []string{"team_id", "serial"}) {
			t.Fatalf("pgComposite = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}

		pgExpr := &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "idx_users_lower_email",
			Detail:         "Key (lower((email)::text))=(ann@example.com) already exists.",
		}
		cols, constraint, isPrimary, ok = database.UniqueViolationTarget(pgExpr)
		if !ok || isPrimary || constraint != "idx_users_lower_email" || !slices.Equal(cols, []string{"email"}) {
			t.Fatalf("pgExpr = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}

		pgPkey := &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "users_pkey",
			Detail:         "Key (id)=(1) already exists.",
		}
		cols, constraint, isPrimary, ok = database.UniqueViolationTarget(pgPkey)
		if !ok || isPrimary || constraint != "users_pkey" || !slices.Equal(cols, []string{"id"}) {
			t.Fatalf("pgPkey = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}

		// A unique index whose name happens to end in _pkey is not assumed to be a primary key.
		pgCustomPkeySuffix := &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "idx_tokens_external_pkey",
			Detail:         "Key (external_key)=(abc) already exists.",
		}
		cols, constraint, isPrimary, ok = database.UniqueViolationTarget(pgCustomPkeySuffix)
		if !ok || isPrimary || constraint != "idx_tokens_external_pkey" || !slices.Equal(cols, []string{"external_key"}) {
			t.Fatalf("pgCustomPkeySuffix = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}
	})

	t.Run("mysql_index_primary_and_injected_value_text", func(t *testing.T) {
		myIdx := fmt.Errorf("wrap: %w", &mysql.MySQLError{
			Number:  1062,
			Message: "Duplicate entry 'x for key fake' for key 'users.idx_users_email'",
		})
		cols, constraint, isPrimary, ok := database.UniqueViolationTarget(myIdx)
		if !ok || isPrimary || constraint != "idx_users_email" || len(cols) != 0 {
			t.Fatalf("myIdx = (%v, %q, %v, %v)", cols, constraint, isPrimary, ok)
		}

		myPK := &mysql.MySQLError{
			Number:  1062,
			Message: "Duplicate entry '1' for key 'PRIMARY'",
		}
		_, constraint, isPrimary, ok = database.UniqueViolationTarget(myPK)
		if !ok || !isPrimary || constraint != "PRIMARY" {
			t.Fatalf("myPK = (%q, %v, %v)", constraint, isPrimary, ok)
		}
	})

	t.Run("sqlite_live_unique_and_primary_key", func(t *testing.T) {
		ctx := context.Background()
		conn, err := database.Open("uv_sqlite", "sqlite:///"+filepath.Join(t.TempDir(), "uv.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if _, err := conn.Execute(ctx, `CREATE TABLE uv_users (
			id INTEGER PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			team_id INTEGER NOT NULL,
			serial TEXT NOT NULL,
			UNIQUE (team_id, serial)
		)`); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, `INSERT INTO uv_users (id, email, team_id, serial) VALUES (1, 'a@example.com', 10, 'S1')`); err != nil {
			t.Fatal(err)
		}

		_, err = conn.Execute(ctx, `INSERT INTO uv_users (id, email, team_id, serial) VALUES (2, 'a@example.com', 10, 'S2')`)
		cols, _, isPrimary, ok := database.UniqueViolationTarget(err)
		if !ok || isPrimary || !slices.Equal(cols, []string{"email"}) {
			t.Fatalf("sqlite email = (%v, %v, %v) err=%v", cols, isPrimary, ok, err)
		}

		_, err = conn.Execute(ctx, `INSERT INTO uv_users (id, email, team_id, serial) VALUES (3, 'b@example.com', 10, 'S1')`)
		cols, _, isPrimary, ok = database.UniqueViolationTarget(err)
		if !ok || isPrimary || !slices.Equal(cols, []string{"team_id", "serial"}) {
			t.Fatalf("sqlite composite = (%v, %v, %v) err=%v", cols, isPrimary, ok, err)
		}

		_, err = conn.Execute(ctx, `INSERT INTO uv_users (id, email, team_id, serial) VALUES (1, 'c@example.com', 10, 'S3')`)
		cols, _, isPrimary, ok = database.UniqueViolationTarget(err)
		if !ok || !isPrimary || !slices.Equal(cols, []string{"id"}) {
			t.Fatalf("sqlite pk = (%v, %v, %v) err=%v", cols, isPrimary, ok, err)
		}
	})
}
