package tabletest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Find().All reads every row into typed entities: integers, a NULL into a
// nil pointer, booleans, floats, a reserved-word column and a timestamp,
// on each database.
func TestFindAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		got, err := table.Find().All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("got %d articles", len(got))
		}
		byID := map[int]ormtest.Article{got[0].ID: got[0], got[1].ID: got[1]}
		first, second := byID[1], byID[2]
		if first.UserID != 7 || first.Title != "First" || first.Body == nil || *first.Body != "Body one" ||
			!first.Published || first.Score != 1.5 || first.Order != 3 {
			t.Errorf("first = %+v", first)
		}
		if want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC); !first.Created.Equal(want) {
			t.Errorf("created = %v, want %v", first.Created, want)
		}
		if second.Body != nil || second.Published || second.Score != 2 {
			t.Errorf("second = %+v", second)
		}
	})
}

// The table name defaults to the underscored alias, the alias to the table
// name, the connection to "default".
func TestTableNames(t *testing.T) {
	table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "LoveBoats"})
	if table.TableName() != "love_boats" || table.Alias() != "LoveBoats" {
		t.Errorf("table %q alias %q", table.TableName(), table.Alias())
	}
	table = orm.NewTable[ormtest.Article](orm.TableConfig{Table: "stuffs"})
	if table.TableName() != "stuffs" || table.Alias() != "stuffs" {
		t.Errorf("table %q alias %q", table.TableName(), table.Alias())
	}
}

// A table without a connection, or a row that does not fit the entity, is
// an error from All, not a panic.
func TestFindAllErrors(t *testing.T) {
	table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: "orm_missing"})
	if _, err := table.Find().All(context.Background()); !errors.Is(err, datasource.ErrMissingConfig) {
		t.Errorf("missing connection: %v", err)
	}

	type BadTitle struct {
		ID    int
		Title int
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		bad := orm.NewTable[BadTitle](orm.TableConfig{Alias: "Articles", Connection: name})
		if _, err := bad.Find().All(context.Background()); err == nil || !strings.Contains(err.Error(), "column title") {
			t.Errorf("unconvertible title: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		good := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		if _, err := good.Find().All(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled: %v", err)
		}
	})
}

// Entity types are checked when the table is made: a programming error.
func TestNewTablePanics(t *testing.T) {
	for name, fn := range map[string]func(){
		"not a struct": func() { orm.NewTable[int](orm.TableConfig{Alias: "X"}) },
		"no fields":    func() { orm.NewTable[struct{ x int }](orm.TableConfig{Alias: "X"}) },
		"no name":      func() { orm.NewTable[ormtest.Article](orm.TableConfig{}) },
		"duplicate": func() {
			orm.NewTable[struct {
				A int `orm:"x"`
				B int `orm:"x"`
			}](orm.TableConfig{Alias: "X"})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}
