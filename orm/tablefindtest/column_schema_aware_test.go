package tablefindtest

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type customSchemaAwareType struct {
	database.NamedType
	onConvert func(def schema.Column, driver database.Driver) (schema.Column, bool)
}

func (customSchemaAwareType) ToDatabase(v any, _ database.Driver) (any, error) { return v, nil }
func (customSchemaAwareType) ToGo(v any, _ database.Driver) (any, error)       { return v, nil }
func (customSchemaAwareType) Marshal(v any) any                                { return v }

func (customSchemaAwareType) ToExpression(v any) (database.Expression, error) {
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("expected string, got %T", v)
	}
	return database.NewFunctionExpression("REPLACE", []any{
		database.NewFunctionExpression("LOWER", []any{s}, nil, ""),
		"should be",
		"has been",
	}, nil, ""), nil
}

func (customSchemaAwareType) ColumnSQL(t *schema.TableSchema, column string, driver database.Driver) (string, bool, error) {
	c, err := t.Column(column)
	if err != nil {
		return "", false, err
	}
	sql := driver.QuoteIdentifier(column) + " TEXT"
	if c.Null != nil && !*c.Null {
		sql += " NOT NULL"
	}
	return sql, true, nil
}

func (t customSchemaAwareType) ConvertColumnDefinition(def schema.Column, driver database.Driver) (schema.Column, bool) {
	if t.onConvert != nil {
		return t.onConvert(def, driver)
	}
	return schema.Column{
		Type:    schema.TypeText,
		Length:  new(255),
		Comment: "Custom schema aware type comment",
	}, true
}

type schemaAwareRow struct {
	orm.Entity
	ID  int
	Val string
}

func mapTextSchemaAware(t *testing.T, onConvert func(schema.Column, database.Driver) (schema.Column, bool)) {
	t.Helper()
	saved := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(saved) })
	database.MapType("text", func(name string) database.Type {
		return customSchemaAwareType{NamedType: database.NewNamedType(name), onConvert: onConvert}
	})
}

// Ports: ORM/ColumnSchemaAwareTypeIntegrationTest::testCustomTypesCanBeUsedInFixtures
// Mapping a column type to a ColumnSchemaAware + ExpressionType applies its
// ToExpression when writing through Table.Save / Table.InsertQuery, so reading
// back through the ORM returns the database-processed text.
func TestColumnSchemaAwareCustomTypesCanBeUsedInFixtures(t *testing.T) {
	mapTextSchemaAware(t, nil)
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := ormtest.OpenDB(t, kind, dsn, `CREATE TABLE column_schema_aware_type_values (id INTEGER PRIMARY KEY, val TEXT)`)

		table := orm.NewTable[schemaAwareRow](orm.TableConfig{
			Alias:      "ColumnSchemaAwareTypeValues",
			Table:      "column_schema_aware_type_values",
			Connection: name,
		})
		for i, txt := range []string{
			"THIS TEXT SHOULD BE PROCESSED VIA A CUSTOM TYPE",
			"THIS TEXT ALSO SHOULD BE PROCESSED VIA A CUSTOM TYPE",
		} {
			e := &schemaAwareRow{ID: i + 1, Val: txt}
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save(%d) = (%v, %v)", i+1, ok, err)
			}
		}

		rows, err := table.Find().OrderByAsc("id").All(ctx)
		if err != nil {
			t.Fatalf("All: %v", err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.Val)
		}
		want := []string{
			"this text has been processed via a custom type",
			"this text also has been processed via a custom type",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %#v, want %#v", got, want)
		}
	})
}

// Ports: ORM/ColumnSchemaAwareTypeIntegrationTest::testCustomTypeCanProcessColumnInfo
// Table.Schema describes columns through any mapped ColumnSchemaAware type,
// preserving its custom type, length, and comment.
func TestColumnSchemaAwareTypeCanProcessColumnInfo(t *testing.T) {
	mapTextSchemaAware(t, nil)
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := ormtest.OpenDB(t, kind, dsn, `CREATE TABLE column_schema_aware_type_values (id INTEGER PRIMARY KEY, val TEXT)`)

		table := orm.NewTable[schemaAwareRow](orm.TableConfig{
			Alias:      "ColumnSchemaAwareTypeValues",
			Table:      "column_schema_aware_type_values",
			Connection: name,
		})
		ts, err := table.Schema(ctx)
		if err != nil {
			t.Fatalf("Schema: %v", err)
		}
		col, err := ts.Column("val")
		if err != nil {
			t.Fatalf("Column(val): %v", err)
		}
		if col.Type != schema.TypeText {
			t.Errorf("Type = %q, want %q", col.Type, schema.TypeText)
		}
		if col.Length == nil || *col.Length != 255 {
			t.Errorf("Length = %v, want 255", col.Length)
		}
		if col.Comment != "Custom schema aware type comment" {
			t.Errorf("Comment = %q, want %q", col.Comment, "Custom schema aware type comment")
		}
	})
}

// Ports: ORM/ColumnSchemaAwareTypeIntegrationTest::testCustomTypeReceivesAllColumnDefinitionKeys
// ConvertColumnDefinition is invoked during Table.Schema description with the
// described column's type and metadata struct (Type, Length, Precision).
func TestColumnSchemaAwareTypeReceivesColumnDefinition(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		var called int
		var seenDef schema.Column
		mapTextSchemaAware(t, func(def schema.Column, _ database.Driver) (schema.Column, bool) {
			called++
			seenDef = def
			return schema.Column{}, false
		})
		ctx := context.Background()
		_, name := ormtest.OpenDB(t, kind, dsn, `CREATE TABLE column_schema_aware_type_values (id INTEGER PRIMARY KEY, val TEXT)`)

		table := orm.NewTable[schemaAwareRow](orm.TableConfig{
			Alias:      "ColumnSchemaAwareTypeValues",
			Table:      "column_schema_aware_type_values",
			Connection: name,
		})
		ts, err := table.Schema(ctx)
		if err != nil {
			t.Fatalf("Schema: %v", err)
		}
		if _, err := ts.Column("val"); err != nil {
			t.Fatalf("Column(val): %v", err)
		}
		if called != 1 {
			t.Fatalf("ConvertColumnDefinition called %d times, want 1", called)
		}
		if seenDef.Type != "text" {
			t.Errorf("def.Type = %q, want %q", seenDef.Type, "text")
		}
	})
}
