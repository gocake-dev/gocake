package database_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// plainName is a name the quoter must turn into one quoted identifier.
var plainName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,40}$`)

// FuzzQueryBuilder builds SELECTs from arbitrary table, column and alias
// names. Building never panics; and for any plain name, including SQL
// keywords such as "order" or "select", the quoted statement runs on SQLite
// against a table of that name, so quoting really protects reserved words.
func FuzzQueryBuilder(f *testing.F) {
	for _, s := range [][3]string{
		{"articles", "title", "t"}, {"order", "select", "from"}, {"group", "where", "limit"},
		{"a.b", "x.*", "y z"}, {"COUNT(id)", "1 + 1", `a"b`}, {"", "", ""}, {"ünïcode", "名前", "e"},
	} {
		f.Add(s[0], s[1], s[2])
	}
	conn, err := database.Open("fuzz", "sqlite:///:memory:")
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = conn.Close() })
	ctx := context.Background()
	f.Fuzz(func(t *testing.T, table, column, alias string) {
		q := conn.SelectQuery().Select(column).SelectAs(alias, column).FromAs(alias, table)
		sql, _, err := q.Statement()
		if err != nil {
			// A string field or table is raw SQL, so ":name" in it is a
			// placeholder reference; with nothing bound that is an error,
			// as executing it would be in CakePHP.
			if errors.Is(err, database.ErrUnboundPlaceholder) && strings.Contains(table+column+alias, ":") {
				return
			}
			if column != "" && table != "" {
				t.Fatalf("SQL(%q, %q, %q) = %v", table, column, alias, err)
			}
			return
		}
		if !plainName.MatchString(table) || !plainName.MatchString(column) || !plainName.MatchString(alias) ||
			strings.EqualFold(table, alias) {
			return
		}
		create := "CREATE TABLE IF NOT EXISTS " + conn.QuoteIdentifier(table) + " (" + conn.QuoteIdentifier(column) + " INTEGER)"
		if _, err := conn.Execute(ctx, create); err != nil {
			t.Fatalf("%s: %v", create, err)
		}
		rows, err := conn.SelectQuery().Select(alias+"."+column).SelectAs(alias, column).FromAs(alias, table).Execute(ctx)
		if err != nil {
			// A table made by an earlier input may have another column.
			if strings.Contains(err.Error(), "no such column") {
				return
			}
			t.Fatalf("%s: %v", sql, err)
		}
		if _, err := rows.FetchAllNum(); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	})
}
