package connectiontest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A request that loses a race for a unique value must be told apart from
// any other failure, so that it can retry in a transaction that sees the
// winner's row instead of answering 500. Duplicates of a unique index and
// of a primary key are such losses on all three drivers; other refused
// statements (a NOT NULL column left empty, an unknown table) are not.
func TestIsUniqueViolation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		for _, stmt := range []string{
			"CREATE TABLE things (id INTEGER NOT NULL PRIMARY KEY, title VARCHAR(50) NOT NULL)",
			"CREATE UNIQUE INDEX things_title ON things (title)",
			"INSERT INTO things (id, title) VALUES (1, 'one')",
		} {
			if _, err := c.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		cases := []struct {
			name, stmt string
			want       bool
		}{
			{"unique index", "INSERT INTO things (id, title) VALUES (2, 'one')", true},
			{"primary key", "INSERT INTO things (id, title) VALUES (1, 'two')", true},
			{"not null", "INSERT INTO things (id, title) VALUES (3, NULL)", false},
			{"unknown table", "INSERT INTO no_such_table (id) VALUES (1)", false},
		}
		for _, tc := range cases {
			_, err := c.Execute(ctx, tc.stmt)
			if err == nil {
				t.Fatalf("%s: %s succeeded", tc.name, tc.stmt)
			}
			if got := database.IsUniqueViolation(err); got != tc.want {
				t.Errorf("%s: IsUniqueViolation(%v) = %v, want %v", tc.name, err, got, tc.want)
			}
		}
		if database.IsUniqueViolation(nil) || database.IsUniqueViolation(errors.New("duplicate key")) {
			t.Error("IsUniqueViolation is true for an error no driver returned")
		}
	})
}

// A client can put any bytes into a URL segment or a form field. A value
// that is not valid UTF-8 or that holds a NUL byte is refused by
// PostgreSQL (and, written to a column, by MySQL), which made "GET
// /articles/view/%00" a 500 there and a 404 on SQLite. Every driver now
// refuses such a string before sending the statement, with an error that
// answers the request with 400; valid text and []byte values still bind.
func TestInvalidTextIsRefusedBeforeTheStatement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE notes (body VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			value, reason string
		}{
			{"\x00", "NUL byte"},
			{"a\x00b", "NUL byte"},
			{"\xff\xfe", "invalid UTF-8"},
			{"caf\xe9", "invalid UTF-8"},
		} {
			_, err := c.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", tc.value)
			ite, ok := errors.AsType[*database.InvalidTextError](err)
			if !ok || ite.Arg != 0 || ite.Reason != tc.reason {
				t.Errorf("Execute with %q: error = %v, want an InvalidTextError for argument 0 (%s)", tc.value, err, tc.reason)
				continue
			}
			if ite.StatusCode() != 400 {
				t.Errorf("StatusCode() = %d, want 400", ite.StatusCode())
			}
			err = dbtest.QueryFailure(c.Query(ctx, "SELECT body FROM notes WHERE body = ? OR body = ?", "fine", tc.value))
			if ite, ok := errors.AsType[*database.InvalidTextError](err); !ok || ite.Arg != 1 {
				t.Errorf("Query with %q as argument 1: error = %v, want an InvalidTextError for argument 1", tc.value, err)
			}
		}
		if _, err := c.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", "crème brûlée ✓"); err != nil {
			t.Errorf("valid UTF-8 refused: %v", err)
		}
		var n int
		rows, err := c.Query(ctx, "SELECT COUNT(*) FROM notes")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("notes has %d rows, want only the valid one", n)
		}
	})
}
