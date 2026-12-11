package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Story is CakePHP's Article fixture with belongsTo properties: Author
// for the default association, FooAuthor for one with a custom name.
type Story struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Author    *Author
	FooAuthor *Author
}

// Category has a foreign key that is not nullable (an int, not *int).
type Category struct {
	orm.Entity
	ID       int
	ParentID int
	Name     string
	Parent   *Category
}

// SeedStories makes CakePHP's authors and articles fixtures as authors
// and stories: story 1 and 3 by mariano (1), story 2 by larry (3), and a
// story 4 with no author. It returns both tables without associations,
// and the connection name.
func SeedStories(t *testing.T, kind, dsn string) (*orm.Table[Story], *orm.Table[Author], string) {
	t.Helper()
	authors, name := SeedAuthorsOn(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE stories (id " + pk + ", author_id INTEGER NULL, title VARCHAR(50))",
		"INSERT INTO stories (author_id, title) VALUES (1, 'First Article'), (3, 'Second Article'), (1, 'Third Article'), (NULL, 'Anonymous')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	stories := orm.NewTable[Story](orm.TableConfig{Alias: "Stories", Connection: name})
	return stories, authors, name
}

// ExistsInError is the error ExistsIn sets by default.
var ExistsInError = validation.FieldErrors{{Rule: "_existsIn", Message: "This value does not exist"}}
