package dbtest

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// CoreFixtures creates CakePHP's authors, articles and comments fixtures
// on c, with their rows.
func CoreFixtures(t *testing.T, c *database.Connection, kind string) {
	t.Helper()
	datetime := "DATETIME"
	if kind == "postgres" {
		datetime = "TIMESTAMP"
	}
	stmts := []string{
		"CREATE TABLE authors (id INTEGER PRIMARY KEY, name VARCHAR(50))",
		"INSERT INTO authors (id, name) VALUES (1, 'mariano'), (2, 'nate'), (3, 'larry'), (4, 'garrett')",
		"CREATE TABLE articles (id INTEGER PRIMARY KEY, author_id INTEGER, title VARCHAR(255), body TEXT, published CHAR(1))",
		"INSERT INTO articles (id, author_id, title, body, published) VALUES " +
			"(1, 1, 'First Article', 'First Article Body', 'Y'), " +
			"(2, 3, 'Second Article', 'Second Article Body', 'Y'), " +
			"(3, 1, 'Third Article', 'Third Article Body', 'Y')",
		"CREATE TABLE comments (id INTEGER PRIMARY KEY, article_id INTEGER, user_id INTEGER, comment TEXT, published CHAR(1), created " + datetime + ", updated " + datetime + ")",
		"INSERT INTO comments (id, article_id, user_id, comment, published, created, updated) VALUES " +
			"(1, 1, 2, 'First Comment for First Article', 'Y', '2007-03-18 10:45:23', '2007-03-18 10:47:31'), " +
			"(2, 1, 4, 'Second Comment for First Article', 'Y', '2007-03-18 10:47:23', '2007-03-18 10:49:31'), " +
			"(3, 1, 1, 'Third Comment for First Article', 'Y', '2007-03-18 10:49:23', '2007-03-18 10:51:31'), " +
			"(4, 1, 1, 'Fourth Comment for First Article', 'N', '2007-03-18 10:51:23', '2007-03-18 10:53:31'), " +
			"(5, 2, 1, 'First Comment for Second Article', 'Y', '2007-03-18 10:53:23', '2007-03-18 10:55:31'), " +
			"(6, 2, 2, 'Second Comment for Second Article', 'Y', '2007-03-18 10:55:23', '2007-03-18 10:57:31')",
	}
	for _, stmt := range stmts {
		if _, err := c.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// FetchAll runs q and returns its rows as maps of column to value, text
// as string and integers as int64 on every driver (fetchAll('assoc')).
func FetchAll(t *testing.T, q *database.SelectQuery) []map[string]any {
	t.Helper()
	stmt, err := q.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out, err := stmt.FetchAllAssoc()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range out {
		for col, v := range row {
			if n, ok := v.(int32); ok {
				row[col] = int64(n)
			}
		}
	}
	return out
}

// Numbers turns the numeric values of a row that a driver returns as text
// (MySQL's 1 + 1) into int64, for comparing rows of computed columns.
func Numbers(rows []map[string]any) []map[string]any {
	for _, row := range rows {
		for k, v := range row {
			if s, ok := v.(string); ok && regexp.MustCompile(`^-?\d+$`).MatchString(s) {
				var n int64
				for _, c := range strings.TrimPrefix(s, "-") {
					n = n*10 + int64(c-'0')
				}
				if strings.HasPrefix(s, "-") {
					n = -n
				}
				row[k] = n
			}
		}
	}
	return rows
}

func WantRows(t *testing.T, what string, got, want []map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}
