package typetest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// uuidValue is CakePHP's TestApp UuidValue: a value object holding a UUID.
type uuidValue struct{ value any }

// orderedUUIDType is CakePHP's TestApp OrderedUuidType: a UUID is stored
// with its groups reordered (time-high first) so that the stored keys sort
// by creation time; the database does the reordering, because the value is
// written as CONCAT of SUBSTRs of the bound text. Like the PHP class it
// is a plain type (not a StringType), so result rows are converted by it.
type orderedUUIDType struct{ database.NamedType }

func (orderedUUIDType) ToGo(value any, _ database.Driver) (any, error) {
	return uuidValue{value}, nil
}

func (orderedUUIDType) ToDatabase(value any, _ database.Driver) (any, error) {
	return value, nil
}

func (orderedUUIDType) Marshal(value any) any { return value }

func (orderedUUIDType) ToExpression(value any) (database.Expression, error) {
	if v, ok := value.(uuidValue); ok {
		value = v.value
	}
	substr := func(start int, length ...int) database.Expression {
		params := []any{value, start}
		if len(length) > 0 {
			params = append(params, length[0])
		}
		return database.NewFunctionExpression("SUBSTR", params, []string{"string", "integer", "integer"}, "")
	}
	return database.NewFunctionExpression("CONCAT",
		[]any{substr(15, 4), substr(10, 4), substr(1, 8), substr(20, 4), substr(25)}, nil, ""), nil
}

// orderedUUIDItems creates CakePHP's OrderedUuidItems fixture (empty) and
// inserts its three items as the reference test's _insert does: through the
// ordered_uuid type, so the database stores each id reordered.
func orderedUUIDItems(t *testing.T, c *database.Connection) {
	t.Helper()
	dbtest.KeepTypeMap(t)
	database.SetType("ordered_uuid", orderedUUIDType{database.NewNamedType("ordered_uuid")})
	if _, err := c.Execute(context.Background(),
		"CREATE TABLE ordered_uuid_items (id VARCHAR(32) PRIMARY KEY, published BOOLEAN NOT NULL, name VARCHAR(255) NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	q := c.InsertQuery("ordered_uuid_items").Insert("id", "published", "name").
		Types(map[string]string{"id": "ordered_uuid", "published": "boolean"})
	for i, id := range []string{
		"481fc6d0-b920-43e0-a40d-6d1740cf8569",
		"48298a29-81c0-4c26-a7fb-413140cf8569",
		"482b7756-8da0-419a-b21f-27da40cf8569",
	} {
		q.Values(map[string]any{"id": id, "published": false, "name": []string{"Item 1", "Item 2", "Item 3"}[i]})
	}
	if _, err := q.Execute(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func assertIDs(t *testing.T, rows []map[string]any, want ...string) {
	t.Helper()
	got := make([]any, len(rows))
	for i, row := range rows {
		got[i] = row["id"]
	}
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ids = %v, want %v", got, want)
			return
		}
	}
}

// Ports: Database/ExpressionTypeCastingIntegrationTest::testSelectWithConditions, Database/ExpressionTypeCastingIntegrationTest::testSelectWithConditionsValueObject
// A condition on a column of an expression type compares the column with
// the type's expression, so a UUID given as text or as a value object finds
// the row stored in the reordered form.
func TestExpressionTypeCastingSelectWithConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		orderedUUIDItems(t, c)
		for _, id := range []any{"48298a29-81c0-4c26-a7fb-413140cf8569", uuidValue{"48298a29-81c0-4c26-a7fb-413140cf8569"}} {
			rows := dbtest.FetchAll(t, c.SelectQuery().Select("id").From("ordered_uuid_items").
				Where(map[string]any{"id": id}, map[string]string{"id": "ordered_uuid"}))
			assertIDs(t, rows, "4c2681c048298a29a7fb413140cf8569")
		}
	})
}

// Ports: Database/ExpressionTypeCastingIntegrationTest::testSelectWithInCondition
// An IN list of a list type ("ordered_uuid[]") casts every item to the
// type's expression.
func TestExpressionTypeCastingSelectWithIn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		orderedUUIDItems(t, c)
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("id").From("ordered_uuid_items").
			Where(map[string]any{"id": []string{"48298a29-81c0-4c26-a7fb-413140cf8569", "482b7756-8da0-419a-b21f-27da40cf8569"}},
				map[string]string{"id": "ordered_uuid[]"}).
			OrderBy("id"))
		assertIDs(t, rows, "419a8da0482b7756b21f27da40cf8569", "4c2681c048298a29a7fb413140cf8569")
	})
}

// Ports: Database/ExpressionTypeCastingIntegrationTest::testSelectWithBetween
// Both ends of a BETWEEN of an expression type are cast, so the range is
// over the stored (reordered) form and takes in all three items.
func TestExpressionTypeCastingSelectWithBetween(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		orderedUUIDItems(t, c)
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("id").From("ordered_uuid_items").
			Where(func(exp, _ *database.QueryExpression) any {
				return exp.Between("id", "482b7756-8da0-419a-b21f-27da40cf8569", "48298a29-81c0-4c26-a7fb-413140cf8569", "ordered_uuid")
			}))
		if len(rows) != 3 {
			t.Errorf("rows = %v, want all 3 items", rows)
		}
	})
}

// Ports: Database/ExpressionTypeCastingIntegrationTest::testSelectWithFunction
// A value that is itself an expression (a function the database computes)
// is wrapped in the type's expression too, so the database builds the UUID
// text and then reorders it.
func TestExpressionTypeCastingSelectWithFunction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		orderedUUIDItems(t, c)
		q := c.SelectQuery().Select("id").From("ordered_uuid_items")
		q.Where(func(exp, _ *database.QueryExpression) any {
			return exp.Eq("id", q.Func().Concat([]any{"48298a29-81c0-4c26-a7fb", "-413140cf8569"}), "ordered_uuid")
		})
		assertIDs(t, dbtest.FetchAll(t, q), "4c2681c048298a29a7fb413140cf8569")
	})
}

// Ports: Database/ExpressionTypeCastingIntegrationTest::testInsert
// Inserted values of an expression type are written as the type's
// expression, so the database stores the reordered form; reading the
// column through the same type gives its value objects, which sort by the
// stored form.
func TestExpressionTypeCastingInsert(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		orderedUUIDItems(t, c)
		q := c.SelectQuery().Select("id").From("ordered_uuid_items").OrderBy("id").
			SetDefaultTypes(map[string]string{"id": "ordered_uuid"})
		q.SetSelectTypeMap(q.TypeMap())
		rows, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"id": uuidValue{"419a8da0482b7756b21f27da40cf8569"}},
			{"id": uuidValue{"43e0b920481fc6d0a40d6d1740cf8569"}},
			{"id": uuidValue{"4c2681c048298a29a7fb413140cf8569"}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v, want %#v", rows, want)
		}
	})
}
