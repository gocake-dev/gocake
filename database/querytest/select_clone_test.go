package querytest

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// expr is CakePHP's $query->expr($sql): SQL text in a QueryExpression.
func expr(sql string) *database.QueryExpression {
	return database.NewQueryExpression(sql, nil, "AND")
}

// sameButCopied fails unless a and b write the same SQL and are distinct
// values (assertEquals plus assertNotSame), so that changing the copy
// cannot change the original.
func sameButCopied(t *testing.T, what string, a, b any) {
	t.Helper()
	ea, ok1 := a.(database.Expression)
	eb, ok2 := b.(database.Expression)
	if !ok1 || !ok2 {
		t.Fatalf("%s: %T and %T are not both Expressions", what, a, b)
	}
	if reflect.ValueOf(ea).Pointer() == reflect.ValueOf(eb).Pointer() {
		t.Errorf("%s: the clone shares the original's %T", what, a)
	}
	sa, _ := dbtest.SQLOf(t, ea)
	sb, _ := dbtest.SQLOf(t, eb)
	if sa != sb {
		t.Errorf("%s: original writes %q, clone %q", what, sa, sb)
	}
}

// Ports: Database/Query/SelectQueryTest::testCloneSelectExpression, Database/Query/SelectQueryTest::testCloneFromExpression, Database/QueryTest::testCloneFromExpression, Database/Query/SelectQueryTest::testCloneWithExpression, Database/QueryTest::testCloneWithExpression, Database/QueryTest::testCloneModifierExpression
// A cloned query is the starting point of another (the ORM clones to
// count, paginate and eager load), so every Expression in its lists must
// be its own copy: changing a field, table, CTE or modifier of the copy
// must not change the query it came from.
func TestCloneListExpressions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select(expr("select")).SelectAs("alias", expr("select")).
			FromAs("alias", c.SelectQuery().Select("id").From("articles")).
			With(database.NewCommonTableExpression("cte", c.SelectQuery().Select("id").From("articles"))).
			With(func(cte *database.CommonTableExpression, q *database.SelectQuery) *database.CommonTableExpression {
				return cte.Name("cte2").Query(q.Select("id").From("articles"))
			}).
			Modifier(expr("modifier"))
		dupe := q.Clone().(*database.SelectQuery)

		fields, dupeFields := clause(t, q, database.ClauseSelect).([]database.QueryPart), clause(t, dupe, database.ClauseSelect).([]database.QueryPart)
		from, dupeFrom := clause(t, q, database.ClauseFrom).([]database.QueryPart), clause(t, dupe, database.ClauseFrom).([]database.QueryPart)
		if len(fields) != 2 || len(dupeFields) != 2 || len(from) != 1 || len(dupeFrom) != 1 {
			t.Fatalf("select %v / %v, from %v / %v", fields, dupeFields, from, dupeFrom)
		}
		for i := range fields {
			if fields[i].Alias != dupeFields[i].Alias {
				t.Errorf("select %d: alias %q, clone %q", i, fields[i].Alias, dupeFields[i].Alias)
			}
			sameButCopied(t, "select", fields[i].Value, dupeFields[i].Value)
		}
		sameButCopied(t, "from", from[0].Value, dupeFrom[0].Value)

		with, dupeWith := clause(t, q, database.ClauseWith).([]*database.CommonTableExpression), clause(t, dupe, database.ClauseWith).([]*database.CommonTableExpression)
		if len(with) != 2 || len(dupeWith) != 2 {
			t.Fatalf("with %v / %v", with, dupeWith)
		}
		for i := range with {
			sameButCopied(t, "with", with[i], dupeWith[i])
		}

		mods, dupeMods := clause(t, q, database.ClauseModifier).([]any), clause(t, dupe, database.ClauseModifier).([]any)
		if len(mods) != 1 || len(dupeMods) != 1 {
			t.Fatalf("modifier %v / %v", mods, dupeMods)
		}
		sameButCopied(t, "modifier", mods[0], dupeMods[0])
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneJoinExpression, Database/QueryTest::testCloneJoinExpression
// A join's table and its ON conditions are copied with the query, so an
// association that adds a condition to the join of a copied query leaves
// the original's join as it was.
func TestCloneJoinExpression(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("*").From("parent").
			Join(database.JoinInner, c.SelectQuery().Select("*").From("a"), "alias_inner", []any{"alias_inner.fk = parent.pk"}).
			Join(database.JoinLeft, c.SelectQuery().Select("*").From("b"), "alias_left", []any{"alias_left.fk = parent.pk"}).
			Join(database.JoinRight, c.SelectQuery().Select("*").From("c"), "alias_right", []any{"alias_right.fk = parent.pk"})
		dupe := q.Clone().(*database.SelectQuery)
		joins, dupeJoins := clause(t, q, database.ClauseJoin).([]database.JoinClause), clause(t, dupe, database.ClauseJoin).([]database.JoinClause)
		if len(joins) != 3 || len(dupeJoins) != 3 {
			t.Fatalf("joins %v / %v", joins, dupeJoins)
		}
		for i := range joins {
			if joins[i].Type != dupeJoins[i].Type || joins[i].Table.Alias != dupeJoins[i].Table.Alias {
				t.Errorf("join %d: %v, clone %v", i, joins[i], dupeJoins[i])
			}
			sameButCopied(t, "join table", joins[i].Table.Value, dupeJoins[i].Table.Value)
			sameButCopied(t, "join conditions", joins[i].Conditions, dupeJoins[i].Conditions)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneWhereExpression, Database/QueryTest::testCloneWhereExpression, Database/Query/SelectQueryTest::testCloneOrderExpression, Database/QueryTest::testCloneOrderExpression, Database/QueryTest::testCloneEpilogExpression
// WHERE, ORDER BY and the epilog are single Expressions; the copy holds
// its own, so narrowing or reordering a copy (as pagination does) cannot
// reach back into the query it was cloned from.
func TestCloneClauseExpressions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("*").From("articles").
			Where(expr("where")).Where(map[string]any{"field": expr("where")}).
			OrderBy(expr("order")).OrderByAsc(expr("order_asc")).OrderByDesc(expr("order_desc")).
			Epilog(expr("epilog"))
		dupe := q.Clone().(*database.SelectQuery)
		for _, name := range []database.Clause{database.ClauseWhere, database.ClauseOrder, database.ClauseEpilog} {
			sameButCopied(t, string(name), clause(t, q, name), clause(t, dupe, name))
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneLimitExpression, Database/QueryTest::testCloneLimitExpression, Database/Query/SelectQueryTest::testCloneOffsetExpression, Database/QueryTest::testCloneOffsetExpression
// LIMIT and OFFSET take an Expression as well as a number (a bound value,
// a computed bound); a clone holds its own copy of it.
func TestCloneLimitOffsetExpression(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("*").From("articles").Limit(expr("1")).Offset(expr("1"))
		dupe := q.Clone().(*database.SelectQuery)
		for _, name := range []database.Clause{database.ClauseLimit, database.ClauseOffset} {
			sameButCopied(t, string(name), clause(t, q, name), clause(t, dupe, name))
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testDeepClone
// A clone goes all the way down: a condition or an order added to one
// query does not show in the other, a function field is its own copy, and
// each has its own select type map.
func TestDeepClone(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery()
		q.Select("id").SelectAs("title", q.Func().Concat([]any{map[string]any{"title": "literal"}, "test"})).
			From("articles").Where(map[string]any{"Articles.id": 1}).
			Offset(10).Limit(1).OrderBy(map[string]any{"Articles.id": "DESC"})
		dupe := q.Clone().(*database.SelectQuery)

		sameButCopied(t, "where", clause(t, q, database.ClauseWhere), clause(t, dupe, database.ClauseWhere))
		dupe.Where(map[string]any{"Articles.title": "thinger"})
		if a, b := whereSQL(t, q), whereSQL(t, dupe); a == b {
			t.Errorf("a condition added to the clone shows in the original: %q", a)
		}

		fields, dupeFields := clause(t, q, database.ClauseSelect).([]database.QueryPart), clause(t, dupe, database.ClauseSelect).([]database.QueryPart)
		sameButCopied(t, "select title", fields[1].Value, dupeFields[1].Value)

		sameButCopied(t, "order", clause(t, q, database.ClauseOrder), clause(t, dupe, database.ClauseOrder))
		q.OrderBy(map[string]any{"Articles.title": "ASC"})
		a, _ := dbtest.SQLOf(t, clause(t, q, database.ClauseOrder).(database.Expression))
		b, _ := dbtest.SQLOf(t, clause(t, dupe, database.ClauseOrder).(database.Expression))
		if a == b {
			t.Errorf("an order added to the original shows in the clone: %q", b)
		}
		if clause(t, dupe, database.ClauseLimit) != 1 || clause(t, dupe, database.ClauseOffset) != 10 {
			t.Error("the clone lost its limit or offset")
		}
		if q.SelectTypeMap() == dupe.SelectTypeMap() {
			t.Error("the clone shares the select type map")
		}
	})
}

func whereSQL(t *testing.T, q *database.SelectQuery) string {
	t.Helper()
	s, _ := dbtest.SQLOf(t, clause(t, q, database.ClauseWhere).(database.Expression))
	return s
}

// LIMIT and OFFSET given as Expressions run on every database, a bound
// value among them, so a page size can be a placeholder rather than
// text; nil clears either clause, and a value that is neither an int nor
// an Expression, a Page over an Expression limit, or an Expression offset
// without a limit are refused before reaching the database.
func TestLimitOffsetExpressions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.SelectQuery().Select("title").From("articles").OrderByAsc("id").
			Limit(expr(":lim")).Offset(expr(":off")).Bind(":lim", 1, "integer").Bind(":off", 1, "integer")
		if got := titles(t, q); !slices.Equal(got, []string{"Second Article"}) {
			t.Errorf("bound limit and offset found %v", got)
		}
		q = c.SelectQuery().Select("title").From("articles").OrderByAsc("id").Limit(expr("2"))
		if got := titles(t, q); !slices.Equal(got, []string{"First Article", "Second Article"}) {
			t.Errorf("LIMIT 2 found %v", got)
		}
		if got := titles(t, q.Limit(nil)); len(got) != 3 {
			t.Errorf("Limit(nil) found %v", got)
		}
		if got := titles(t, q.Limit(5).Offset(2).Offset(nil)); len(got) != 3 {
			t.Errorf("Offset(nil) found %v", got)
		}
		if got := clause(t, q, database.ClauseOffset); got != 0 {
			t.Errorf("offset clause after Offset(nil) = %v", got)
		}

		for name, bad := range map[string]*database.SelectQuery{
			"string limit":         c.SelectQuery().Select("id").From("articles").Limit("10"),
			"int64 offset":         c.SelectQuery().Select("id").From("articles").Limit(1).Offset(int64(2)),
			"page over expression": c.SelectQuery().Select("id").From("articles").Limit(expr("2")).Page(2),
			"offset without limit": c.SelectQuery().Select("id").From("articles").Offset(expr("1")),
		} {
			if _, _, err := bad.Statement(); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("%s: err %v, want ErrInvalidQuery", name, err)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testRemoveJoin
// RemoveJoin takes a join back out by its alias (the ORM drops an
// association's join when it switches to a separate query), leaving the
// other joins in their order.
func TestRemoveJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("id", "title").From("articles").
			Join(database.JoinInner, "authors", "authors", []any{"articles.author_id = authors.id"}).
			Join(database.JoinLeft, "comments", "comments", []any{"comments.article_id = articles.id"})
		if got := q.RemoveJoin("authors"); got != q {
			t.Error("RemoveJoin does not return the query")
		}
		joins := clause(t, q, database.ClauseJoin).([]database.JoinClause)
		if len(joins) != 1 || joins[0].Table.Alias != "comments" {
			t.Errorf("joins after RemoveJoin %v", joins)
		}
		q.RemoveJoin("nothing")
		if joins := clause(t, q, database.ClauseJoin).([]database.JoinClause); len(joins) != 1 {
			t.Errorf("removing an unknown alias changed the joins: %v", joins)
		}
	})
}
