package tabletest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Get reads one entity by its primary key: the way a controller's view,
// edit and delete actions load the record their URL names.
//
// Ports: ORM/TableTest::testGet
func TestGet(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: ormtest.Connect(t, kind, dsn)})
		got, err := table.Get(context.Background(), 2)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != 2 || got.Title != "Second" {
			t.Fatalf("Get(2) = %+v", got)
		}
		if got, err := table.Get(context.Background(), []any{1}); err != nil || got.Title != "First" {
			t.Fatalf("Get([1]) = %+v, %v", got, err)
		}
	})
}

// A key that names no row is a RecordNotFoundError, which a request
// answers with 404.
//
// Ports: ORM/TableTest::testGetNotFoundException
func TestGetNotFound(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: ormtest.Connect(t, kind, dsn)})
		_, err := table.Get(context.Background(), 10)
		var nf *datasource.RecordNotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("err = %v, want a RecordNotFoundError", err)
		}
		if want := "record not found in table `articles`"; err.Error() != want {
			t.Errorf("message %q, want %q", err.Error(), want)
		}
	})
}

// A nil key, or one with more values than the key has columns, is a
// programming error that names the values, never a query.
//
// Ports: ORM/TableTest::testGetExceptionOnNoData, ORM/TableTest::testGetExceptionOnTooMuchData
func TestGetInvalidPrimaryKey(t *testing.T) {
	table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: "no_such_connection"})
	for _, c := range []struct {
		key  any
		want string
	}{
		{nil, "record not found in table `articles` with primary key `[NULL]`"},
		{[]any{1, "two"}, "record not found in table `articles` with primary key `[1, 'two']`"},
		{[]any{}, "record not found in table `articles` with primary key `[NULL]`"},
	} {
		_, err := table.Get(context.Background(), c.key)
		var ipk *datasource.InvalidPrimaryKeyError
		if !errors.As(err, &ipk) || err.Error() != c.want {
			t.Errorf("Get(%v) = %v, want %q", c.key, err, c.want)
		}
	}
}
