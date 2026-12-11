package querytest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testCountWithRebinding, ORM/Query/SelectQueryTest::testCountCacheClearedOnBind
// A query with placeholders in its conditions is counted with the values
// bound last: binding again drops the count kept from before, so a
// paginator reusing one query for several ranges never shows a stale
// total.
func TestQueryCountRebinding(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		addThirdArticle(t, kind, name)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		q := articles.Find().
			Where("id >= :start").
			Where("id <= :end").
			Bind(":start", 1, "integer").
			Bind(":end", 3, "integer")
		if n, err := q.Count(ctx); err != nil || n != 3 {
			t.Fatalf("Count = %d, %v; want 3", n, err)
		}
		q.Bind(":start", 2, "integer").Bind(":end", 2, "integer")
		if n, err := q.Count(ctx); err != nil || n != 1 {
			t.Fatalf("Count after rebinding = %d, %v; want 1", n, err)
		}

		// The count is kept until a Bind changes the query.
		runs := 0
		counted := articles.Find().Counter(func(context.Context, *orm.Query[ormtest.Article]) (int, error) {
			runs++
			return runs, nil
		})
		counted.Bind(":start", "value1").Bind(":end", "value2")
		first, _ := counted.Count(ctx)
		counted.Bind(":start", "new_value1").Bind(":end", "new_value2")
		second, _ := counted.Count(ctx)
		third, _ := counted.Count(ctx)
		if first != 1 || second != 2 || third != 2 || runs != 2 {
			t.Errorf("counts %d, %d, %d after %d runs; want 1, 2, 2 after 2", first, second, third, runs)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCountCache, ORM/Query/SelectQueryTest::testCountCacheDirty
// Count runs one query however often it is asked (a template showing the
// total twice), and any change to the query makes the next Count run
// again.
func TestQueryCountCache(t *testing.T) {
	articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles"})
	ctx := context.Background()
	runs := 0
	q := articles.Find().Counter(func(context.Context, *orm.Query[ormtest.Article]) (int, error) {
		runs++
		return runs, nil
	})
	first, _ := q.Count(ctx)
	again, _ := q.Count(ctx)
	if first != 1 || again != 1 || runs != 1 {
		t.Fatalf("counts %d, %d after %d runs; want 1, 1 after one", first, again, runs)
	}
	q.Where(map[string]any{"dirty": "cache"})
	second, _ := q.Count(ctx)
	third, _ := q.Count(ctx)
	if second != 2 || third != 2 || runs != 2 {
		t.Errorf("counts %d, %d after %d runs; want 2, 2 after two", second, third, runs)
	}

	// A failed count is not kept.
	failing := articles.Find().Counter(func(context.Context, *orm.Query[ormtest.Article]) (int, error) {
		return 0, errors.New("down")
	})
	if _, err := failing.Count(ctx); err == nil {
		t.Error("the counter's error was not returned")
	}
	if _, err := failing.Count(ctx); err == nil {
		t.Error("a failed count was kept")
	}
}

// Ports: ORM/Query/SelectQueryTest::testCountWithExpressions, ORM/Query/SelectQueryTest::testCountWithGroup, ORM/Query/SelectQueryTest::testCountWithCustomCounter
// A query selecting an expression or grouping its rows is counted by the
// rows it returns (one per group), not by the rows it reads; a Counter
// can count another way, getting a copy of the query it may change.
func TestQueryCountComplex(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		addThirdArticle(t, kind, name)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		q := articles.Find()
		q.SelectAs("title", database.FunctionsBuilder{}.Concat([]any{database.NewIdentifierExpression("title"), "test"})).
			Where(map[string]any{"id": 1})
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 1 || rows[0].Title != "Firsttest" {
			t.Fatalf("All = %+v, %v", rows, err)
		}
		if n, err := q.Count(ctx); err != nil || n != 1 {
			t.Errorf("Count with an expression = %d, %v; want 1", n, err)
		}

		grouped := articles.Find()
		grouped.Select("user_id").SelectAs("s", database.FunctionsBuilder{}.Sum(database.NewIdentifierExpression("id"))).GroupBy("user_id")
		if n, err := grouped.Count(ctx); err != nil || n != 2 {
			t.Errorf("Count with a group = %d, %v; want 2", n, err)
		}

		custom := articles.Find()
		custom.Select("user_id").SelectAs("s", database.FunctionsBuilder{}.Sum(database.NewIdentifierExpression("id"))).
			Where(map[string]any{"id >": 2}).
			GroupBy("user_id").
			Counter(func(ctx context.Context, c *orm.Query[ormtest.Article]) (int, error) {
				if c == custom {
					t.Error("the counter got the query itself, not a copy")
				}
				return c.Reset(database.ClauseSelect, database.ClauseGroup).Count(ctx)
			})
		if n, err := custom.Count(ctx); err != nil || n != 1 {
			t.Errorf("Count with a counter = %d, %v; want 1", n, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCountWithContainCallingAll, ORM/Query/SelectQueryTest::testCountWithBufferedResultsDisabled
// Counting a query that contains associations, after reading its rows or
// with the association added by a beforeFind listener, counts the rows of
// the query's own table; and the count leaves nothing open on the
// connection, so the rows can still be read after it (gocake closes the
// count's statement before Count returns; CakePHP's case is about MySQL's
// unbuffered statements).
func TestQueryCountWithContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		ctx := context.Background()
		q := stories.Find().Select("id", "title").Contain("Authors").Limit(2)
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 2 {
			t.Fatalf("All = %d rows, %v; want 2", len(rows), err)
		}
		if n, err := q.Count(ctx); err != nil || n != 4 {
			t.Errorf("Count after All = %d, %v; want 4", n, err)
		}

		stories.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Story], _ bool) error {
			q.Contain("Authors")
			return nil
		})
		q = stories.Find()
		if n, err := q.Count(ctx); err != nil || n != 4 {
			t.Errorf("Count = %d, %v; want 4", n, err)
		}
		rows, err = q.All(ctx)
		if err != nil || len(rows) != 4 || rows[0].Author == nil {
			t.Errorf("All after Count = %d rows, %v (authors loaded: %v)", len(rows), err, len(rows) > 0 && rows[0].Author != nil)
		}
	})
}

// RoleItem is a row of role_items, the table the connection role cases
// count.
type RoleItem struct {
	ID  int
	Grp int
}

// Ports: ORM/Query/SelectQueryTest::testCountUsesConnectionRole
// A query told to read from the replica counts there too, the grouped,
// combined and expression queries counted through a wrapping query
// included; without UseReadRole (or after UseWriteRole) it counts on the
// primary. Only the read database has rows here, so a count on the wrong
// one is 0.
func TestQueryCountUsesConnectionRole(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		readConfig, err := datasource.ParseDSN(testdb.New(t, kind))
		if err != nil {
			t.Fatal(err)
		}
		config["read"] = readConfig
		name := "orm_count_role_" + kind
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		if conn.RoleDriver(database.RoleRead) == conn.RoleDriver(database.RoleWrite) {
			t.Fatal("the roles share a driver")
		}
		create := "CREATE TABLE role_items (id INTEGER PRIMARY KEY, grp INTEGER)"
		if _, err := conn.Execute(ctx, create); err != nil {
			t.Fatal(err)
		}
		readName := name + "_read"
		if err := datasource.SetConfig(readName, readConfig); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(readName) })
		rc, err := datasource.Get(readName)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []string{create, "INSERT INTO role_items (id, grp) VALUES (1, 1), (2, 1), (3, 2)"} {
			if _, err := rc.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}

		items := orm.NewTable[RoleItem](orm.TableConfig{Alias: "RoleItems", Table: "role_items", Connection: name})
		factories := []struct {
			name  string
			want  int
			query func() *orm.Query[RoleItem]
		}{
			{"simple", 3, func() *orm.Query[RoleItem] { return items.Find() }},
			{"group", 2, func() *orm.Query[RoleItem] { return items.Find().Select("grp").GroupBy("grp") }},
			{"distinct", 2, func() *orm.Query[RoleItem] { return items.Find().Select("grp").Distinct() }},
			{"having", 1, func() *orm.Query[RoleItem] {
				return items.Find().Select("grp").GroupBy("grp").
					Having(map[string]any{"COUNT(*) >": 1}, map[string]string{"COUNT(*)": "integer"})
			}},
			{"union", 2, func() *orm.Query[RoleItem] {
				return items.Find().Select("grp").Where(map[string]any{"id": 1}).
					Union(items.Find().Select("grp").Where(map[string]any{"id": 3}))
			}},
			{"intersect", 1, func() *orm.Query[RoleItem] {
				return items.Find().Select("grp").Intersect(items.Find().Select("grp").Where(map[string]any{"id": 3}))
			}},
			{"expression field", 3, func() *orm.Query[RoleItem] {
				return items.Find().SelectAs("next", database.NewQueryExpression("grp + 1", nil, "AND"))
			}},
			{"nested order", 3, func() *orm.Query[RoleItem] {
				q := items.Find().OrderBy(database.NewQueryExpression(map[string]any{"grp": 1}, nil, "AND"))
				if _, err := q.SQL(ctx); err != nil {
					t.Fatal(err)
				}
				return q
			}},
		}
		for _, f := range factories {
			if n, err := f.query().UseReadRole().Count(ctx); err != nil || n != f.want {
				t.Errorf("%s: Count on the read role = %d, %v; want %d", f.name, n, err, f.want)
			}
			if n, err := f.query().Count(ctx); err != nil || n != 0 {
				t.Errorf("%s: Count on the default role = %d, %v; want 0 (the write role)", f.name, n, err)
			}
			if n, err := f.query().UseReadRole().UseWriteRole().Count(ctx); err != nil || n != 0 {
				t.Errorf("%s: Count after UseWriteRole = %d, %v; want 0", f.name, n, err)
			}
		}
		rows, err := items.Find().UseReadRole().Select("grp").GroupBy("grp").OrderByAsc("grp").All(ctx)
		if err != nil || len(rows) != 2 || rows[0].Grp != 1 || rows[1].Grp != 2 {
			t.Errorf("grouped rows on the read role = %+v, %v", rows, err)
		}
	})
}

// Reset of a clause the ORM query does not hold is a programming error
// the query reports when it runs, as database.SelectQuery.Reset does.
func TestQueryResetUnknownClause(t *testing.T) {
	articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles"})
	_, err := articles.Find().Reset(database.ClauseEpilog).Count(context.Background())
	if !errors.Is(err, database.ErrInvalidQuery) {
		t.Errorf("err = %v, want ErrInvalidQuery", err)
	}
}
