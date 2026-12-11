package querytest

import (
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

func TestReviewQueryNilAndCycles(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	for _, q := range []*database.SelectQuery{
		c.SelectQuery().Select("*").Where((*database.SelectQuery)(nil)),
		c.SelectQuery().Select((*database.FunctionExpression)(nil)),
	} {
		if _, _, err := q.Statement(); !errors.Is(err, database.ErrInvalidQuery) {
			t.Fatalf("typed nil: %v", err)
		}
	}
	for _, cte := range []bool{false, true} {
		q := c.SelectQuery().Select("*")
		if cte {
			q.With(database.NewCommonTableExpression("x", q))
		} else {
			q.Where(map[string]any{"id IN": q})
		}
		for _, query := range []*database.SelectQuery{q, q.Clone().(*database.SelectQuery)} {
			query.Traverse(func(database.Expression) {})
			if _, _, err := query.Statement(); !errors.Is(err, database.ErrInvalidQuery) {
				t.Fatalf("cycle: %v", err)
			}
		}
	}
	for _, text := range []string{"/*", "*/"} {
		for _, q := range []*database.SelectQuery{c.SelectQuery().Select("*").Comment(text), c.SelectQuery().Select("*").OptimizerHint(text)} {
			if _, _, err := q.Statement(); !errors.Is(err, database.ErrInvalidQuery) {
				t.Fatalf("comment: %v", err)
			}
		}
	}
	q := c.SelectQuery().Select("1").Where(map[string]any{"id": 2}).Where("other = :c0").Bind(":c0", 3)
	_, args, err := q.Statement()
	if err != nil || len(args) != 2 || args[0] != 2 || args[1] != 3 {
		t.Fatalf("placeholder collision: %#v %v", args, err)
	}
}

func TestReviewPostgresHavingAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		if kind != "postgres" {
			return
		}
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().SelectAs("c0", database.FunctionsBuilder{}.Count("*")).
			GroupBy(database.NewIdentifierExpression("n")).FromAs("source", c.SelectQuery().SelectAs("n", 1)).
			Having(map[string]any{"c0 >": 0}).Having("'c0 :c0' = 'c0 :c0'")
		sql, _, err := q.Statement()
		if err != nil || !strings.Contains(sql, "'c0 :c0' = 'c0 :c0'") {
			t.Fatalf("HAVING: %s %v", sql, err)
		}
		rows, err := q.All(t.Context())
		if err != nil || len(rows) != 1 {
			t.Fatalf("HAVING execution: %v %v", rows, err)
		}
		insert := c.InsertQuery("things").Insert("n").Values(map[string]any{"n": 1}).Epilog("")
		sql, _, err = insert.Statement()
		if err != nil || !strings.HasSuffix(sql, "RETURNING *") {
			t.Fatalf("empty epilog: %s %v", sql, err)
		}
	})
}
