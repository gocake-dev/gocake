package querytest

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testInsert, ORM/Query/SelectQueryTest::testUpdate, ORM/Query/SelectQueryTest::testDelete
// A table's own INSERT, UPDATE and DELETE queries write to its SQL table
// without entities, rules or callbacks: bulk imports and maintenance jobs
// change many rows in one statement and learn how many changed.
func TestTableWriteQueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()

		insert, err := tables.Articles.InsertQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, err := insert.Insert("title").
			Values(map[string]any{"title": "First"}).
			Values(map[string]any{"title": "Second"}).
			Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := ormtest.Affected(t, res); n != 2 {
			t.Errorf("insert affected %d rows, want 2", n)
		}

		update, err := tables.Articles.UpdateQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, err = update.Set("title", "First").Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := ormtest.Affected(t, res); n <= 0 {
			t.Errorf("update affected %d rows, want some", n)
		}

		del, err := tables.Articles.DeleteQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, err = del.Where(map[string]any{"id >=": 1}).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := ormtest.Affected(t, res); n <= 0 {
			t.Errorf("delete affected %d rows, want some", n)
		}
		if n, err := tables.Articles.Find().Count(ctx); err != nil || n != 0 {
			t.Errorf("%d articles left (%v), want 0", n, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testUpdateWithTableExpression
// On MySQL an UPDATE may name several tables and join them in its
// conditions: retitling the articles of one author by name is one
// statement. The other databases have no multi-table UPDATE, as in
// CakePHP, whose case runs on MySQL only.
func TestUpdateQueryWithTableExpression(t *testing.T) {
	dsn := testdb.New(t, "mysql")
	tables := ormtest.SeedJoins(t, "mysql", dsn)
	ctx := context.Background()
	q, err := tables.Articles.UpdateQuery(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := q.Update(database.NewQueryExpression("articles, authors", nil, "AND")).
		Set("title", "First").
		Where([]any{"articles.author_id = authors.id"}).
		Where(map[string]any{"authors.name": "mariano"}).
		Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n := ormtest.Affected(t, res); n <= 0 {
		t.Errorf("update affected %d rows, want some", n)
	}
	rows, err := tables.Articles.Find().Select("id").Where(map[string]any{"title": "First"}).OrderByAsc("id").AllRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := ormtest.RowIDs(rows); !reflect.DeepEqual(got, []int64{1, 3}) {
		t.Errorf("retitled articles %v, want [1 3] (mariano's)", got)
	}
}

// Ports: ORM/Query/SelectQueryTest::testWith
// A query can read from a common table expression under the table's
// alias and still return the table's columns: numbering each author's
// articles in a CTE and keeping the first finds every author's first
// article in one statement.
func TestQueryWith(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		articles := tables.Articles
		ranked := articles.Find()
		for _, c := range []string{"id", "author_id", "title", "body", "published"} {
			ranked.SelectAs(c, database.NewIdentifierExpression(c))
		}
		ranked.SelectAs("row_num", ranked.Func().RowNumber().Partition("author_id").OrderBy(map[string]string{"id": "ASC"}))
		cte, err := ranked.DatabaseQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := articles.Find().
			With(database.NewCommonTableExpression("cte", cte)).
			Select("row_num").
			EnableAutoFields(true).
			FromAs(articles.Alias(), "cte").
			Where(map[string]any{"row_num": 1}, map[string]string{"row_num": "integer"}).
			OrderBy(map[string]string{"id": "ASC"}).
			AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"id": 1, "author_id": 1, "title": "First Article", "body": "First Article Body", "published": "Y", "row_num": "1"},
			{"id": 2, "author_id": 3, "title": "Second Article", "body": "Second Article Body", "published": "Y", "row_num": "1"},
		}
		if len(rows) != len(want) {
			t.Fatalf("rows %v, want %v", rows, want)
		}
		for i, row := range rows {
			for k, v := range want[i] {
				if fmt.Sprint(row[k]) != fmt.Sprint(v) {
					t.Errorf("row %d %s = %v (%T), want %v", i, k, row[k], row[k], v)
				}
			}
			if len(row) != len(want[i]) {
				t.Errorf("row %d = %v, want the keys of %v", i, row, want[i])
			}
		}
	})
}

// fnArticle reads one column named "column", CakePHP's setSchema(['column'
// => 'integer']).
type fnArticle struct {
	orm.Entity
	Column int
}

// Ports: ORM/Query/SelectQueryTest::testFunctionWithOrmQuery
// An ORM query given to an SQL function is written as a parenthesised
// subquery: a function over a set of rows takes the query that finds
// them.
func TestFunctionWithOrmQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[fnArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		sq, err := articles.Find().Select("column").DatabaseQuery(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		fn := database.NewFunctionExpression("MyFunction", []any{sq}, nil, "")
		sql, err := fn.SQL(&database.ValueBinder{})
		if err != nil {
			t.Fatal(err)
		}
		got := regexp.MustCompile("[`\"\\[\\]]").ReplaceAllString(sql, "")
		if want := "MyFunction((SELECT Articles.column AS Articles__column FROM articles Articles))"; got != want {
			t.Errorf("SQL %q, want %q", got, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHavingOnAnAggregatedField
// HAVING can filter on an aggregate selected under an alias: a report of
// the authors with at least two articles counts and filters in SQL.
// CakePHP's posts fixture has the articles fixture's authors (two by
// author 1, one by author 3), so articles stands in for it.
func TestHavingOnAnAggregatedField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		posts := orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "posts", Table: "articles", Connection: jt.Name})
		q := posts.Find()
		rows, err := q.Select("posts.author_id").
			SelectAs("post_count", q.Func().Count(database.NewIdentifierExpression("posts.id"))).
			GroupBy("posts.author_id").
			Having(database.NewQueryExpression(nil, nil, "AND").Gte("post_count", 2, "integer")).
			AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"author_id": int64(1), "post_count": int64(2)}}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows %v, want %v", rows, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCustomBindings
// A condition written as SQL with a named placeholder gets its value from
// Bind, for counting and for reading alike: hand-written SQL stays
// parameterised.
func TestQueryCustomBindings(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		q := tables.Articles.Find().Where(map[string]any{"id >": 1})
		q.Where(func(exp, _ *database.QueryExpression) any {
			return exp.Add("author_id = :author", nil)
		})
		q.Bind(":author", 1, "integer")
		if n, err := q.Count(ctx); err != nil || n != 1 {
			t.Errorf("count %d (%v), want 1", n, err)
		}
		first, err := q.First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if first == nil || first.ID != 3 {
			t.Errorf("first %+v, want article 3", first)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testSelectRandom
// RAND() is written for each database so that it returns a float in
// [0, 1): a random pick reads the same on all three.
func TestSelectRandom(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		q := tables.Articles.Find()
		rows, err := q.SelectAs("s", q.Func().Rand()).AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		s, ok := rows[0]["s"].(float64)
		if !ok || s < 0 || s >= 1 {
			t.Errorf("s = %v (%T), want a float in [0, 1)", rows[0]["s"], rows[0]["s"])
		}
	})
}
