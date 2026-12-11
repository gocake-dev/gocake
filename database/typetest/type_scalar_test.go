package typetest

import (
	"bytes"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
)

type conversion struct {
	in, want any
}

// checkToGo runs ToGo over cases; want nil means NULL.
func checkToGo(t *testing.T, typ database.Type, cases []conversion) {
	t.Helper()
	d := sqliteDriver(t)
	for _, c := range cases {
		got, err := typ.ToGo(c.in, d)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s ToGo(%#v) = %#v, %v; want %#v", typ.Name(), c.in, got, err, c.want)
		}
	}
}

func checkToDatabase(t *testing.T, typ database.Type, cases []conversion) {
	t.Helper()
	d := sqliteDriver(t)
	for _, c := range cases {
		got, err := typ.ToDatabase(c.in, d)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s ToDatabase(%#v) = %#v, %v; want %#v", typ.Name(), c.in, got, err, c.want)
		}
	}
}

func checkMarshal(t *testing.T, typ database.Type, cases []conversion) {
	t.Helper()
	for _, c := range cases {
		if got := typ.Marshal(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s Marshal(%#v) = %#v; want %#v", typ.Name(), c.in, got, c.want)
		}
	}
}

type stringer struct{}

func (stringer) String() string { return "from String()" }

// Text reads and writes as a string; numbers become their PHP text and a
// fmt.Stringer its String(), so a value object can be bound to a column.
//
// Ports: Database/Type/StringTypeTest::testToPHP, Database/Type/StringTypeTest::testToDatabase
func TestStringTypeConversions(t *testing.T) {
	typ := database.BuildType("string")
	checkToGo(t, typ, []conversion{{nil, nil}, {"word", "word"}, {2.123, "2.123"}, {[]byte("raw"), "raw"}})
	checkToDatabase(t, typ, []conversion{
		{nil, nil}, {"word", "word"}, {2.123, "2.123"}, {stringer{}, "from String()"},
		{true, "1"}, {false, ""}, {int64(-7), "-7"}, {1e25, "1.0E+25"}, {0.1 + 0.2, "0.3"},
	})
}

// A list is no text: binding one to a text column is an error, and as
// request data it is nil, so a crafted form field cannot become "Array".
//
// Ports: Database/Type/StringTypeTest::testToDatabaseInvalidArray, Database/Type/StringTypeTest::testMarshal
func TestStringTypeListsAndMarshal(t *testing.T) {
	typ := database.BuildType("string")
	_, err := typ.ToDatabase([]any{1, 2, 3}, sqliteDriver(t))
	checkConversionError(t, err)
	checkMarshal(t, typ, []conversion{{nil, nil}, {[]any{1, 2, 3}, nil}, {"word", "word"}, {2.123, "2.123"}})
	if oc, ok := typ.(database.OptionalConverter); !ok || oc.RequiresToGoCast() {
		t.Error("StringType should need no ToGo cast")
	}
}

// An integer column reads as an int64 whatever the driver returns: text
// is cut at its number, as PHP's (int).
//
// Ports: Database/Type/IntegerTypeTest::testToPHP, Database/Type/IntegerTypeTest::testToDatabase
func TestIntegerTypeConversions(t *testing.T) {
	typ := database.BuildType("integer")
	checkToGo(t, typ, []conversion{
		{nil, nil}, {"2", int64(2)}, {"2.3", int64(2)}, {"-2", int64(-2)}, {10, int64(10)},
		{"12abc", int64(12)}, {"abc", int64(0)}, {true, int64(1)},
	})
	checkToDatabase(t, typ, []conversion{
		{nil, nil}, {"", nil}, {2, int64(2)}, {"2", int64(2)}, {" 7 ", int64(7)}, {false, int64(0)},
	})
}

// Binding text that is no number to an integer column is an error rather
// than a silent 0, and so is a number outside int64.
//
// Ports: Database/Type/IntegerTypeTest::testToDatabaseInvalid
func TestIntegerTypeToDatabaseInvalid(t *testing.T) {
	typ := database.BuildType("integer")
	d := sqliteDriver(t)
	for _, v := range []any{
		[]any{"3", "4"}, "some-data", "6a88accf-a34e-4dd9-ade0-8d255ccaecbe",
		"1e30", uint64(1) << 63,
	} {
		_, err := typ.ToDatabase(v, d)
		checkConversionError(t, err)
	}
}

// A row's integer fields convert together; a non-numeric one is an
// error.
//
// Ports: Database/Type/IntegerTypeTest::testManyToPHP, Database/Type/IntegerTypeTest::testInvalidManyToPHP
func TestIntegerTypeManyToGo(t *testing.T) {
	typ := database.BuildType("integer").(database.BatchCaster)
	d := sqliteDriver(t)
	values := map[string]any{"a": nil, "b": "2.3", "c": "15", "d": "0.0", "e": 10}
	if err := typ.ManyToGo(values, []string{"a", "b", "c", "d", "e"}, d); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": nil, "b": int64(2), "c": int64(15), "d": int64(0), "e": int64(10)}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("ManyToGo = %#v, want %#v", values, want)
	}
	values = map[string]any{"a": nil, "b": "2.3", "f": "6a88accf-a34e-4dd9-ade0-8d255ccaecbe"}
	checkConversionError(t, typ.ManyToGo(values, []string{"a", "b", "f"}, d))
}

// Request data becomes an integer only when it is a number; text such as
// "2 monkeys" is nil, so validation sees that no number was given.
//
// Ports: Database/Type/IntegerTypeTest::testMarshal
func TestIntegerTypeMarshal(t *testing.T) {
	checkMarshal(t, database.BuildType("integer"), []conversion{
		{"some data", nil}, {"", nil}, {"0", int64(0)}, {"105", int64(105)}, {105, int64(105)},
		{"-105", int64(-105)}, {-105, int64(-105)}, {"1.25", int64(1)}, {"2 monkeys", nil},
		{[]any{"3", "4"}, nil}, {"+0123.45e2", int64(12345)}, {true, nil},
	})
}

// A float column reads as a float64.
//
// Ports: Database/Type/FloatTypeTest::testToPHP, Database/Type/FloatTypeTest::testManyToPHP
func TestFloatTypeToGo(t *testing.T) {
	typ := database.BuildType("float")
	checkToGo(t, typ, []conversion{{nil, nil}, {"2", 2.0}, {"15.3", 15.3}})
	values := map[string]any{"a": nil, "b": "2.3", "c": "15", "d": "0.0"}
	if err := typ.(database.BatchCaster).ManyToGo(values, []string{"a", "b", "c", "d"}, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": nil, "b": 2.3, "c": 15.0, "d": 0.0}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("ManyToGo = %#v, want %#v", values, want)
	}
}

// Values bound to a float column are cast as PHP's (float). A list is an
// error in gocake, where PHP binds 1.0 for any non-empty array, so
// FloatTypeTest::testToDatabase is declared in specs/deviations/Database.tsv
// rather than ported (specs/database-types.md, PHP casts).
func TestFloatTypeToDatabase(t *testing.T) {
	typ := database.BuildType("float")
	checkToDatabase(t, typ, []conversion{
		{"", nil}, {nil, nil}, {"some data", 0.0}, {2, 2.0}, {"2.51", 2.51},
	})
	_, err := typ.ToDatabase([]any{"3", "4"}, sqliteDriver(t))
	checkConversionError(t, err)
}

// Request data in a locale's number format ("1 230,73") is kept as text
// for a validator; other non-numbers are nil.
//
// Ports: Database/Type/FloatTypeTest::testMarshal
func TestFloatTypeMarshal(t *testing.T) {
	checkMarshal(t, database.BuildType("float"), []conversion{
		{"some data", nil}, {"", nil}, {"2.51", 2.51}, {"1 230,73", "1 230,73"},
		{"3.5 bears", nil}, {[]any{"3", "4"}, nil},
	})
}

// A value that is not finite is nil, not stored: PHP's is_numeric takes
// NAN and INF, but no column should receive them from request data, and a
// row holding NaN cannot be encoded as JSON.
func TestFloatTypeMarshalRefusesNonFinite(t *testing.T) {
	checkMarshal(t, database.BuildType("float"), []conversion{
		{math.NaN(), nil}, {math.Inf(1), nil}, {math.Inf(-1), nil}, {"1e400", nil}, {"-1e400", nil},
		{"NaN", nil}, {"Inf", nil}, {"0x1p3", nil}, {" 1.5e3 ", 1500.0},
	})
}

// FloatType parses locale-formatted numbers when UseLocaleParser is enabled.
//
// Ports: Database/Type/FloatTypeTest::testMarshalWithLocaleParsing
func TestFloatTypeMarshalWithLocaleParsing(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })

	typ := database.NewFloatType("float").UseLocaleParser()

	i18n.SetLocale("de_DE")
	if got := typ.Marshal("1.234,53"); got != 1234.53 {
		t.Errorf("de_DE Marshal(1.234,53) = %#v, want 1234.53", got)
	}
	i18n.SetLocale("en_US")
	if got := typ.Marshal("1,234"); got != 1234.0 {
		t.Errorf("en_US Marshal(1,234) = %#v, want 1234.0", got)
	}
	i18n.SetLocale("pt_BR")
	if got := typ.Marshal("5.987.123,231"); got != 5987123.231 {
		t.Errorf("pt_BR Marshal(5.987.123,231) = %#v, want 5987123.231", got)
	}
	typ.UseLocaleParser(false)
}

// Invalid strings return nil when FloatType uses the locale parser.
//
// Ports: Database/Type/FloatTypeTest::testMarshalWithLocaleParsingInvalidReturnsNull
func TestFloatTypeMarshalWithLocaleParsingInvalidReturnsNull(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })

	typ := database.NewFloatType("float").UseLocaleParser()
	i18n.SetLocale("en_US")
	for _, bad := range []string{"invalid", "abc"} {
		if got := typ.Marshal(bad); got != nil {
			t.Errorf("Marshal(%q) = %#v, want nil", bad, got)
		}
	}
	typ.UseLocaleParser(false)
}

// A boolean column accepts only true/false and 1/0, so a typo in code
// cannot store an unintended value.
//
// Ports: Database/Type/BoolTypeTest::testToDatabase, Database/Type/BoolTypeTest::testToDatabaseInvalid, Database/Type/BoolTypeTest::testToDatabaseInvalidArray
func TestBoolTypeToDatabase(t *testing.T) {
	typ := database.BuildType("boolean")
	checkToDatabase(t, typ, []conversion{
		{nil, nil}, {true, true}, {false, false}, {1, true}, {0, false}, {"1", true}, {"0", false},
	})
	d := sqliteDriver(t)
	for _, v := range []any{[]any{1, 2}, []any{1, 2, 3}, 2, "yes", 1.0} {
		_, err := typ.ToDatabase(v, d)
		checkConversionError(t, err)
	}
}

// Each database spells booleans its own way (1, "t", "TRUE"); all read
// as a Go bool.
//
// Ports: Database/Type/BoolTypeTest::testToPHP, Database/Type/BoolTypeTest::testManyToPHP
func TestBoolTypeToGo(t *testing.T) {
	typ := database.BuildType("boolean")
	checkToGo(t, typ, []conversion{
		{nil, nil}, {1, true}, {"1", true}, {"TRUE", true}, {"true", true}, {true, true},
		{0, false}, {"0", false}, {"FALSE", false}, {"false", false}, {false, false},
		{"0.0", true}, {[]byte("t"), false},
	})
	values := map[string]any{
		"a": nil, "b": "true", "c": "TRUE", "d": "false", "e": "FALSE",
		"f": "0", "g": "1", "h": true, "i": false,
	}
	fields := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	if err := typ.(database.BatchCaster).ManyToGo(values, fields, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"a": nil, "b": true, "c": true, "d": false, "e": false,
		"f": false, "g": true, "h": true, "i": false,
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("ManyToGo = %#v, want %#v", values, want)
	}
}

// A checkbox or select posts "on", "yes", "1"...; anything unclear is nil.
//
// Ports: Database/Type/BoolTypeTest::testMarshal
func TestBoolTypeMarshal(t *testing.T) {
	checkMarshal(t, database.BuildType("boolean"), []conversion{
		{nil, nil}, {true, true}, {1, true}, {"1", true}, {"true", true}, {"on", true},
		{false, false}, {"false", false}, {"0", false}, {0, false}, {"off", false},
		{"", nil}, {"not empty", nil}, {[]any{"2", "3"}, nil}, {" YES ", true},
	})
}

// Binary columns read as a []byte (CakePHP: a stream), which the caller
// owns; an io.Reader passes through.
//
// Ports: Database/Type/BinaryTypeTest::testToPHP, Database/Type/BinaryTypeTest::testToDatabase
func TestBinaryTypeConversions(t *testing.T) {
	typ := database.BuildType("binary")
	d := sqliteDriver(t)
	checkToGo(t, typ, []conversion{{nil, nil}, {"some data", []byte("some data")}})
	raw := []byte{0, 1, 2}
	got, err := typ.ToGo(raw, d)
	if err != nil || !bytes.Equal(got.([]byte), raw) {
		t.Fatalf("ToGo(raw) = %v, %v", got, err)
	}
	got.([]byte)[0] = 9
	if raw[0] != 0 {
		t.Error("ToGo shares the driver's buffer")
	}
	r := strings.NewReader("stream")
	if got, err := typ.ToGo(r, d); err != nil || got != r {
		t.Errorf("ToGo(reader) = %v, %v", got, err)
	}
	checkToDatabase(t, typ, []conversion{{"some data", "some data"}})
	if got, err := typ.ToDatabase(r, d); err != nil || got != r {
		t.Errorf("ToDatabase(reader) = %v, %v", got, err)
	}
}

// What is neither bytes nor a reader cannot be binary data.
//
// Ports: Database/Type/BinaryTypeTest::testToPHPFailure
func TestBinaryTypeToGoFailure(t *testing.T) {
	_, err := database.BuildType("binary").ToGo([]any{}, sqliteDriver(t))
	checkConversionError(t, err)
	if err == nil || !strings.Contains(err.Error(), "unable to convert `[]interface {}` into binary") {
		t.Errorf("error %v", err)
	}
}

// A UUID is text; an empty one is NULL so an unset key is generated.
//
// Ports: Database/Type/UuidTypeTest::testToPHP, Database/Type/UuidTypeTest::testToDatabase, Database/Type/UuidTypeTest::testMarshal
func TestUUIDTypeConversions(t *testing.T) {
	typ := database.BuildType("uuid")
	checkToGo(t, typ, []conversion{{nil, nil}, {"some data", "some data"}, {2, "2"}})
	checkToDatabase(t, typ, []conversion{
		{"some data", "some data"}, {2, "2"}, {nil, nil}, {"", nil}, {false, nil},
	})
	checkMarshal(t, typ, []conversion{{"", nil}, {2, "2"}, {"word", "word"}, {[]any{1, 2}, nil}})
}

// New rows get distinct random UUIDs.
//
// Ports: Database/Type/UuidTypeTest::testNewId
func TestUUIDTypeNewID(t *testing.T) {
	typ := database.BuildType("uuid")
	one, two := typ.NewID().(string), typ.NewID().(string)
	if one == two {
		t.Error("two equal ids")
	}
	uuid := regexp.MustCompile(`^[a-f0-9-]+$`)
	if !uuid.MatchString(one) || !uuid.MatchString(two) {
		t.Errorf("ids %q, %q are no UUIDs", one, two)
	}
	if database.BuildType("integer").NewID() != nil {
		t.Error("integer generates ids")
	}
}
