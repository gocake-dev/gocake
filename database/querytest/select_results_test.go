package querytest

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// asInt reads an untyped value as the drivers return it (int64, or text
// on MySQL's text protocol) as an int64.
func asInt(t *testing.T, v any) int64 {
	t.Helper()
	n, err := strconv.ParseInt(fmt.Sprint(v), 10, 64)
	if err != nil {
		t.Fatalf("%v (%T) is not an integer", v, v)
	}
	return n
}

// Ports: Database/Query/SelectQueryTest::testAll, Database/Query/SelectQueryTest::testAllNoDuplicateTypeCasting
// All passes every row through the decorators and keeps the rows until the
// query changes, so code that reads the results twice does not run the
// query twice; a changed query (or select type map) runs again and is
// converted with the new types, not the ones of the first run.
func TestSelectQueryAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("id", "title").From("articles").
			DecorateResults(func(row map[string]any) (map[string]any, error) {
				row["generated"] = "test"
				return row, nil
			}, false)
		rows := dbtest.All(t, q)
		if len(rows) != 3 {
			t.Fatalf("rows = %v, want 3", rows)
		}
		for _, row := range rows {
			if row["generated"] != "test" {
				t.Errorf("row %v not decorated", row)
			}
		}
		if _, err := c.Execute(context.Background(), "DELETE FROM articles WHERE author_id = 3"); err != nil {
			t.Fatal(err)
		}
		if rows := dbtest.All(t, q); len(rows) != 3 {
			t.Errorf("unchanged query: %d rows, want the 3 kept", len(rows))
		}
		q.Reset(database.ClauseSelect).Select("id")
		if rows := dbtest.All(t, q); len(rows) != 2 {
			t.Errorf("changed query: %d rows, want 2 after running again", len(rows))
		}

		q = c.SelectQuery().SelectAs("a", database.NewQueryExpression("1.5", nil, "")).
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"a": "integer"}))
		if got := dbtest.All(t, q); !reflect.DeepEqual(got, []map[string]any{{"a": int64(1)}}) {
			t.Errorf("as integer: %#v", got)
		}
		q.SetSelectTypeMap(database.NewTypeMap(map[string]string{"a": "float"}))
		if got := dbtest.All(t, q); !reflect.DeepEqual(got, []map[string]any{{"a": 1.5}}) {
			t.Errorf("as float: %#v, want 1.5", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCastResults, Database/Query/SelectQueryTest::testCastResultsDisable, Database/Query/SelectQueryTest::testObtainingResultsCastingMode
// Selected fields are converted to Go values by their types, aliases
// included, whatever the driver returns for them (a boolean column is an
// integer on SQLite and MySQL); casting can be turned off to get what the
// driver reads.
func TestSelectQueryCastResults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		got := dbtest.All(t, c.SelectQuery().Select("user_id", "is_active").SelectAs("a", "is_active").From("profiles").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"user_id": "integer", "is_active": "boolean", "a": "integer"})).
			Where(map[string]any{"user_id": 1}))
		want := []map[string]any{{"user_id": int64(1), "is_active": false, "a": int64(0)}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("cast = %#v, want %#v", got, want)
		}

		q := c.SelectQuery()
		if !q.ResultsCastingEnabled() {
			t.Error("casting is off on a new query")
		}
		q.SelectAs("a", "id").From("profiles").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"a": "datetime"})).
			Limit(1).DisableResultsCasting()
		if q.ResultsCastingEnabled() {
			t.Error("casting still on after DisableResultsCasting")
		}
		got = dbtest.All(t, q)
		if len(got) != 1 || asInt(t, got[0]["a"]) != 1 {
			t.Errorf("uncast = %#v, want a = 1 as read", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testDefaultTypes
// The query's default types convert the values of conditions, so a
// time.Time compared with a datetime column is bound as that column's
// text; a type given with the condition wins over the default.
func TestSelectQueryDefaultTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery()
		if d := q.DefaultTypes(); len(d) != 0 {
			t.Errorf("DefaultTypes = %v, want none", d)
		}
		types := map[string]string{"id": "integer", "created": "datetime"}
		if q.SetDefaultTypes(types) != q {
			t.Error("SetDefaultTypes does not return the query")
		}
		if d := q.DefaultTypes(); !reflect.DeepEqual(d, types) {
			t.Errorf("DefaultTypes = %v, want %v", d, types)
		}
		q.Select("id", "comment").From("comments").
			Where(map[string]any{"created >=": time.Date(2007, 3, 18, 10, 55, 0, 0, time.UTC)})
		got := dbtest.All(t, q)
		if len(got) != 1 || asInt(t, got[0]["id"]) != 6 || got[0]["comment"] != "Second Comment for Second Article" {
			t.Errorf("rows = %v, want comment 6", got)
		}

		q.Reset(database.ClauseWhere).Where(map[string]any{"created >=": time.Date(2007, 3, 18, 10, 50, 0, 0, time.UTC)},
			map[string]string{"created": "date"})
		if got := dbtest.All(t, q); len(got) != 6 {
			t.Errorf("%d rows, want all 6 compared with the date", len(got))
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testDecorateResults
// Decorators run in the order they were added, each on the row the one
// before returned; overwrite replaces them and nil with overwrite removes
// them all.
func TestSelectQueryDecorateResults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("id", "title").From("articles").OrderBy(map[string]any{"id": "ASC"}).
			DecorateResults(func(row map[string]any) (map[string]any, error) {
				row["modified_id"] = asInt(t, row["id"]) + 1
				return row, nil
			}, false)
		for _, row := range dbtest.All(t, q) {
			if row["modified_id"] != asInt(t, row["id"])+1 {
				t.Errorf("row %v: modified_id not id + 1", row)
			}
		}
		q.DecorateResults(func(row map[string]any) (map[string]any, error) {
			row["modified_id"] = row["modified_id"].(int64) - 1
			return row, nil
		}, false)
		for _, row := range dbtest.All(t, q) {
			if row["modified_id"] != asInt(t, row["id"]) {
				t.Errorf("row %v: modified_id not id", row)
			}
		}
		q.DecorateResults(func(row map[string]any) (map[string]any, error) {
			row["foo"] = "bar"
			return row, nil
		}, true)
		if n := len(q.ResultDecorators()); n != 1 {
			t.Errorf("%d decorators after overwrite, want 1", n)
		}
		for _, row := range dbtest.All(t, q) {
			if _, ok := row["modified_id"]; ok || row["foo"] != "bar" {
				t.Errorf("row %v: want only foo added", row)
			}
		}
		for _, row := range dbtest.All(t, q.DecorateResults(nil, true)) {
			if _, ok := row["foo"]; ok {
				t.Errorf("row %v still decorated", row)
			}
			if _, ok := row["modified_id"]; ok {
				t.Errorf("row %v still decorated", row)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectTypeConversion
// The select type map names fields by their alias, and a type set as an
// instance (a datetime variant) converts like a mapped one.
func TestSelectQueryTypeConversion(t *testing.T) {
	dbtest.KeepTypeMap(t)
	database.SetType("custom_datetime", database.NewDateTimeType("custom_datetime"))
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("id", "comment").SelectAs("the_date", "created").Select("updated").
			From("comments").Limit(1)
		q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "the_date": "datetime", "updated": "custom_datetime"})
		got := dbtest.All(t, q)
		if len(got) != 1 {
			t.Fatalf("rows = %v", got)
		}
		if _, ok := got[0]["id"].(int64); !ok {
			t.Errorf("id = %#v, want int64", got[0]["id"])
		}
		for _, f := range []string{"the_date", "updated"} {
			if _, ok := got[0][f].(time.Time); !ok {
				t.Errorf("%s = %#v, want time.Time", f, got[0][f])
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectTypeMap
// A new query has an empty select type map; a map given to the query is
// the one it uses.
func TestSelectQuerySelectTypeMap(t *testing.T) {
	q := (&database.Connection{}).SelectQuery()
	if m := q.SelectTypeMap(); m == nil || len(m.ToMap()) != 0 {
		t.Errorf("SelectTypeMap = %v, want an empty map", m)
	}
	another := q.SelectTypeMap().Clone()
	if q.SetSelectTypeMap(another).SelectTypeMap() != another {
		t.Error("SetSelectTypeMap did not keep the map given")
	}
	q.SetSelectTypeMap(database.NewTypeMap(map[string]string{"myid": "integer"}))
	if got := q.SelectTypeMap().Type("myid"); got != "integer" {
		t.Errorf("Type(myid) = %q, want integer", got)
	}
}
