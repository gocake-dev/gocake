package querytest

import (
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/Query/SelectQueryTest::testSelectWhereNot2
// A NOT group negates its whole AND, with its own parentheses, so a nested
// OR inside it cannot bind to the conditions around it.
func TestSelectWhereNotGroup(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.SelectQuery().Select("title").From("articles").OrderByAsc("id").
			Where(map[string]any{"not": map[string]any{"or": map[string]any{"id": 1, "id >": 2}, "id": 3}})
		got := titles(t, q)
		if want := []string{"First Article", "Second Article"}; !slices.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
	})
}

// NOT with one condition is written NOT (...) as CakePHP's UnaryExpression
// writes it, and XOR is a conjunction like AND and OR, so the SQL of a
// condition array is CakePHP's.
func TestConditionNotAndXorSQL(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	for _, tc := range []struct {
		cond map[string]any
		want string
	}{
		{map[string]any{"NOT": map[string]any{"id": 1}}, `NOT ("id" = ?)`},
		{map[string]any{"NOT": map[string]any{"id": 1, "title": "a"}}, `NOT (("id" = ? AND "title" = ?))`},
		{map[string]any{"xor": map[string]any{"id": 1, "title": "a"}}, `("id" = ? XOR "title" = ?)`},
		{map[string]any{"XOR": map[string]any{"id": 1}}, `"id" = ?`},
		{map[string]any{"NOT": map[string]any{}}, ``},
	} {
		q := c.SelectQuery().Select("id").From("articles").Where(tc.cond)
		got, _, err := q.Statement()
		want := `SELECT "id" FROM "articles"`
		if tc.want != "" {
			want += " WHERE " + tc.want
		}
		if err != nil || got != want {
			t.Errorf("%v: SQL = %s (%v), want %s", tc.cond, got, err, want)
		}
	}
}

// XOR is MySQL's operator; the rows it selects there are those matching
// exactly one side.
func TestConditionXorOnMysql(t *testing.T) {
	c := dbtest.Open(t, testdb.New(t, "mysql"))
	dbtest.ArticlesFixture(t, c)
	q := c.SelectQuery().Select("title").From("articles").OrderByAsc("id").
		Where(map[string]any{"XOR": map[string]any{"id >": 1, "id <": 3}})
	got := titles(t, q)
	if want := []string{"First Article", "Third Article"}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}
