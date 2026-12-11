package migrations

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Ports: Migrations/Db/LiteralTest::testToString, Migrations/Db/LiteralTest::testFrom
//
// A Literal is SQL written into a statement unquoted, so its string form must
// be exactly the text it was made from.
func TestLiteralString(t *testing.T) {
	l := Literal("test1")
	if l.String() != "test1" {
		t.Fatalf("String() = %q, want test1", l.String())
	}
	var from = Literal("CURRENT_TIMESTAMP")
	if string(from) != "CURRENT_TIMESTAMP" {
		t.Fatalf("Literal conversion = %q", from)
	}
}

// Ports: Migrations/Db/Table/ColumnTest::testSetOptionThrowsExceptionIfOptionIsNotString
//
// A misspelt option in a migration must fail loudly instead of being ignored,
// or the column would silently be created without it.
func TestColumnSetOptionsRejectsUnknownOption(t *testing.T) {
	_, err := NewColumn().SetOptions(Options{"0": "identity"})
	if !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("err = %v, want ErrInvalidOption", err)
	}
	if want := `"0" is not a valid column option`; !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %q, want it to contain %q", err, want)
	}
}

// Ports: Migrations/Db/Table/ColumnTest::testSetOptionsIdentity
//
// An identity column is a primary key candidate, so it becomes NOT NULL unless
// the migration says otherwise.
func TestColumnSetOptionsIdentity(t *testing.T) {
	c := NewColumn()
	if !c.IsNull() || c.IsIdentity() {
		t.Fatalf("new column: null=%v identity=%v, want true false", c.IsNull(), c.IsIdentity())
	}
	if _, err := c.SetOptions(Options{"identity": true}); err != nil {
		t.Fatal(err)
	}
	if c.IsNull() || !c.IsIdentity() {
		t.Fatalf("after identity: null=%v identity=%v, want false true", c.IsNull(), c.IsIdentity())
	}

	c = NewColumn()
	if _, err := c.SetOptions(Options{"autoIncrement": true, "null": true}); err != nil {
		t.Fatal(err)
	}
	if !c.IsNull() || !c.IsIdentity() {
		t.Fatalf("explicit null: null=%v identity=%v, want true true", c.IsNull(), c.IsIdentity())
	}
}

// The option array is the whole configuration surface of a column in a
// migration; each option must reach its setter, aliases included.
func TestColumnSetOptionsAppliesEveryOption(t *testing.T) {
	c := NewColumn().SetName("price").SetType(TypeDecimal)
	_, err := c.SetOptions(Options{
		"precision": 10, "scale": 2, "default": Literal("0"), "null": false,
		"signed": false, "comment": "in cents", "after": "name", "update": "CURRENT_TIMESTAMP",
		"timezone": true, "collation": "utf8mb4_bin", "encoding": "utf8mb4",
		"values": "a, b,c", "srid": 4326, "seed": 1, "increment": int64(2),
		"generated": nil, "properties": []string{"x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := c.Precision(); !ok || p != 10 {
		t.Errorf("precision = %d %v", p, ok)
	}
	if s, ok := c.Scale(); !ok || s != 2 {
		t.Errorf("scale = %d %v", s, ok)
	}
	if c.Default() != Literal("0") || c.IsNull() || c.IsSigned() || !c.IsTimezone() {
		t.Errorf("default=%v null=%v signed=%v tz=%v", c.Default(), c.IsNull(), c.IsSigned(), c.IsTimezone())
	}
	if c.Comment() != "in cents" || c.After() != "name" || c.Update() != "CURRENT_TIMESTAMP" {
		t.Errorf("comment=%q after=%q update=%q", c.Comment(), c.After(), c.Update())
	}
	if c.Collation() != "utf8mb4_bin" || c.Encoding() != "utf8mb4" || c.Generated() != "" {
		t.Errorf("collation=%q encoding=%q generated=%q", c.Collation(), c.Encoding(), c.Generated())
	}
	if !slices.Equal(c.Values(), []string{"a", "b", "c"}) || !slices.Equal(c.Properties(), []string{"x"}) {
		t.Errorf("values=%q properties=%q", c.Values(), c.Properties())
	}
	if n, _ := c.Srid(); n != 4326 {
		t.Errorf("srid = %d", n)
	}
	if n, _ := c.Increment(); n != 2 {
		t.Errorf("increment = %d", n)
	}

	if _, err := NewColumn().SetOptions(Options{"limit": "255"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("string limit: err = %v, want ErrInvalidOption", err)
	}
	if _, err := NewColumn().SetOptions(Options{"null": 1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("int null: err = %v, want ErrInvalidOption", err)
	}
	c = NewColumn()
	if _, err := c.SetOptions(Options{"length": 20, "limit": nil}); err != nil {
		t.Fatal(err)
	}
	// Options apply in byte order, so "limit" (nil) comes after "length".
	if n, ok := c.Limit(); ok {
		t.Errorf("limit = %d, want unset: options apply in byte order", n)
	}
}

// Ports: Migrations/Db/Table/IndexTest::testSetOptionThrowsExceptionIfOptionIsNotString
//
// An unknown index option must be reported rather than dropped.
func TestIndexSetOptionsRejectsUnknownOption(t *testing.T) {
	_, err := NewIndex().SetOptions(Options{"0": "type"})
	if !errors.Is(err, ErrInvalidOption) || !strings.Contains(err.Error(), `"0" is not a valid index option`) {
		t.Fatalf("err = %v", err)
	}
}

// `unique => true` is how migrations ask for a unique index; `unique =>
// false` must leave the type alone.
func TestIndexSetOptions(t *testing.T) {
	i, err := NewIndex().SetColumns("email").SetOptions(Options{
		"unique": true, "name": "uq_email", "limit": map[string]any{"email": 10},
		"order": map[string]string{"email": "DESC"}, "include": []string{"id"},
		"where": "deleted IS NULL", "concurrently": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if i.Type() != IndexUnique || i.Name() != "uq_email" || i.ColumnLimits()["email"] != 10 {
		t.Errorf("type=%q name=%q limits=%v", i.Type(), i.Name(), i.ColumnLimits())
	}
	if i.Order()["email"] != "DESC" || !slices.Equal(i.Include(), []string{"id"}) || i.Where() != "deleted IS NULL" || !i.Concurrently() {
		t.Errorf("order=%v include=%v where=%q concurrently=%v", i.Order(), i.Include(), i.Where(), i.Concurrently())
	}

	i, err = NewIndex().SetOptions(Options{"type": IndexFulltext, "unique": false, "limit": 5})
	if err != nil {
		t.Fatal(err)
	}
	if i.Type() != IndexFulltext || i.Limit() != 5 || i.ColumnLimits() != nil {
		t.Errorf("type=%q limit=%d limits=%v", i.Type(), i.Limit(), i.ColumnLimits())
	}
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testName, Migrations/Db/Table/ForeignKeyTest::testReferencedColumns, Migrations/Db/Table/ForeignKeyTest::testInitiallyActionsEmpty
//
// A foreign key starts empty so the adapter can tell a named constraint and
// explicit actions from the database defaults.
func TestForeignKeyAccessors(t *testing.T) {
	fk := NewForeignKey()
	if fk.Name() != "" || fk.OnDelete() != "" || fk.OnUpdate() != "" || len(fk.ReferencedColumns()) != 0 {
		t.Fatalf("new key not empty: %+v", fk)
	}
	if fk.SetName("fk_name") != fk || fk.Name() != "fk_name" {
		t.Fatalf("name = %q", fk.Name())
	}
	if fk.SetReferencedColumns("user_id") != fk || !slices.Equal(fk.ReferencedColumns(), []string{"user_id"}) {
		t.Fatalf("referenced = %q", fk.ReferencedColumns())
	}
	fk.SetReferencedColumns("user_id", "tenant_id")
	if !slices.Equal(fk.ReferencedColumns(), []string{"user_id", "tenant_id"}) {
		t.Fatalf("referenced = %q", fk.ReferencedColumns())
	}
}

var foreignKeyActions = []struct{ dirty, want string }{
	{Cascade, Cascade}, {Restrict, Restrict}, {NoAction, NoAction}, {SetNull, SetNull},
	{"no Action ", NoAction}, {"Set nuLL", SetNull}, {"no_Action", NoAction}, {"Set_nuLL", SetNull},
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testBothActionsCanBeSetThroughSetters, Migrations/Db/Table/ForeignKeyTest::testBothActionsCanBeSetThroughOptions, Migrations/Db/Table/ForeignKeyTest::testOnDeleteSetNullCanBeSetThroughOptions
//
// Migrations spell actions loosely ("set_null", "no action"); the SQL needs
// the canonical keyword.
func TestForeignKeyActions(t *testing.T) {
	for _, tc := range foreignKeyActions {
		fk := NewForeignKey()
		if err := fk.SetOnDelete(tc.dirty); err != nil {
			t.Fatal(err)
		}
		if err := fk.SetOnUpdate(tc.dirty); err != nil {
			t.Fatal(err)
		}
		if fk.OnDelete() != tc.want || fk.OnUpdate() != tc.want {
			t.Errorf("setters %q: delete=%q update=%q, want %q", tc.dirty, fk.OnDelete(), fk.OnUpdate(), tc.want)
		}
		fk = NewForeignKey()
		if _, err := fk.SetOptions(Options{"delete": tc.dirty, "update": tc.dirty}); err != nil {
			t.Fatal(err)
		}
		if fk.OnDelete() != tc.want || fk.OnUpdate() != tc.want {
			t.Errorf("options %q: delete=%q update=%q, want %q", tc.dirty, fk.OnDelete(), fk.OnUpdate(), tc.want)
		}
	}
	fk, err := NewForeignKey().SetOptions(Options{"delete": SetNull})
	if err != nil || fk.OnDelete() != SetNull {
		t.Fatalf("delete option: %q %v", fk.OnDelete(), err)
	}
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testUnknownActionsNotAllowedThroughSetter, Migrations/Db/Table/ForeignKeyTest::testUnknownActionsNotAllowedThroughOptions
//
// An unknown action would otherwise be written into DDL as it is.
func TestForeignKeyUnknownAction(t *testing.T) {
	if err := NewForeignKey().SetOnDelete("i m dump"); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("setter: err = %v", err)
	}
	if _, err := NewForeignKey().SetOptions(Options{"update": "no yu a dumb"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("options: err = %v", err)
	}
	// PHP resolves the action as a constant name, so it would accept
	// "deferred"; gocake accepts only referential actions.
	if err := NewForeignKey().SetOnDelete("deferred"); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("deferred as action: err = %v", err)
	}
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testSetOptionThrowsExceptionIfOptionIsNotString
//
// An unknown foreign key option must be reported rather than dropped.
func TestForeignKeySetOptionsRejectsUnknownOption(t *testing.T) {
	_, err := NewForeignKey().SetOptions(Options{"0": "update"})
	if !errors.Is(err, ErrInvalidOption) || !strings.Contains(err.Error(), `"0" is not a valid foreign key option`) {
		t.Fatalf("err = %v", err)
	}
	fk, err := NewForeignKey().SetOptions(Options{"constraint": "fk_a"})
	if err != nil || fk.Name() != "fk_a" {
		t.Fatalf("constraint alias: name=%q err=%v", fk.Name(), err)
	}
}

var deferrableModes = []struct{ dirty, want string }{
	{"DEFERRED", Deferred}, {"IMMEDIATE", Immediate}, {"NOT_DEFERRED", NotDeferred},
	{"Deferred", Deferred}, {"Immediate", Immediate}, {"Not_deferred", NotDeferred},
	{Deferred, Deferred}, {Immediate, Immediate}, {NotDeferred, NotDeferred},
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testDeferrableCanBeSetThroughSetters, Migrations/Db/Table/ForeignKeyTest::testDeferrableCanBeSetThroughOptions
//
// PostgreSQL needs the full DEFERRABLE clause however the migration spells it.
func TestForeignKeyDeferrable(t *testing.T) {
	for _, tc := range deferrableModes {
		fk := NewForeignKey()
		if err := fk.SetDeferrableMode(tc.dirty); err != nil || fk.DeferrableMode() != tc.want {
			t.Errorf("setter %q = %q %v, want %q", tc.dirty, fk.DeferrableMode(), err, tc.want)
		}
		fk, err := NewForeignKey().SetOptions(Options{"deferrable": tc.dirty})
		if err != nil || fk.DeferrableMode() != tc.want {
			t.Errorf("option %q = %q %v, want %q", tc.dirty, fk.DeferrableMode(), err, tc.want)
		}
	}
}

// Ports: Migrations/Db/Table/ForeignKeyTest::testThrowsErrorForInvalidDeferrableValue
//
// An unknown mode would otherwise reach the DDL.
func TestForeignKeyInvalidDeferrable(t *testing.T) {
	if err := NewForeignKey().SetDeferrableMode("invalid_value"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("err = %v", err)
	}
}

// A table definition without a name cannot be turned into SQL.
func TestTableDef(t *testing.T) {
	if _, err := NewTableDef("", nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("empty name: err = %v", err)
	}
	td, err := NewTableDef("users", Options{"id": false})
	if err != nil {
		t.Fatal(err)
	}
	fk := NewForeignKey().SetReferencedTable(td)
	if fk.ReferencedTable().Name() != "users" || fk.ReferencedTable().Options()["id"] != false {
		t.Fatalf("referenced table = %+v", fk.ReferencedTable())
	}
	if td.SetName("people").Name() != "people" || td.SetOptions(nil).Options() == nil {
		t.Fatal("setters")
	}
}
