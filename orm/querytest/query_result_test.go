package querytest

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testFirstDirtyQuery, ORM/Query/SelectQueryTest::testFirstUnbuffered
// First on a query that has not run limits the query itself to one row,
// as CakePHP does: the database reads one row, and the query keeps the
// limit, so a caller reusing it sees what CakePHP's callers see.
func TestFirstDirtyQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		q := articles.Find().Select("id")
		row, err := q.FirstRow(ctx)
		if err != nil || !reflect.DeepEqual(row, map[string]any{"id": int64(1)}) {
			t.Fatalf("FirstRow = %#v, %v", row, err)
		}
		if all, err := q.All(ctx); err != nil || len(all) != 1 {
			t.Errorf("All after FirstRow = %+v, %v; want the query limited to 1", all, err)
		}
		first, err := q.Select("id").First(ctx)
		if err != nil || first == nil || first.ID != 1 || first.Title != "" {
			t.Errorf("First = %+v, %v", first, err)
		}

		q = articles.Find()
		if first, err = q.First(ctx); err != nil || first == nil || first.ID != 1 {
			t.Fatalf("First = %+v, %v", first, err)
		}
		sql, err := q.SQL(ctx)
		if err != nil || !strings.Contains(sql, "LIMIT 1") {
			t.Errorf("SQL after First = %q, %v; want LIMIT 1", sql, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFirstCleanQuery, ORM/Query/SelectQueryTest::testFirstSameResult
// A query keeps what it read: First after All is All's first entity
// (the same one, read no second time), and All again returns the same
// result. FirstRow, like CakePHP's first() after enableHydration(false),
// limits the query and reads it again.
func TestFirstCleanQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		q := articles.Find().Select("id")
		all, err := q.All(ctx)
		if err != nil || len(all) != 2 {
			t.Fatalf("All = %+v, %v", all, err)
		}
		first, err := q.First(ctx)
		if err != nil || first != &all[0] {
			t.Fatalf("First = %p (%v), want All's first entity %p", first, err, &all[0])
		}
		again, err := q.All(ctx)
		if err != nil || len(again) != 2 || &again[0] != &all[0] {
			t.Errorf("All again = %+v, %v; want the kept result", again, err)
		}

		row, err := q.FirstRow(ctx)
		if err != nil || !reflect.DeepEqual(row, map[string]any{"id": int64(1)}) {
			t.Fatalf("FirstRow = %#v, %v", row, err)
		}
		if sql, err := q.SQL(ctx); err != nil || !strings.Contains(sql, "LIMIT 1") {
			t.Errorf("SQL after FirstRow = %q, %v; want LIMIT 1", sql, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testClearResult
// A query keeps its count and its entities until ClearResult (or a
// builder method) drops them: a caller that changed rows in between asks
// for them again and sees the change.
func TestClearResult(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()

		q := m.Articles.Find()
		count, err := q.Count(ctx)
		if err != nil || count != 3 {
			t.Fatalf("Count = %d, %v", count, err)
		}
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 3 {
			t.Fatalf("All = %+v, %v", rows, err)
		}
		if ok, err := m.Articles.Delete(ctx, &rows[0]); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if again, err := q.All(ctx); err != nil || len(again) != 3 {
			t.Errorf("All before ClearResult = %d entities, %v; want the kept 3", len(again), err)
		}
		if q.ClearResult() != q {
			t.Error("ClearResult does not return the query")
		}
		if count, err = q.Count(ctx); err != nil || count != 2 {
			t.Errorf("Count after ClearResult = %d, %v", count, err)
		}
		if rows, err = q.All(ctx); err != nil || len(rows) != 2 {
			t.Errorf("All after ClearResult = %+v, %v", rows, err)
		}
		if rows, err = q.Where(map[string]any{"Articles.id": 2}).All(ctx); err != nil || len(rows) != 1 || rows[0].ID != 2 {
			t.Errorf("All after Where = %+v, %v; a builder method drops the result", rows, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testSetResult
// A result given with SetResult is what All returns, an empty one too,
// without reading the database: a Model.beforeFind cache answers a query
// this way.
func TestSetResult(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		q := articles.Find()
		q.SetResult([]ormtest.Article{{ID: 9, Title: "Kept"}})
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != 9 {
			t.Fatalf("All = %+v, %v", rows, err)
		}
		again, err := q.All(ctx)
		if err != nil || &again[0] != &rows[0] {
			t.Errorf("All again = %+v, %v; want the same result", again, err)
		}
		q.SetResult([]ormtest.Article{})
		if rows, err = q.All(ctx); err != nil || len(rows) != 0 {
			t.Errorf("All of an empty result = %+v, %v", rows, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCleanCopy
// CleanCopy keeps what the query finds (contain, matching) and drops how
// it pages and orders, the start of a count or a subquery; the copy is
// independent, so building on it leaves the query as it was.
func TestCleanCopy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		orm.AddHasMany(m.Articles, "Comments", m.Comments, orm.HasManyConfig{})
		ctx := context.Background()

		q := m.Articles.Find().Offset(10).Limit(1).OrderByDesc("Articles.id").
			Contain("Comments").Matching("Comments")
		c, err := q.CleanCopy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if c == q {
			t.Fatal("CleanCopy returned the query")
		}
		if !slices.Equal(c.Contained(), q.Contained()) || !slices.Equal(c.Contained(), []string{"Comments"}) {
			t.Errorf("Contained = %v, want %v", c.Contained(), q.Contained())
		}
		copySQL, err := c.SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, clause := range []string{"LIMIT", "OFFSET", "ORDER BY"} {
			if strings.Contains(copySQL, clause) {
				t.Errorf("copy has %s: %s", clause, copySQL)
			}
		}
		if !strings.Contains(copySQL, "INNER JOIN") {
			t.Errorf("copy lost the matching join: %s", copySQL)
		}
		rows, err := c.All(ctx)
		if err != nil || len(rows) != 2 || rows[0].Matching.Comments == nil || len(rows[0].Comments) != 1 {
			t.Errorf("copy's All = %+v, %v", rows, err)
		}

		c.ClearContain().Matching("Tags")
		if !slices.Equal(q.Contained(), []string{"Comments"}) {
			t.Errorf("query's Contained after changing the copy = %v", q.Contained())
		}
		sql, err := q.SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(sql, "tags") {
			t.Errorf("the copy's matching reached the query: %s", sql)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCleanCopyRetainsBindings
// The copy keeps the values bound to the query's placeholders, or its
// conditions could not run.
func TestCleanCopyRetainsBindings(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		q := articles.Find().Offset(10).Limit(1).
			Where("id BETWEEN :start AND :end").
			OrderByDesc("Articles.id").
			Bind(":start", 1).Bind(":end", 2)
		c, err := q.CleanCopy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.All(ctx)
		if err != nil || len(rows) != 2 {
			t.Errorf("copy's All = %+v, %v", rows, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCleanCopyBeforeFind
// Model.beforeFind runs on the copy before its order and limit are
// dropped, so a listener's limit and order do not survive either: a
// count of the copy counts every row.
func TestCleanCopyBeforeFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		articles.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Article], _ bool) error {
			q.Limit(5).OrderByDesc("Articles.title")
			return nil
		})
		ctx := context.Background()

		q := articles.Find().Offset(10).Limit(1).OrderByDesc("Articles.id")
		c, err := q.CleanCopy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if c == q {
			t.Fatal("CleanCopy returned the query")
		}
		sql, err := c.SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, clause := range []string{"LIMIT", "OFFSET", "ORDER BY"} {
			if strings.Contains(sql, clause) {
				t.Errorf("copy has %s: %s", clause, sql)
			}
		}
		if rows, err := c.All(ctx); err != nil || len(rows) != 2 {
			t.Errorf("copy's All = %+v, %v", rows, err)
		}
	})
}
