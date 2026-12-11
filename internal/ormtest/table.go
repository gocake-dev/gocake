package ormtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// Article is an entity with the column types the blog uses, a nullable
// column, a tagged column and a reserved-word column.
type Article struct {
	ID        int
	UserID    int64
	Title     string
	Body      *string
	Published bool
	Score     float64
	Order     int `orm:"order"`
	Created   time.Time
	Note      string `orm:"-"`
}

// Connect registers a fresh database of kind under a unique connection name
// and creates the articles table in it.
func Connect(t *testing.T, kind, dsn string) string {
	t.Helper()
	name := fmt.Sprintf("orm_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	q := conn.QuoteIdentifier
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE articles (id INTEGER, user_id INTEGER, title VARCHAR(255), body TEXT, published BOOLEAN, score FLOAT, " + q("order") + " INTEGER, created TIMESTAMP)",
		"INSERT INTO articles VALUES (1, 7, 'First', 'Body one', " + BoolSQL(kind, true) + ", 1.5, 3, '2026-01-02 03:04:05')",
		"INSERT INTO articles VALUES (2, 8, 'Second', NULL, " + BoolSQL(kind, false) + ", 2, 4, '2026-02-03 04:05:06')",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func BoolSQL(kind string, b bool) string {
	if kind == "postgres" {
		return fmt.Sprint(b)
	}
	if b {
		return "1"
	}
	return "0"
}
