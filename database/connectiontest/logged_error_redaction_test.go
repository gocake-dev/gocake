package connectiontest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// redactSecretValues is a redactor that replaces every bound value that
// contains "super-private", as an application scrubs a column it knows
// holds secrets: it rewrites values, not the SQL.
func redactSecretValues(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
	for i := range params {
		if s, ok := params[i].Value.(string); ok && strings.Contains(s, "super-private") {
			params[i].Value = "«REDACTED»"
		}
	}
	return query, params, nil
}

// A driver quotes the value it refused in its own message (MySQL's
// "Duplicate entry '...'", PostgreSQL's "Key (email)=(...)"), so a
// redactor that scrubs a bound value must scrub it from the logged error
// and the returned QueryError as well, or the secret reaches the log
// through the error instead of the SQL.
func TestLoggedDriverErrorIsRedacted(t *testing.T) {
	withRedactor(t, redactSecretValues)
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"DROP TABLE IF EXISTS secrets",
			"CREATE TABLE secrets (id INTEGER NOT NULL PRIMARY KEY, token VARCHAR(50) NOT NULL UNIQUE)",
		} {
			if _, err := c.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		secret := "super-private-token"
		if _, err := c.Execute(ctx, "INSERT INTO secrets (id, token) VALUES (?, ?)", 1, secret); err != nil {
			t.Fatal(err)
		}
		var logged bytes.Buffer
		c.SetLogger(slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))

		_, err := c.Execute(ctx, "INSERT INTO secrets (id, token) VALUES (?, ?)", 2, secret)
		var qe *database.QueryError
		if !errors.As(err, &qe) {
			t.Fatalf("duplicate insert: %v, want a *QueryError", err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("QueryError.Error() shows the secret: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "«REDACTED»") {
			t.Errorf("QueryError.Error() = %q, want the redacted value in the query", err.Error())
		}
		if logged.Len() == 0 {
			t.Fatal("nothing was logged")
		}
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log shows the secret: %s", logged.String())
		}
		var record struct {
			Query struct {
				Error struct{ Message string } `json:"error"`
			} `json:"query"`
		}
		last := bytes.TrimSpace(logged.Bytes())
		if i := bytes.LastIndexByte(last, '\n'); i >= 0 {
			last = last[i+1:]
		}
		if err := json.Unmarshal(last, &record); err != nil {
			t.Fatalf("log record %s: %v", last, err)
		}
		if record.Query.Error.Message == "" {
			t.Errorf("the logged query has no error: %s", last)
		}
	})
}

// The error text goes through the redactor itself too, so a redactor that
// rewrites text (a key written into the SQL) rewrites it in the error.
func TestLoggedQueryJSONErrorTextIsRedacted(t *testing.T) {
	withRedactor(t, replaceSecretKey)
	q := &database.LoggedQuery{
		Query: "SELECT AES_DECRYPT(field, 'SECRET-KEY') FROM t",
		Error: errors.New(`near "SECRET-KEY": syntax error`),
	}
	encoded, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "SECRET-KEY") {
		t.Errorf("JSON shows the secret: %s", encoded)
	}
	if !strings.Contains(string(encoded), `near \"«REDACTED»\": syntax error`) {
		t.Errorf("JSON error = %s, want the redacted message", encoded)
	}
}

// A value made with Typed reaches the redactor as the value it wraps, so a
// redactor written for plain values scrubs a typed one as well, and the
// log writes it as a literal rather than as a Go struct.
func TestLoggedQueryTypedValueIsRedacted(t *testing.T) {
	q := &database.LoggedQuery{
		Query:  "SELECT ?, ?",
		Params: []database.LoggedParam{{Value: database.Typed("super-private", "string")}, {Value: database.Typed(3, "integer")}},
	}
	if got, want := q.String(), "SELECT 'super-private', 3"; got != want {
		t.Errorf("without a redactor: got %q, want %q", got, want)
	}
	withRedactor(t, redactSecretValues)
	if got, want := q.String(), "SELECT '«REDACTED»', 3"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	encoded, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"query":"SELECT ?, ?","numRows":0,"params":["«REDACTED»",3],"took":0,"error":null}`; string(encoded) != want {
		t.Errorf("JSON = %s, want %s", encoded, want)
	}
}
