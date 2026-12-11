package querytest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// productsFixture creates CakePHP's ProductsFixture table.
func productsFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	for _, stmt := range []string{
		"CREATE TABLE products (id INTEGER PRIMARY KEY, category INTEGER NOT NULL, name VARCHAR(255), price INTEGER)",
		"INSERT INTO products (id, category, name, price) VALUES (1, 1, 'First product', 10), (2, 2, 'Second product', 20), (3, 3, 'Third product', 30)",
	} {
		if _, err := c.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testSimpleCase
// A simple CASE on a column turns stored codes into labels in the select
// list, with ELSE for every code not listed; checked on every database.
func TestSimpleCaseQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		productsFixture(t, c)
		q := c.SelectQuery()
		label := database.NewQueryExpression(nil, q.TypeMap(), "AND").SimpleCase(database.NewIdentifierExpression("products.category"), "").
			When(1).Then("Touring").
			When(2).Then("Urban").
			Else("Other")
		q.Select("name").SelectAs("category_name", label).From("products").
			OrderByAsc("category").OrderByAsc("name")
		want := []map[string]any{
			{"name": "First product", "category_name": "Touring"},
			{"name": "Second product", "category_name": "Urban"},
			{"name": "Third product", "category_name": "Other"},
		}
		if got := dbtest.FetchAll(t, q); !reflect.DeepEqual(got, want) {
			t.Errorf("rows %v, want %v", got, want)
		}
	})
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testSearchedCase
// A searched CASE takes Where-style conditions in each WHEN, several of
// them joined by AND, so ranges can be labelled in SQL.
func TestSearchedCaseQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		productsFixture(t, c)
		q := c.SelectQuery()
		rng := database.NewQueryExpression(nil, q.TypeMap(), "AND").Case().
			When(map[string]any{"price <": 20}).Then("Under $20").
			When(map[string]any{"price >=": 20, "price <": 30}).Then("Under $30").
			Else("$30 and above")
		q.Select("name", "price").SelectAs("price_range", rng).From("products").
			OrderByAsc("price").OrderByAsc("name").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"price": "integer"}))
		want := []map[string]any{
			{"name": "First product", "price": int64(10), "price_range": "Under $20"},
			{"name": "Second product", "price": int64(20), "price_range": "Under $30"},
			{"name": "Third product", "price": int64(30), "price_range": "$30 and above"},
		}
		if got := dbtest.FetchAll(t, q); !reflect.DeepEqual(got, want) {
			t.Errorf("rows %v, want %v", got, want)
		}
	})
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testOrderByCase
// A CASE in ORDER BY sorts each group of rows its own way: comments of
// article 1 by user descending, those of article 2 ascending (a CASE
// without ELSE is NULL for the other rows, which then tie).
func TestOrderByCaseQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		byArticle := func(article int) database.SelectQueryFunc {
			return func(_ *database.QueryExpression, q *database.SelectQuery) any {
				return database.NewQueryExpression(nil, q.TypeMap(), "AND").SimpleCase(database.NewIdentifierExpression("comments.article_id"), "").
					When(article).Then(database.NewIdentifierExpression("comments.user_id"))
			}
		}
		q := c.SelectQuery().Select("article_id", "user_id").From("comments").
			OrderByAsc("comments.article_id").
			OrderByDesc(byArticle(1)).
			OrderByAsc(byArticle(2)).
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"article_id": "integer", "user_id": "integer"}))
		want := []map[string]any{
			{"article_id": int64(1), "user_id": int64(4)},
			{"article_id": int64(1), "user_id": int64(2)},
			{"article_id": int64(1), "user_id": int64(1)},
			{"article_id": int64(1), "user_id": int64(1)},
			{"article_id": int64(2), "user_id": int64(1)},
			{"article_id": int64(2), "user_id": int64(2)},
		}
		if got := dbtest.FetchAll(t, q); !reflect.DeepEqual(got, want) {
			t.Errorf("rows %v, want %v", got, want)
		}
	})
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testHavingByCase
// An aggregate over a CASE counts only the rows matching a condition, so
// HAVING can keep the articles with more than two published comments.
// PostgreSQL types the CASE of THEN 1 as text, so it is cast, as in PHP.
func TestHavingByCaseQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery()
		q.Select("articles.title").From("articles").
			Join(database.JoinLeft, "comments", "", []any{"comments.article_id = articles.id"}).
			GroupBy("articles.id", "articles.title").
			Having(func(exp, _ *database.QueryExpression) any {
				var published any = database.NewQueryExpression(nil, q.TypeMap(), "AND").Case().
					When(map[string]any{"comments.published": "Y"}).Then(1)
				if kind == "postgres" {
					published = q.Func().Cast(published, "integer")
				}
				return exp.Gt(q.Func().Sum(published), 2, "integer")
			})
		want := []map[string]any{{"title": "First Article"}}
		if got := dbtest.FetchAll(t, q); !reflect.DeepEqual(got, want) {
			t.Errorf("rows %v, want %v", got, want)
		}
	})
}
