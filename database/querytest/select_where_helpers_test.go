package querytest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// menuLinkTreesFixture creates CakePHP's menu_link_trees fixture: 18
// links, 5 of them without a parent.
func menuLinkTreesFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.Execute(ctx, "CREATE TABLE menu_link_trees (id INTEGER PRIMARY KEY, title VARCHAR(255), parent_id INTEGER NULL)"); err != nil {
		t.Fatal(err)
	}
	parents := []any{nil, 1, 1, 3, 4, nil, 6, nil, nil, 9, 10, 10, 12, nil, 14, 15, 14, 14}
	for i, p := range parents {
		q := c.InsertQuery("menu_link_trees").Insert("id", "title", "parent_id").
			Values(map[string]any{"id": i + 1, "title": fmt.Sprintf("Link %d", i+1), "parent_id": p})
		if _, err := q.Execute(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// count runs q and returns the number of rows it finds.
func count(t *testing.T, q *database.SelectQuery) int {
	t.Helper()
	return len(dbtest.FetchAll(t, q))
}

// idList runs q and returns its id column.
func idList(t *testing.T, q *database.SelectQuery) []int64 {
	t.Helper()
	var out []int64
	for _, row := range dbtest.FetchAll(t, q) {
		out = append(out, asInt(t, row["id"]))
	}
	return out
}

func wantIDs(t *testing.T, what string, got []int64, want ...int64) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: ids %v, want %v", what, got, want)
	}
}

func wantSQL(t *testing.T, q *database.SelectQuery, want string) {
	t.Helper()
	if got := dbtest.UnquotedSQL(t, q); got != want {
		t.Errorf("SQL\n got %s\nwant %s", got, want)
	}
}

// when parses a fixture time.
func when(t *testing.T, s string) time.Time {
	t.Helper()
	layout := "2006-01-02 15:04:05"
	if len(s) == 16 {
		layout = "2006-01-02 15:04"
	}
	v, err := time.Parse(layout, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Ports: Database/Query/SelectQueryTest::testSelectWhereNull, Database/Query/SelectQueryTest::testSelectWhereNotNull
// WhereNull and WhereNotNull take names or an Expression (a correlated
// subquery here) and select the rows whose parent is or is not missing.
func TestSelectWhereNullHelpers(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		menuLinkTreesFixture(t, c)
		sub := func() *database.SelectQuery { return c.SelectQuery().Select("parent_id") }
		for _, q := range []*database.SelectQuery{
			c.SelectQuery().Select("id", "parent_id").From("menu_link_trees").WhereNull("parent_id"),
			c.SelectQuery().Select("id").From("menu_link_trees").WhereNull(sub()),
		} {
			if n := count(t, q); n != 5 {
				t.Errorf("WhereNull: %d rows, want 5", n)
			}
		}
		for _, q := range []*database.SelectQuery{
			c.SelectQuery().Select("id", "parent_id").From("menu_link_trees").WhereNotNull("parent_id"),
			c.SelectQuery().Select("id").From("menu_link_trees").WhereNotNull(sub()),
		} {
			if n := count(t, q); n != 13 {
				t.Errorf("WhereNotNull: %d rows, want 13", n)
			}
		}
		wantSQL(t, c.SelectQuery().Select("id").From("t").WhereNull("a", "b"),
			"SELECT id FROM t WHERE ((a) IS NULL AND (b) IS NULL)")
	})
}

// Ports: Database/Query/SelectQueryTest::testWhereInArrayEmpty, Database/Query/SelectQueryTest::testWhereNotInList, Database/Query/SelectQueryTest::testWhereNotInListEmpty, Database/Query/SelectQueryTest::testWhereNotInListOrNull, Database/Query/SelectQueryTest::testWhereNotInListOrNullEmpty
// The list helpers write IN / NOT IN with one placeholder per value; an
// empty list is allowed only on request, and then means "no row" for IN
// and "every non-NULL row" for NOT IN, never invalid SQL.
func TestSelectWhereInListHelpers(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		allowEmpty := database.InListOptions{AllowEmpty: true}

		q := c.SelectQuery().Select("id").From("articles").WhereInList("id", []int{2, 3}).OrderBy([]any{"id"})
		wantSQL(t, q, "SELECT id FROM articles WHERE id IN (:c0,:c1) ORDER BY id")
		wantIDs(t, "in list", idList(t, q), 2, 3)

		q = c.SelectQuery().Select("id").From("articles").WhereInList("id", []int{}, allowEmpty)
		wantSQL(t, q, "SELECT id FROM articles WHERE 1=0")
		if n := count(t, q); n != 0 {
			t.Errorf("empty in list: %d rows", n)
		}

		q = c.SelectQuery().Select("id").From("articles").WhereNotInList("id", []int{1, 3})
		wantSQL(t, q, "SELECT id FROM articles WHERE id NOT IN (:c0,:c1)")
		wantIDs(t, "not in list", idList(t, q), 2)

		q = c.SelectQuery().Select("id").From("articles").WhereNotInList("id", []any{}, allowEmpty).OrderBy([]any{"id"})
		wantSQL(t, q, "SELECT id FROM articles WHERE (id) IS NOT NULL ORDER BY id")
		wantIDs(t, "empty not in list", idList(t, q), 1, 2, 3)

		q = c.SelectQuery().Select("id").From("articles").WhereNotInListOrNull("id", []int{1, 3})
		wantSQL(t, q, "SELECT id FROM articles WHERE (id NOT IN (:c0,:c1) OR (id) IS NULL)")
		wantIDs(t, "not in list or null", idList(t, q), 2)

		q = c.SelectQuery().Select("id").From("articles").WhereNotInListOrNull("id", []string{}, allowEmpty).OrderBy([]any{"id"})
		wantSQL(t, q, "SELECT id FROM articles WHERE (id) IS NOT NULL ORDER BY id")
		wantIDs(t, "empty not in list or null", idList(t, q), 1, 2, 3)

		// Without AllowEmpty an empty list cannot be compiled, and a value
		// that is not a list is refused.
		if _, err := c.SelectQuery().Select("id").From("articles").WhereInList("id", []int{}).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("empty list without AllowEmpty: %v", err)
		}
		if _, err := c.SelectQuery().Select("id").From("articles").WhereInList("id", 3).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("not a list: %v", err)
		}
		// Types convert the values, as Where's types.
		q = c.SelectQuery().Select("id").From("articles").WhereInList("id", []string{"1", "3"}, database.InListOptions{Types: map[string]string{"id": "integer"}}).OrderBy([]any{"id"})
		wantIDs(t, "typed in list", idList(t, q), 1, 3)
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectAndWhere, Database/Query/SelectQueryTest::testSelectAndWhereNoPreviousCondition, Database/Query/SelectQueryTest::testSelectAndWhereUsingClosure
// CakePHP's andWhere is Where in gocake (Where never overwrites): each
// call adds to one AND list, with or without earlier conditions, and a
// ConditionsFunc adds its expression to the same list.
func TestSelectAndWhere(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		dt := map[string]string{"created": "datetime"}
		base := func() *database.SelectQuery { return c.SelectQuery().Select("id").From("comments") }

		wantIDs(t, "and", idList(t, base().Where(map[string]any{"created": when(t, "2007-03-18 10:45:23")}, dt).Where(map[string]any{"id": 1})), 1)
		wantIDs(t, "and, no match", idList(t, base().Where(map[string]any{"created": when(t, "2007-03-18 10:50:55")}, dt).Where(map[string]any{"id": 2})))
		wantIDs(t, "first call", idList(t, base().Where(map[string]any{"created": when(t, "2007-03-18 10:45:23")}, dt).Where(map[string]any{"id": 1})), 1)

		created := func(s string) database.ConditionsFunc {
			return func(e, _ *database.QueryExpression) any { return e.Eq("created", when(t, s), "datetime") }
		}
		wantIDs(t, "func", idList(t, base().Where(map[string]any{"id": "1"}).Where(created("2007-03-18 10:45:23"))), 1)
		wantIDs(t, "func, no match", idList(t, base().Where(map[string]any{"id": "1"}).Where(created("2022-12-21 12:00"))))
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectSimpleWhere, Database/Query/SelectQueryTest::testSelectWhereOperatorLessThan, Database/Query/SelectQueryTest::testSelectWhereOperatorMoreThanEqual, Database/Query/SelectQueryTest::testSelectWhereOperatorLikeExpansion, Database/Query/SelectQueryTest::testSelectWhereOperatorNotLike, Database/Query/SelectQueryTest::testSelectWhereUnary
// The operators of a condition key compare, match patterns and test for
// NULL; IS and IS NOT with nil write "(field) IS [NOT] NULL".
func TestSelectWhereKeyOperators(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		titlesWhere := func(cond map[string]any, types ...map[string]string) []string {
			return titles(t, c.SelectQuery().Select("title").From("articles").Where(cond, types...).OrderBy([]any{"id"}))
		}
		if got := titlesWhere(map[string]any{"id": 1, "title": "First Article"}); len(got) != 1 {
			t.Errorf("simple where: %v", got)
		}
		if got := titlesWhere(map[string]any{"id": 100}, map[string]string{"id": "integer"}); len(got) != 0 {
			t.Errorf("typed where: %v", got)
		}
		if got := titlesWhere(map[string]any{"id <": 2}); strings.Join(got, ",") != "First Article" {
			t.Errorf("<: %v", got)
		}
		if got := titlesWhere(map[string]any{"id >=": 1}); len(got) != 3 {
			t.Errorf(">=: %v", got)
		}
		if got := titlesWhere(map[string]any{"title like": "%Article%"}); len(got) != 3 {
			t.Errorf("like: %v", got)
		}
		if got := titlesWhere(map[string]any{"title not like": "%Article%"}); len(got) != 0 {
			t.Errorf("not like: %v", got)
		}
		wantSQL(t, c.SelectQuery().Select("id").From("articles").Where(map[string]any{"title is not": nil, "user_id is": nil}),
			"SELECT id FROM articles WHERE ((title) IS NOT NULL AND (user_id) IS NULL)")
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectWhereTypes, Database/Query/SelectQueryTest::testSelectWhereArrayType, Database/Query/SelectQueryTest::testBetweenExpressionAndTypeMap
// Types given with the conditions, or as the query's default types,
// convert time values for the database, and an "integer[]" type turns a
// list into IN; a condition func's BETWEEN takes the default types too.
func TestSelectWhereTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		dt := map[string]string{"created": "datetime"}
		both := map[string]string{"created": "datetime", "id": "integer"}
		base := func() *database.SelectQuery {
			return c.SelectQuery().Select("id").From("comments").OrderBy([]any{"id"})
		}

		wantIDs(t, "=", idList(t, base().Where(map[string]any{"created": when(t, "2007-03-18 10:45:23")}, dt)), 1)
		wantIDs(t, ">", idList(t, base().Where(map[string]any{"created >": when(t, "2007-03-18 10:46:00")}, dt)), 2, 3, 4, 5, 6)
		wantIDs(t, "range", idList(t, base().Where(map[string]any{
			"created >": when(t, "2007-03-18 10:40:00"), "created <": when(t, "2007-03-18 10:46:00"),
		}, dt)), 1)
		wantIDs(t, "id 3", idList(t, base().Where(map[string]any{"id": "3", "created <": when(t, "2013-01-01 12:00")}, both)), 3)
		wantIDs(t, "id 1", idList(t, base().Where(map[string]any{"id": "1", "created <": when(t, "2013-01-01 12:00")}, both)), 1)

		wantIDs(t, "array type", idList(t, base().Where(map[string]any{"id": []string{"1", "3"}}, map[string]string{"id": "integer[]"})), 1, 3)

		q := base().SetDefaultTypes(map[string]string{"created": "datetime"}).Where(func(e, _ *database.QueryExpression) any {
			return e.Between("created", when(t, "2007-03-18 10:45:00"), when(t, "2007-03-18 10:48:00"))
		})
		wantIDs(t, "between with default types", idList(t, q), 1, 2)
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectWhereUsingClosure, Database/Query/SelectQueryTest::testSelectWhereOperatorMethods, Database/Query/SelectQueryTest::testSelectWhereUsingExpressionInField, Database/Query/SelectQueryTest::testTupleWithClosureExpression
// A ConditionsFunc builds the conditions with the expression's methods,
// one per operator; a func inside a condition map adds its expression in
// place, and an expression can be the compared field.
func TestSelectWhereConditionsFunc(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		with := func(table string, fn func(e *database.QueryExpression) *database.QueryExpression) *database.SelectQuery {
			field := "title"
			if table == "comments" {
				field = "id"
			}
			return c.SelectQuery().Select(field).From(table).OrderBy([]any{"id"}).Where(func(e, _ *database.QueryExpression) any { return fn(e) })
		}
		comments := func(fn func(e *database.QueryExpression) *database.QueryExpression) []int64 {
			return idList(t, with("comments", fn))
		}
		articles := func(fn func(e *database.QueryExpression) *database.QueryExpression) string {
			return strings.Join(titles(t, with("articles", fn)), ",")
		}
		pair := []time.Time{when(t, "2007-03-18 10:45:23"), when(t, "2007-03-18 10:47:23")}

		wantIDs(t, "eq", comments(func(e *database.QueryExpression) *database.QueryExpression { return e.Eq("id", 1) }), 1)
		wantIDs(t, "eq created", comments(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Eq("id", 1).Eq("created", when(t, "2007-03-18 10:45:23"), "datetime")
		}), 1)
		wantIDs(t, "eq created, no match", comments(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Eq("id", 1).Eq("created", when(t, "2021-12-30 15:00"), "datetime")
		}))

		for _, tc := range []struct {
			fn   func(e *database.QueryExpression) *database.QueryExpression
			want string
		}{
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Gt("id", 1) }, "Second Article,Third Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Lt("id", 2) }, "First Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Lte("id", 2) }, "First Article,Second Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Gte("id", 1) }, "First Article,Second Article,Third Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Lte("id", 1) }, "First Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.NotEq("id", 2) }, "First Article,Third Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Like("title", "First Article") }, "First Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.Like("title", "%Article%") }, "First Article,Second Article,Third Article"},
			{func(e *database.QueryExpression) *database.QueryExpression { return e.NotLike("title", "%Article%") }, ""},
		} {
			if got := articles(tc.fn); got != tc.want {
				t.Errorf("operator method: %q, want %q", got, tc.want)
			}
		}
		wantIDs(t, "is null", comments(func(e *database.QueryExpression) *database.QueryExpression { return e.IsNull("published") }))
		wantIDs(t, "is not null", comments(func(e *database.QueryExpression) *database.QueryExpression { return e.IsNotNull("published") }), 1, 2, 3, 4, 5, 6)
		wantIDs(t, "in", comments(func(e *database.QueryExpression) *database.QueryExpression {
			return e.In("published", []string{"Y", "N"})
		}), 1, 2, 3, 4, 5, 6)
		wantIDs(t, "in times", comments(func(e *database.QueryExpression) *database.QueryExpression { return e.In("created", pair, "datetime") }), 1, 2)
		wantIDs(t, "not in times", comments(func(e *database.QueryExpression) *database.QueryExpression {
			return e.NotIn("created", pair, "datetime")
		}), 3, 4, 5, 6)

		// The compared field is an expression: (SELECT min(id) FROM comments) = 100.
		wantIDs(t, "expression field", comments(func(e *database.QueryExpression) *database.QueryExpression {
			field := e.Clone().(*database.QueryExpression)
			field.Add("SELECT min(id) FROM comments", nil)
			return e.Eq(field, 100, "integer")
		}))

		q := c.SelectQuery().Select("id").From("comments").Where(map[string]any{"OR": []any{
			map[string]any{"id": 1},
			func(e, _ *database.QueryExpression) any { return e.Eq("id", 2) },
		}})
		wantSQL(t, q, "SELECT id FROM comments WHERE (id = :c0 OR id = :c1)")
		wantIDs(t, "func in a group", idList(t, q.OrderBy([]any{"id"})), 1, 2)
	})
}

// Ports: Database/Query/SelectQueryTest::testInValueCast, Database/Query/SelectQueryTest::testInValueCast2, Database/Query/SelectQueryTest::testSelectWhereArrayTypeEmptyWithExpression
// IN and NOT IN take a single value as a list of one, or an expression as
// the whole list; an empty list is refused naming the field, even when the
// field is an expression.
func TestSelectInValueCast(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		base := func() *database.SelectQuery {
			return c.SelectQuery().Select("id").From("comments").OrderBy([]any{"id"})
		}
		fn := func(f func(e *database.QueryExpression) *database.QueryExpression) database.ConditionsFunc {
			return func(e, _ *database.QueryExpression) any { return f(e) }
		}
		created := "2007-03-18 10:45:23"
		literal := func() database.Expression { return database.NewQueryExpression("'"+created+"'", nil, "AND") }

		wantIDs(t, "in one", idList(t, base().Where(fn(func(e *database.QueryExpression) *database.QueryExpression {
			return e.In("created", created, "datetime")
		}))), 1)
		wantIDs(t, "not in one", idList(t, base().Where(fn(func(e *database.QueryExpression) *database.QueryExpression {
			return e.NotIn("created", created, "datetime")
		}))), 2, 3, 4, 5, 6)
		wantIDs(t, "in expression", idList(t, base().Where(fn(func(e *database.QueryExpression) *database.QueryExpression {
			return e.In("created", literal(), "datetime")
		}))), 1)
		wantIDs(t, "not in expression", idList(t, base().Where(fn(func(e *database.QueryExpression) *database.QueryExpression {
			return e.NotIn("created", literal(), "datetime")
		}))), 2, 3, 4, 5, 6)

		wantIDs(t, "IN key, one value", idList(t, base().Where(map[string]any{"created IN": created})), 1)
		wantIDs(t, "NOT IN key, one value", idList(t, base().Where(map[string]any{"created NOT IN": created})), 2, 3, 4, 5, 6)

		_, err := base().Where(fn(func(e *database.QueryExpression) *database.QueryExpression {
			return e.In(database.NewQueryExpression("SELECT 1", nil, "AND"), []any{})
		})).SQL(&database.ValueBinder{})
		if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "with empty list of values for field (SELECT 1)") {
			t.Errorf("empty list for an expression field: %v", err)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testWhereWithBetween, Database/Query/SelectQueryTest::testWhereWithBetweenComplex, Database/Query/SelectQueryTest::testWhereWithBetweenWithExpressionField, Database/Query/SelectQueryTest::testWhereWithBetweenWithExpressionParts
// BETWEEN binds both ends with the field's type, and takes expressions
// for the field and for either end.
func TestSelectWhereBetween(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		between := func(f func(e *database.QueryExpression, q *database.SelectQuery) *database.QueryExpression) []int64 {
			q := c.SelectQuery().Select("id").From("comments").OrderBy([]any{"id"})
			return idList(t, q.Where(func(e, _ *database.QueryExpression) any { return f(e, q) }))
		}
		wantIDs(t, "integers", between(func(e *database.QueryExpression, _ *database.SelectQuery) *database.QueryExpression {
			return e.Between("id", 5, 6, "integer")
		}), 5, 6)
		wantIDs(t, "times", between(func(e *database.QueryExpression, _ *database.SelectQuery) *database.QueryExpression {
			return e.Between("created", when(t, "2007-03-18 10:51:00"), when(t, "2007-03-18 10:54:00"), "datetime")
		}), 4, 5)
		wantIDs(t, "expression field", between(func(e *database.QueryExpression, q *database.SelectQuery) *database.QueryExpression {
			return e.Between(q.Func().Coalesce([]any{database.NewIdentifierExpression("id"), database.Literal("1")}), 5, 6, "integer")
		}), 5, 6)
		wantIDs(t, "expression ends", between(func(e *database.QueryExpression, _ *database.SelectQuery) *database.QueryExpression {
			from := database.NewQueryExpression("'2007-03-18 10:51:00'", nil, "AND")
			to := database.NewQueryExpression("'2007-03-18 10:54:00'", nil, "AND")
			return e.Between("created", from, to)
		}), 4, 5)
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectWhereNot, Database/Query/SelectQueryTest::testSelectExpressionComposition
// NOT, AND and OR groups built by the expression's methods nest as the
// code nests them, so a negated group excludes exactly its matches.
func TestSelectWhereComposition(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		where := func(f func(e *database.QueryExpression) *database.QueryExpression) []int64 {
			return idList(t, c.SelectQuery().Select("id").From("comments").OrderBy([]any{"id"}).
				Where(func(e, _ *database.QueryExpression) any { return f(e) }))
		}
		dt := map[string]string{"created": "datetime"}
		wantIDs(t, "not", where(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Not(e.And(map[string]any{"id": 2, "created": when(t, "2007-03-18 10:47:23")}, dt), nil)
		}), 1, 3, 4, 5, 6)
		wantIDs(t, "not, no match", where(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Not(e.And(map[string]any{"id": 2, "created": when(t, "2012-12-21 12:00")}, dt), nil)
		}), 1, 2, 3, 4, 5, 6)

		wantIDs(t, "and", where(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Add(e.And(map[string]any{"id": 2, "id >": 1}, nil), nil)
		}), 2)
		wantIDs(t, "and, no match", where(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Add(e.And(map[string]any{"id": 2, "id <": 2}, nil), nil)
		}))
		wantIDs(t, "and func", where(func(e *database.QueryExpression) *database.QueryExpression {
			and := e.And(func(a, _ *database.QueryExpression) any { return a.Eq("id", 1).Gt("id", 0) }, nil)
			return e.Add(and, nil)
		}), 1)
		wantIDs(t, "or of and", where(func(e *database.QueryExpression) *database.QueryExpression {
			or := e.Or(map[string]any{"id": 1}, nil)
			return or.Add(e.And(map[string]any{"id >": 2, "id <": 4}, nil), nil)
		}), 1, 3)
		wantIDs(t, "or func", where(func(e *database.QueryExpression) *database.QueryExpression {
			return e.Or(func(o, _ *database.QueryExpression) any { return o.Eq("id", 1).Eq("id", 2) }, nil)
		}), 1, 2)
	})
}

// Ports: Database/Query/SelectQueryTest::testDirectIsNull, Database/Query/SelectQueryTest::testDirectIsNotNull, Database/Query/SelectQueryTest::testIsNullInvalid, Database/Query/SelectQueryTest::testIsNotNullInvalid, Database/Query/SelectQueryTest::testIsNullWithExpressions
// IS and IS NOT become IS NULL with nil and a comparison otherwise, while
// "=" or "!=" with nil is refused (it would match nothing silently); a
// subquery can be tested for NULL.
func TestSelectWhereIsNull(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		names := func(cond any) []string {
			return titles(t, c.SelectQuery().Select("name").From("authors").Where(cond).OrderBy([]any{"id"}))
		}
		if sql := dbtest.UnquotedSQL(t, c.SelectQuery().Select("name").From("authors").Where(map[string]any{"name IS": nil})); !strings.HasSuffix(sql, "WHERE (name) IS NULL") {
			t.Errorf("IS nil: %s", sql)
		}
		if sql := dbtest.UnquotedSQL(t, c.SelectQuery().Select("name").From("authors").Where(map[string]any{"name IS NOT": nil})); !strings.HasSuffix(sql, "WHERE (name) IS NOT NULL") {
			t.Errorf("IS NOT nil: %s", sql)
		}
		if got := names(map[string]any{"name IS": "larry"}); strings.Join(got, ",") != "larry" {
			t.Errorf("IS value: %v", got)
		}
		if got := names(map[string]any{"name IS NOT": "larry"}); strings.Join(got, ",") != "mariano,nate,garrett" {
			t.Errorf("IS NOT value: %v", got)
		}

		_, err := c.SelectQuery().Select("name").From("authors").Where(map[string]any{"name": nil}).SQL(&database.ValueBinder{})
		if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "expression `name` has invalid `null` value; if `null` is a valid value, operator (IS, IS NOT, IS DISTINCT FROM, IS NOT DISTINCT FROM) is missing") {
			t.Errorf("= nil: %v", err)
		}
		if _, err := c.SelectQuery().Select("name").From("authors").Where(map[string]any{"name !=": nil}).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("!= nil: %v", err)
		}

		sub := func() *database.SelectQuery {
			return c.SelectQuery().Select("id").From("authors").Where(map[string]any{"id": 1})
		}
		if got := names(func(e, _ *database.QueryExpression) any { return e.IsNotNull(sub()) }); len(got) == 0 {
			t.Error("IS NOT NULL of a subquery found nothing")
		}
		if got := names(func(e, _ *database.QueryExpression) any { return e.IsNull(sub()) }); len(got) != 0 {
			t.Errorf("IS NULL of a subquery: %v", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testOperatorsInSimpleConditionsAreCaseInsensitive, Database/Query/SelectQueryTest::testOperatorsInComplexConditionsAreCaseInsensitive, Database/Query/SelectQueryTest::testInClausePlaceholderGeneration
// Operators are matched without regard to case and written in upper case,
// after a plain name or a function call; each IN value gets its own
// numbered placeholder. CakePHP's case has a quoted " " argument in the
// call, which gocake's condition key grammar refuses (no quotes in a key,
// specs/database-expressions.md), so the call here has three names.
func TestSelectWhereOperatorCase(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		for _, key := range []string{"id in", "id IN"} {
			wantSQL(t, c.SelectQuery().Select("id").From("articles").Where(map[string]any{key: []int{1, 2, 3}}),
				"SELECT id FROM articles WHERE id IN (:c0,:c1,:c2)")
		}
		for key, op := range map[string]string{
			"CONCAT(first_name, middle_name, last_name) in":     "IN",
			"CONCAT(first_name, middle_name, last_name) IN":     "IN",
			"CONCAT(first_name, middle_name, last_name) not in": "NOT IN",
			"CONCAT(first_name, middle_name, last_name) NOT IN": "NOT IN",
		} {
			q := c.SelectQuery().Select("id").From("profiles").Where(map[string]any{key: []string{"foo bar", "baz 42"}})
			wantSQL(t, q, "SELECT id FROM profiles WHERE CONCAT(first_name, middle_name, last_name) "+op+" (:c0,:c1)")
		}

		b := &database.ValueBinder{}
		if _, err := c.SelectQuery().Select("id").From("comments").Where(map[string]any{"id IN": []int{1, 2}}).SQL(b); err != nil {
			t.Fatal(err)
		}
		var params []string
		for _, binding := range b.Bindings() {
			params = append(params, binding.Param)
		}
		if strings.Join(params, ",") != ":c0,:c1" {
			t.Errorf("placeholders %v", params)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testTupleComparisonValuesAreBeingBoundCorrectly, Database/Query/SelectQueryTest::testTupleComparisonTypesCanBeOmitted
// A tuple IN binds each value once with its type (or none), also on
// SQLite, where the tuple is rewritten into conditions, and finds the row.
func TestSelectTupleComparisonBindings(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		for _, types := range [][]string{{"integer", "integer"}, nil} {
			tuple := dbtest.NewTuple(t, []any{"id", "user_id"}, []any{[]any{1, 1}}, types, "IN")
			q := c.SelectQuery().Select("id", "user_id").From("profiles").Where(tuple)
			b := &database.ValueBinder{}
			if _, err := q.SQL(b); err != nil {
				t.Fatal(err)
			}
			bindings := b.Bindings()
			if len(bindings) != 2 {
				t.Fatalf("types %v: %d bindings", types, len(bindings))
			}
			for i, binding := range bindings {
				want := ""
				if types != nil {
					want = types[i]
				}
				if binding.Value != 1 || binding.Type != want {
					t.Errorf("types %v: binding %d is %v %q", types, i, binding.Value, binding.Type)
				}
			}
			rows := dbtest.All(t, q)
			if len(rows) != 1 || asInt(t, rows[0]["id"]) != 1 || asInt(t, rows[0]["user_id"]) != 1 {
				t.Errorf("types %v: rows %v", types, rows)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testWhereCallables
// A value that names a function is bound as text, never called; a
// ConditionsFunc under a field key is called and its result compared. The
// PHP case's array value for "=" is refused in gocake (a slice compared
// without IN, specs/database-query.md), so it is checked as an error.
func TestSelectWhereCallables(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("id").From("articles").Where(map[string]any{
			"id":        `Cake\Error\Debugger::dump`,
			"title":     "fmt.Println",
			"author_id": func(_, _ *database.QueryExpression) any { return 1 },
		})
		wantSQL(t, q, "SELECT id FROM articles WHERE (author_id = :c0 AND id = :c1 AND title = :c2)")
		b := &database.ValueBinder{}
		if _, err := q.SQL(b); err != nil {
			t.Fatal(err)
		}
		if got := b.Bindings(); len(got) != 3 || got[0].Value != 1 || got[1].Value != `Cake\Error\Debugger::dump` {
			t.Errorf("bindings %+v", got)
		}
		_, err := c.SelectQuery().Select("id").From("articles").Where(map[string]any{"title": []string{`Cake\Error\Debugger`, "dump"}}).SQL(&database.ValueBinder{})
		if !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("slice compared with =: %v", err)
		}
	})
}
