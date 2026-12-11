package querytest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/TableTest::testAliasField
// Conditions name fields through the alias, so a field is qualified once
// and never twice.
func TestAliasField(t *testing.T) {
	users := orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users"})
	if got := users.AliasField("id"); got != "Users.id" {
		t.Errorf("AliasField(id) = %q", got)
	}
	if got := users.AliasField("Users.id"); got != "Users.id" {
		t.Errorf("AliasField(Users.id) = %q", got)
	}
}

// First returns one entity (limited to one row) or nil, and leaves the
// query it was called on usable for All, on every database.
func TestQueryWhereFirst(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		q := articles.Find().Where(map[string]any{articles.AliasField("title"): "Second"})
		first, err := q.First(ctx)
		if err != nil || first == nil || first.ID != 2 {
			t.Fatalf("First = %+v, %v", first, err)
		}
		all, err := q.All(ctx)
		if err != nil || len(all) != 1 {
			t.Errorf("All after First = %+v, %v", all, err)
		}
		none, err := articles.Find().Where(map[string]any{"title": "Missing"}).First(ctx)
		if err != nil || none != nil {
			t.Errorf("First without a row = %+v, %v", none, err)
		}
		both, err := articles.Find().Where(map[string]any{"OR": map[string]any{"Articles.id": 1, "Articles.title": "Second"}}).All(ctx)
		if err != nil || len(both) != 2 {
			t.Errorf("OR = %+v, %v", both, err)
		}
		limited, err := articles.Find().Limit(1).All(ctx)
		if err != nil || len(limited) != 1 {
			t.Errorf("Limit(1) = %+v, %v", limited, err)
		}
		if _, err := articles.Find().Where(map[string]any{"title": nil}).All(ctx); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("null without IS: %v", err)
		}
	})
}

// A query without Limit finds every row and Limit(0) finds none, so a
// computed limit of 0 never turns into "no limit"; a negative limit is an
// error, not a dialect-dependent result.
func TestQueryLimitZero(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		all, err := articles.Find().All(ctx)
		if err != nil || len(all) < 2 {
			t.Fatalf("no Limit = %+v, %v", all, err)
		}
		none, err := articles.Find().Limit(0).All(ctx)
		if err != nil || len(none) != 0 {
			t.Errorf("Limit(0) = %+v, %v", none, err)
		}
		if _, err := articles.Find().Limit(-1).All(ctx); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("Limit(-1): %v", err)
		}
	})
}
