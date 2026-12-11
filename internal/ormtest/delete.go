package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// SeedAuthors makes an authors table with four rows and returns it.
func SeedAuthors(t *testing.T, kind, dsn string) *orm.Table[Author] {
	t.Helper()
	table, _ := SeedAuthorsOn(t, kind, dsn)
	return table
}

// SeedAuthorsOn is seedAuthors also returning the connection name.
func SeedAuthorsOn(t *testing.T, kind, dsn string) (*orm.Table[Author], string) {
	t.Helper()
	name := CreateTable(t, kind, dsn, "name VARCHAR(50)", "authors")
	table := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Connection: name})
	for _, n := range []string{"mariano", "nate", "larry", "garrett"} {
		if saved, err := table.Save(context.Background(), &Author{Name: n}); err != nil || !saved {
			t.Fatal(saved, err)
		}
	}
	return table, name
}
