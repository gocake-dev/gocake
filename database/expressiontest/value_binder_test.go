package expressiontest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Every expression binds its values through one ValueBinder while the tree
// compiles; Bindings is what reaches the statement, so each value must keep
// its type and placeholder, in the order it was bound.
//
// Ports: Database/ValueBinderTest::testBind
func TestValueBinderBind(t *testing.T) {
	var b database.ValueBinder
	b.Bind(":c0", "value0", "")
	b.Bind(":c1", 1, "integer")
	b.Bind(":c2", "value2", "")
	want := []database.Binding{
		{Param: ":c0", Value: "value0", Placeholder: "c0"},
		{Param: ":c1", Value: 1, Type: "integer", Placeholder: "c1"},
		{Param: ":c2", Value: "value2", Placeholder: "c2"},
	}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Bindings() = %#v, want %#v", got, want)
	}

	// Binding a param again replaces it in place, as PHP's array key does.
	b.Bind(":c1", 2, "")
	want[1] = database.Binding{Param: ":c1", Value: 2, Placeholder: "c1"}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after rebinding, Bindings() = %#v, want %#v", got, want)
	}
}

// Placeholders must be unique within one statement, or two values would
// share a name; a token that already is a placeholder is kept, so a caller
// can choose its own.
//
// Ports: Database/ValueBinderTest::testPlaceholder, Database/ValueBinderTest::testGenerateManyNamed
func TestValueBinderPlaceholder(t *testing.T) {
	var b database.ValueBinder
	if got := b.Placeholder("?"); got != "?" {
		t.Errorf(`Placeholder("?") = %q`, got)
	}
	b = database.ValueBinder{}
	if got := b.Placeholder(":param"); got != ":param" {
		t.Errorf(`Placeholder(":param") = %q`, got)
	}
	b = database.ValueBinder{}
	for _, c := range [][2]string{{"p", ":p0"}, {"p", ":p1"}, {"c", ":c2"}} {
		if got := b.Placeholder(c[0]); got != c[1] {
			t.Errorf("Placeholder(%q) = %q, want %q", c[0], got, c[1])
		}
	}

	b = database.ValueBinder{}
	got := b.GenerateManyNamed([]any{"value0", "value1"}, "string")
	if !reflect.DeepEqual(got, []string{":c0", ":c1"}) {
		t.Fatalf("GenerateManyNamed = %v", got)
	}
	bound := b.Bindings()
	if len(bound) != 2 || bound[1] != (database.Binding{Param: ":c1", Value: "value1", Type: "string", Placeholder: "c1"}) {
		t.Fatalf("GenerateManyNamed bound %#v", bound)
	}
}

// A query compiles again after it changes; Reset starts its bindings and
// numbering afresh, while ResetCount only renumbers (CakePHP compiles a
// query once to read its SQL and again to run it).
//
// Ports: Database/ValueBinderTest::testReset, Database/ValueBinderTest::testResetCount
func TestValueBinderReset(t *testing.T) {
	var b database.ValueBinder
	b.Bind(":c0", "value0", "")
	b.Bind(":c1", "value1", "")
	if n := len(b.Bindings()); n != 2 {
		t.Fatalf("%d bindings, want 2", n)
	}
	b.Reset()
	if n := len(b.Bindings()); n != 0 {
		t.Fatalf("%d bindings after Reset, want 0", n)
	}
	if got := b.Placeholder("c"); got != ":c0" {
		t.Fatalf("Placeholder after Reset = %q, want :c0", got)
	}

	b = database.ValueBinder{}
	b.Bind(":c0", "value0", "")
	b.Bind(":c1", "value1", "")
	b.Placeholder("param")
	b.Placeholder("param")
	if got := b.Placeholder("param"); got != ":param2" {
		t.Fatalf("third Placeholder = %q, want :param2", got)
	}
	b.ResetCount()
	if got := b.Placeholder("param"); got != ":param0" {
		t.Fatalf("Placeholder after ResetCount = %q, want :param0", got)
	}
	if n := len(b.Bindings()); n != 2 {
		t.Fatalf("%d bindings after ResetCount, want 2", n)
	}
}

// Go's drivers bind by position, so the named placeholders of compiled SQL
// become "?" with the values in the order they appear, and nothing inside a
// literal, a quoted name, a comment or a PostgreSQL cast is taken for one.
// Run on every database, the values must arrive where they were bound.
//
// Ports: Database/ValueBinderTest::testAttachTo
func TestValueBinderPositional(t *testing.T) {
	var empty database.ValueBinder
	sql, args, err := empty.Positional("SELECT 1", nil)
	if err != nil || sql != "SELECT 1" || args != nil {
		t.Fatalf("empty binder: %q %v %v", sql, args, err)
	}

	var b database.ValueBinder
	b.Bind(":c0", "value0", "string")
	b.Bind(":c1", "value1", "string")
	query := "SELECT ':c0' AS \"a:c1\", `:c0`, :c1, x::text, :c0 /* :c1 */ -- :c0\n, :c1"
	sql, args, err = b.Positional(query, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantSQL := "SELECT ':c0' AS \"a:c1\", `:c0`, ?, x::text, ? /* :c1 */ -- :c0\n, ?"
	if sql != wantSQL || !reflect.DeepEqual(args, []any{"value1", "value0", "value1"}) {
		t.Fatalf("Positional = %q %v, want %q", sql, args, wantSQL)
	}

	if _, _, err := b.Positional("SELECT :c9", nil); !errors.Is(err, database.ErrUnboundPlaceholder) {
		t.Fatalf("unbound placeholder: err = %v", err)
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		var b database.ValueBinder
		ps := b.GenerateManyNamed([]any{"it's", "b"}, "string")
		sql, args, err := b.Positional("SELECT "+ps[1]+" AS x, ':c0' AS y, "+ps[0]+" AS z", c.Driver())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Query(ctx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			t.Fatalf("no row: %v", rows.Err())
		}
		var x, y, z string
		if err := rows.Scan(&x, &y, &z); err != nil {
			t.Fatal(err)
		}
		if x != "b" || y != ":c0" || z != "it's" {
			t.Fatalf("%s: got %q %q %q", kind, x, y, z)
		}
	})
}
