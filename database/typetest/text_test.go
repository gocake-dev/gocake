package typetest

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

type slug string

type upperValuer struct{ s string }

func (v upperValuer) Value() (driver.Value, error) { return v.s, nil }

// A string reaches the database not only as a string: database/sql also
// binds a named string type, the string a pointer points to and what a
// driver.Valuer such as sql.NullString returns (TestCheckTextReadsValuers
// has sql.NullString itself). Each of those must meet
// the same text check as a plain string, or "%ff" in a URL segment bound
// through a typed value is a 500 on PostgreSQL and a 404 on SQLite again.
func TestInvalidTextIsRefusedInEveryStringKind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE notes (body VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		bad := "caf\xe9"
		nul := "a\x00b"
		nulPtr := &nul
		for name, arg := range map[string]any{
			"named string type":   slug(bad),
			"*string":             &bad,
			"**string":            &nulPtr,
			"driver.Valuer":       upperValuer{nul},
			"pointer to a Valuer": &upperValuer{bad},
		} {
			_, err := c.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", arg)
			if _, ok := errors.AsType[*database.InvalidTextError](err); !ok {
				t.Errorf("%s: error = %v, want an InvalidTextError", name, err)
			}
		}
		good := "crème"
		var nilString *string
		var nilValuer *upperValuer
		for name, arg := range map[string]any{
			"named string type": slug(good),
			"*string":           &good,
			"nil *string":       nilString,
			"nil Valuer":        nilValuer,
			"driver.Valuer":     upperValuer{good},
		} {
			if _, err := c.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", arg); err != nil {
				t.Errorf("%s: valid argument refused: %v", name, err)
			}
		}
	})
}

// Driver.Quote writes literals into DDL (defaults, comments). Whatever
// the value, the server must read the literal back as that value, and on
// MySQL in NO_BACKSLASH_ESCAPES mode a quote in the value must still not
// end the literal (CakePHP's \' would: there the backslash is a plain
// character and the quote closes the string).
func TestQuotedLiteralsReadBack(t *testing.T) {
	values := []string{"O'hare", "O''hare", `O\slash`, `a"b`, "line\nbreak\r", "crème ✓", `\'; SELECT 1; --`, `' OR '1'='1`}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		for _, v := range values {
			if got := selectLiteral(ctx, t, c, c.Driver().Quote(v)); got != v {
				t.Errorf("SELECT %s = %q, want %q", c.Driver().Quote(v), got, v)
			}
		}
		if kind != "mysql" {
			return
		}
		err := c.Session(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "SET SESSION sql_mode = CONCAT(@@sql_mode, ',NO_BACKSLASH_ESCAPES')"); err != nil {
				return err
			}
			defer func() { _ = c.DiscardSession(ctx) }()
			for _, v := range values {
				got := selectLiteral(ctx, t, c, c.Driver().Quote(v))
				if got == "" {
					t.Errorf("NO_BACKSLASH_ESCAPES: SELECT %s read nothing", c.Driver().Quote(v))
				}
				if v == "O'hare" && got != v {
					t.Errorf("NO_BACKSLASH_ESCAPES: SELECT %s = %q, want %q", c.Driver().Quote(v), got, v)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// selectLiteral runs SELECT <literal> and returns the single string it
// reads; a statement the literal broke fails the test.
func selectLiteral(ctx context.Context, t *testing.T, c *database.Connection, literal string) string {
	t.Helper()
	rows, err := c.Query(ctx, "SELECT "+literal)
	if err != nil {
		t.Errorf("SELECT %s: %v", literal, err)
		return ""
	}
	defer func() { _ = rows.Close() }()
	if cols := rows.Columns(); len(cols) != 1 {
		t.Errorf("SELECT %s: columns %v; want one", literal, cols)
		return ""
	}
	var got string
	for rows.Next() {
		if err := rows.Scan(&got); err != nil {
			t.Errorf("SELECT %s: %v", literal, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Errorf("SELECT %s: %v", literal, err)
	}
	return got
}
