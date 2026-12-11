package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Author is an entity that keeps validation errors.
type Author struct {
	orm.Entity
	ID   int
	Name string
}

func Never(context.Context, *Author) (bool, error) { return false, nil }

func Authors() *orm.Table[Author] {
	return orm.NewTable[Author](orm.TableConfig{Alias: "Authors"})
}

// CreateTable makes a table on a fresh database and returns the
// connection name.
func CreateTable(t *testing.T, kind, dsn, columns string, table string) string {
	t.Helper()
	name := Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	if _, err := c.(*database.Connection).Execute(context.Background(), "CREATE TABLE "+table+" (id "+pk+", "+columns+")"); err != nil {
		t.Fatal(err)
	}
	return name
}
