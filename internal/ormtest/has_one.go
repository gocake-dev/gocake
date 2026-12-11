package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Writer is an author with the one bio that points to it.
type Writer struct {
	orm.Entity
	ID   int
	Name string
	Bio  *Bio
}

// Bio belongs to a writer by author_id, or by author_name for the
// binding-key test.
type Bio struct {
	orm.Entity
	ID         int
	AuthorID   *int
	AuthorName *string
	Body       string
}

// SeedWriters makes the authors fixture (mariano 1, nate 2, larry 3,
// garrett 4) and a bios table with a bio for nate and one for garrett, and
// returns the writers and bios tables without associations.
func SeedWriters(t *testing.T, kind, dsn string) (*orm.Table[Writer], *orm.Table[Bio], string) {
	t.Helper()
	_, name := SeedAuthorsOn(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE bios (id " + pk + ", author_id INTEGER NULL, author_name VARCHAR(50) NULL, body VARCHAR(50))",
		"INSERT INTO bios (author_id, author_name, body) VALUES (2, 'nate', 'Nate writes'), (4, 'garrett', 'Garrett writes')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	bios := orm.NewTable[Bio](orm.TableConfig{Alias: "Bios", Connection: name})
	return WritersOn(name), bios, name
}

// WritersOn returns a writers table without associations on the
// connection called name.
func WritersOn(name string) *orm.Table[Writer] {
	return orm.NewTable[Writer](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
}
