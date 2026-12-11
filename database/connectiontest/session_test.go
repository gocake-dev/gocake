package connectiontest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Session pins one server connection: a temporary table, which only the
// connection that made it can see, stays visible to every statement and
// transaction run through the session's context, while other server
// connections of the pool are busy. Per-connection settings made in a
// session (SQLite's PRAGMA foreign_keys) rely on this.
func TestConnectionSession(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		err := c.Session(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "CREATE TEMPORARY TABLE pinned (n INTEGER)"); err != nil {
				return err
			}
			// Keep another server connection busy, so the pool cannot
			// hand the session's statements to the same one by chance.
			busy, err := c.Query(context.Background(), "SELECT 1")
			if err != nil {
				return err
			}
			defer func() { _ = busy.Close() }()
			if err := busy.Err(); err != nil {
				return err
			}
			if err := c.Transactional(ctx, func(ctx context.Context) error {
				_, err := c.Execute(ctx, "INSERT INTO pinned (n) VALUES (1)")
				return err
			}); err != nil {
				return err
			}
			nested := c.Session(ctx, func(ctx context.Context) error {
				_, err := c.Execute(ctx, "INSERT INTO pinned (n) VALUES (2)")
				return err
			})
			if nested != nil {
				return nested
			}
			rows, err := c.Query(ctx, "SELECT n FROM pinned")
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			count := 0
			for rows.Next() {
				count++
			}
			if count != 2 {
				t.Errorf("rows in the temporary table = %d, want 2", count)
			}
			if _, err := c.Execute(context.Background(), "INSERT INTO pinned (n) VALUES (3)"); err == nil {
				t.Error("another server connection saw the session's temporary table")
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// DiscardSession closes the pinned server connection instead of returning
// it to the pool: a session that changed a per-connection setting and
// could not change it back (SqliteAdapter.Transactional re-enabling
// foreign keys) must not hand that connection to the next caller.
// Statements through the discarded session fail, the pool carries on, and
// outside a session there is nothing to discard.
func TestConnectionDiscardSession(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if err := c.DiscardSession(ctx); !errors.Is(err, database.ErrNoSession) {
			t.Fatalf("DiscardSession outside a session = %v, want ErrNoSession", err)
		}
		err := c.Session(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "SELECT 1"); err != nil {
				return err
			}
			if err := c.DiscardSession(ctx); err != nil {
				return err
			}
			if _, err := c.Execute(ctx, "SELECT 1"); err == nil {
				t.Error("a statement ran on the discarded server connection")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(ctx, "SELECT 1"); err != nil {
			t.Fatalf("the pool after a discarded session: %v", err)
		}
	})
}

// A private in-memory SQLite database lives in its one server connection,
// so a temporary table made in a discarded session is gone: the pool
// opened a new connection rather than reusing the old one.
func TestConnectionDiscardSessionOpensAFreshConnection(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	ctx := context.Background()
	err := c.Session(ctx, func(ctx context.Context) error {
		if _, err := c.Execute(ctx, "CREATE TEMPORARY TABLE marker (n INTEGER)"); err != nil {
			return err
		}
		return c.DiscardSession(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Execute(ctx, "SELECT n FROM marker"); err == nil {
		t.Fatal("the discarded server connection went back to the pool")
	}
}
