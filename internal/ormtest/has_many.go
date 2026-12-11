package ormtest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Penman is an author with the articles (tales) that point to it.
type Penman struct {
	orm.Entity
	ID     int
	Name   string
	Tales  []Tale
	Things []Tale
}

// Tale is CakePHP's Article fixture, belonging to a Penman by author_id.
type Tale struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *Penman
	Notes    []Remark
}

// Remark belongs to a tale, so that a tale's notes can be deleted with it.
type Remark struct {
	orm.Entity
	ID     int
	TaleID int
	Body   string
}

// SeedTales makes the authors and articles fixtures as penmen and tales
// (tales 1 and 3 by mariano, 2 by larry, 4 by nobody) and returns both
// tables without associations, and the connection's name. Tales 1 and 2
// have notes.
func SeedTales(t *testing.T, kind, dsn string) (*orm.Table[Penman], *orm.Table[Tale], string) {
	t.Helper()
	_, name := SeedAuthorsOn(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE tales (id " + pk + ", author_id INTEGER NULL, title VARCHAR(50))",
		"INSERT INTO tales (author_id, title) VALUES (1, 'First Article'), (3, 'Second Article'), (1, 'Third Article'), (NULL, 'Anonymous')",
		"CREATE TABLE notes (id " + pk + ", tale_id INTEGER NOT NULL, body VARCHAR(50))",
		"INSERT INTO notes (tale_id, body) VALUES (1, 'one'), (1, 'two'), (2, 'three')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	penmen := orm.NewTable[Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
	tales := orm.NewTable[Tale](orm.TableConfig{Alias: "Tales", Connection: name})
	return penmen, tales, name
}

// TaleIDs returns the ids of tales, sorted: CakePHP's tests sort the
// association by id, which gocake's hasMany has no option for yet.
func TaleIDs(tales []Tale) []int {
	ids := []int{}
	for _, t := range tales {
		ids = append(ids, t.ID)
	}
	slices.Sort(ids)
	return ids
}
