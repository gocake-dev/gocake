package querytest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// product is a row of CakePHP's Products fixture.
type product struct {
	orm.Entity
	ID       int
	Category int
	Name     string
	Price    int
}

// seedProducts creates CakePHP's Products fixture and returns its table.
func seedProducts(t *testing.T, kind, dsn string) (*orm.Table[product], *database.Connection) {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE products (id " + pk + ", category INTEGER NOT NULL, name VARCHAR(255), price INTEGER)",
		"INSERT INTO products (category, name, price) VALUES (1, 'First product', 10), (2, 'Second product', 20), (3, 'Third product', 30)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return orm.NewTable[product](orm.TableConfig{Alias: "Products", Connection: name}), conn
}

// cheapRows is what both case tests expect: each product with whether it
// costs less than 20, as a bool.
var cheapRows = []map[string]any{
	{"name": "First product", "price": int64(10), "is_cheap": true},
	{"name": "Second product", "price": int64(20), "is_cheap": false},
	{"name": "Third product", "price": int64(30), "is_cheap": false},
}

// Ports: ORM/Query/CaseExpressionQueryTest::testOverwrittenReturnType
// A CASE whose results are the integers 1 and 0 but whose return type is
// set to boolean is read as a bool: a report gets the flag it asked for,
// not whatever the driver hands back for the integers.
func TestCaseOverwrittenReturnType(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		products, _ := seedProducts(t, kind, dsn)
		q := products.Find()
		q.Select("name", "price").
			SelectAs("is_cheap", database.NewQueryExpression(nil, nil, "AND").Case().
				When(map[string]any{"price <": 20}).Then(1).Else(0).SetReturnType("boolean")).
			OrderByAsc("price").OrderByAsc("name")
		rows, err := q.AllRows(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rows, cheapRows) {
			t.Errorf("rows %#v, want %#v", rows, cheapRows)
		}
	})
}

// Ports: ORM/Query/CaseExpressionQueryTest::testInferredReturnType
// A CASE whose results are Go bools has the boolean return type without
// being told, so its value is read as a bool (on PostgreSQL the CASE is
// cast to boolean, as the bound values are untyped there).
func TestCaseInferredReturnType(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		products, _ := seedProducts(t, kind, dsn)
		q := products.Find()
		var expr database.Expression = database.NewQueryExpression(nil, nil, "AND").Case().
			When(map[string]any{"Products.price <": 20}).Then(true).Else(false)
		if kind == "postgres" {
			expr = q.Func().Cast(expr, "boolean")
		}
		q.Select("Products.name", "Products.price").SelectAs("is_cheap", expr).OrderByAsc("Products.price")
		rows, err := q.AllRows(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rows, cheapRows) {
			t.Errorf("rows %#v, want %#v", rows, cheapRows)
		}
	})
}
