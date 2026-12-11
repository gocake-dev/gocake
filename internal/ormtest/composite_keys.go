package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// SiteArticle is a row of the site_articles fixture, whose primary key
// is (id, site_id).
type SiteArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	SiteID   int
	Title    *string
	Body     *string
}

// SeedCompositeKeys makes the site_articles, site_authors and
// composite_increments fixtures of CompositeKeysTest and returns the
// tables of the first two and the connection's name.
func SeedCompositeKeys(t *testing.T, kind, dsn string) (*orm.Table[SiteArticle], *orm.Table[SiteAuthor], string) {
	t.Helper()
	name := Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	// SQLite numbers only an INTEGER PRIMARY KEY of one column, so the
	// auto-incrementing composite key exists on the other two.
	increments := map[string]string{
		"sqlite":   "CREATE TABLE composite_increments (id INTEGER NOT NULL, account_id INTEGER NOT NULL, name VARCHAR(255), PRIMARY KEY (id, account_id))",
		"mysql":    "CREATE TABLE composite_increments (id INTEGER NOT NULL AUTO_INCREMENT, account_id INTEGER NOT NULL, name VARCHAR(255), PRIMARY KEY (id, account_id))",
		"postgres": "CREATE TABLE composite_increments (id SERIAL NOT NULL, account_id INTEGER NOT NULL, name VARCHAR(255), PRIMARY KEY (id, account_id))",
	}[kind]
	for _, stmt := range []string{
		"CREATE TABLE site_articles (id INTEGER NOT NULL, author_id INTEGER NULL, site_id INTEGER NOT NULL, title VARCHAR(255) NULL, body TEXT, PRIMARY KEY (id, site_id))",
		"INSERT INTO site_articles (id, author_id, site_id, title, body) VALUES (1, 1, 1, 'First Article', 'First Article Body'), (2, 3, 2, 'Second Article', 'Second Article Body'), (3, 1, 2, 'Third Article', 'Third Article Body'), (4, 3, 1, 'Fourth Article', 'Fourth Article Body')",
		"CREATE TABLE site_authors (id INTEGER NOT NULL, name VARCHAR(255), site_id INTEGER NOT NULL, PRIMARY KEY (id, site_id))",
		"INSERT INTO site_authors (id, name, site_id) VALUES (1, 'mark', 1), (2, 'juan', 2), (3, 'jose', 2), (4, 'andy', 1)",
		increments,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	articles := orm.NewTable[SiteArticle](orm.TableConfig{Alias: "SiteArticles", Connection: name, PrimaryKey: []string{"id", "site_id"}})
	authors := orm.NewTable[SiteAuthor](orm.TableConfig{Alias: "SiteAuthors", Connection: name, PrimaryKey: []string{"id", "site_id"}})
	return articles, authors, name
}
