package typetest

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// fooType and barType are types an application maps a name to.
type fooType struct{ *database.StringType }

type barType struct{ *database.StringType }

func newFooType(name string) database.Type { return fooType{database.NewStringType(name)} }

func newBarType(name string) database.Type { return barType{database.NewStringType(name)} }

func sameConstructor(a, b database.TypeConstructor) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// A name nobody mapped still gets a type: text, under that name, so a
// column of an unknown type reads and writes as a string.
//
// Ports: Database/TypeFactoryTest::testBuildUnknownType
func TestBuildUnknownType(t *testing.T) {
	dbtest.KeepTypeMap(t)
	typ := database.BuildType("foo")
	if typ.Name() != "foo" || typ.BaseType() != "foo" {
		t.Errorf("name %q base %q, want foo", typ.Name(), typ.BaseType())
	}
	if _, ok := typ.(*database.StringType); !ok {
		t.Errorf("type %T, want *StringType", typ)
	}
}

// A type is built once per name and shared, so building it on every
// value costs nothing.
//
// Ports: Database/TypeFactoryTest::testInstanceRecycling
func TestTypeInstanceRecycling(t *testing.T) {
	if database.BuildType("integer") != database.BuildType("integer") {
		t.Error("BuildType built integer twice")
	}
}

// An application maps its own names to its own types.
//
// Ports: Database/TypeFactoryTest::testMapAndBuild
func TestMapTypeAndBuild(t *testing.T) {
	dbtest.KeepTypeMap(t)
	m := database.TypeConstructors()
	if len(m) == 0 {
		t.Fatal("empty default map")
	}
	if _, ok := m["foo"]; ok {
		t.Fatal("foo mapped by default")
	}
	database.MapType("foo", newFooType)
	if !sameConstructor(database.TypeConstructors()["foo"], newFooType) {
		t.Error("map has no foo")
	}
	if c, ok := database.MappedType("foo"); !ok || !sameConstructor(c, newFooType) {
		t.Error("MappedType(foo) is not newFooType")
	}
	database.MapType("foo2", newFooType)
	if c, ok := database.MappedType("foo2"); !ok || !sameConstructor(c, newFooType) {
		t.Error("MappedType(foo2) is not newFooType")
	}
	if _, ok := database.BuildType("foo2").(fooType); !ok {
		t.Errorf("BuildType(foo2) is %T", database.BuildType("foo2"))
	}
}

// A type set as an instance is built for its name without a constructor
// being mapped.
//
// Ports: Database/TypeFactoryTest::testSetAndGetMap, Database/TypeFactoryTest::testSet
func TestSetTypeAndGetMap(t *testing.T) {
	dbtest.KeepTypeMap(t)
	if _, ok := database.BuildAllTypes()["foo"]; ok {
		t.Fatal("foo built by default")
	}
	foo := newFooType("foo")
	database.SetType("foo", foo)
	if _, ok := database.MappedType("foo"); ok {
		t.Error("SetType mapped a constructor")
	}
	if got := database.BuildType("foo"); got != foo {
		t.Errorf("BuildType(foo) = %v, want the instance set", got)
	}
}

// BuildAllTypes includes the types set as instances.
//
// Ports: Database/TypeFactoryTest::testSetAndBuild
func TestSetTypeAndBuildAll(t *testing.T) {
	dbtest.KeepTypeMap(t)
	if _, ok := database.BuildAllTypes()["foo"]; ok {
		t.Fatal("foo built by default")
	}
	database.SetType("foo", newFooType("foo"))
	if _, ok := database.BuildAllTypes()["foo"]; !ok {
		t.Error("BuildAllTypes lacks foo")
	}
}

// Mapping a name again replaces the type built for it.
//
// Ports: Database/TypeFactoryTest::testReMapAndBuild
func TestReMapTypeAndBuild(t *testing.T) {
	dbtest.KeepTypeMap(t)
	database.MapType("foo", newFooType)
	if _, ok := database.BuildType("foo").(fooType); !ok {
		t.Fatal("foo is not fooType")
	}
	database.MapType("foo", newBarType)
	if _, ok := database.BuildType("foo").(barType); !ok {
		t.Errorf("remapped foo is %T", database.BuildType("foo"))
	}
}

// Clearing empties the map; setting it back restores the same
// constructors, and a type built again is equal to the one before.
//
// Ports: Database/TypeFactoryTest::testClear
func TestClearTypes(t *testing.T) {
	orig := dbtest.KeepTypeMap(t)
	before := database.BuildType("float")
	database.ClearTypes()
	if len(database.TypeConstructors()) != 0 {
		t.Fatal("map not empty after ClearTypes")
	}
	database.SetTypeConstructors(orig)
	now := database.TypeConstructors()
	if len(now) != len(orig) || !sameConstructor(now["integer"], orig["integer"]) {
		t.Error("map not restored")
	}
	after := database.BuildType("float")
	if after == before || !reflect.DeepEqual(after, before) {
		t.Errorf("rebuilt float %#v, want a new equal type to %#v", after, before)
	}
}

// A big integer column reads as an int64 from a number or its text, and
// a float is truncated.
//
// Ports: Database/TypeFactoryTest::testBigintegerToPHP
func TestBigintegerToGo(t *testing.T) {
	typ := database.BuildType("biginteger")
	now := time.Now().Unix()
	n := now * now
	d := sqliteDriver(t)
	for _, in := range []any{n, strconv.FormatInt(n, 10)} {
		if got, err := typ.ToGo(in, d); err != nil || got != n {
			t.Errorf("ToGo(%#v) = %#v, %v; want %d", in, got, err, n)
		}
	}
	if got, err := typ.ToGo(3.57, d); err != nil || got != int64(3) {
		t.Errorf("ToGo(3.57) = %#v, %v; want 3", got, err)
	}
}

func sqliteDriver(t *testing.T) database.Driver {
	t.Helper()
	d, err := database.NewDriver("Sqlite", nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// checkConversionError fails unless err is a type conversion error.
func checkConversionError(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("error %v, want ErrTypeConversion", err)
	}
}
