package querytest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A binder dumped while debugging a statement shows each placeholder with
// its value, so a wrong value can be traced to the condition that bound it.
//
// Ports: Database/ValueBinderTest::testDebugInfo
func TestValueBinderDebugInfo(t *testing.T) {
	var b database.ValueBinder
	b.Bind(":c0", "value0", "")
	b.Bind(":c1", "value1", "")
	got := b.DebugInfo()
	want := []database.Binding{{Param: ":c0", Value: "value0", Placeholder: "c0"}, {Param: ":c1", Value: "value1", Placeholder: "c1"}}
	if !reflect.DeepEqual(got.Bindings, want) {
		t.Errorf("DebugInfo().Bindings = %#v", got.Bindings)
	}
}

// A query logged or dumped while debugging shows the SQL it would run,
// its values with their types, its role and defaults, and whether it has
// run; running it changes only that last flag, and changing it afterwards
// clears the flag again, since the statement that ran is no longer the one
// the query builds.
//
// Ports: Database/Query/SelectQueryTest::testDebugInfo
func TestSelectQueryDebugInfo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("*").From("articles").
			SetDefaultTypes(map[string]string{"id": "integer"}).
			Where(map[string]any{"id": "1"})
		sql, err := q.SQL(nil)
		if err != nil {
			t.Fatal(err)
		}
		want := database.QueryDebugInfo{
			Help:         "This is a Query object, to get the results execute or iterate it.",
			SQL:          sql,
			Params:       []database.Binding{{Param: ":c0", Value: "1", Type: "integer", Placeholder: "c0"}},
			Role:         database.RoleWrite,
			DefaultTypes: map[string]string{"id": "integer"},
		}
		if got := q.DebugInfo(); !reflect.DeepEqual(got, want) {
			t.Errorf("before running: %+v\nwant %+v", got, want)
		}

		if _, err := q.All(context.Background()); err != nil {
			t.Fatal(err)
		}
		want.Executed = true
		if got := q.DebugInfo(); !reflect.DeepEqual(got, want) {
			t.Errorf("after running: %+v\nwant %+v", got, want)
		}

		// A clone has not run; a changed query has not run as it now stands.
		if q.Clone().(*database.SelectQuery).DebugInfo().Executed {
			t.Error("a clone reports Executed")
		}
		q.Where(map[string]any{"title": "x"})
		if q.DebugInfo().Executed {
			t.Error("a changed query reports Executed")
		}
		q.DecorateResults(func(r map[string]any) (map[string]any, error) { return r, nil }, false)
		if got := q.DebugInfo().Decorators; got != 1 {
			t.Errorf("Decorators = %d", got)
		}
	})
}

// Dumping a query that is still being built must not fail: the summary
// says the SQL cannot be generated yet and lists no values, and keeps the
// reason for whoever is debugging it.
//
// Ports: Database/QueryTest::testDebugInfoIncompleteQuery
func TestQueryDebugInfoIncomplete(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	got := c.SelectQuery().From("articles").DebugInfo()
	if got.SQL != database.QueryIncompleteSQL || len(got.Params) != 0 || got.Params == nil || !errors.Is(got.Err, database.ErrEmptySelect) {
		t.Errorf("DebugInfo = %+v", got)
	}
}
