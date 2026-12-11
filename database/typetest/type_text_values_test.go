package typetest

import (
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/utility"
)

// A decimal column reads as text whatever the driver returns, so no
// digit of an exact number is lost to a float64.
//
// Ports: Database/Type/DecimalTypeTest::testToPHP, Database/TypeFactoryTest::testDecimalToPHP
func TestDecimalTypeToGo(t *testing.T) {
	typ := database.BuildType("decimal")
	if _, ok := typ.(*database.DecimalType); !ok {
		t.Fatalf("decimal builds %T", typ)
	}
	checkToGo(t, typ, []conversion{
		{nil, nil}, {"2", "2"}, {"15.3", "15.3"}, {"3.14159", "3.14159"},
		{3.14159, "3.14159"}, {3, "3"}, {[]byte("0.0"), "0.0"},
	})
}

// A whole row converts in place: every present field becomes text and
// NULLs stay nil.
//
// Ports: Database/Type/DecimalTypeTest::testManyToPHP
func TestDecimalTypeManyToGo(t *testing.T) {
	typ := database.NewDecimalType("decimal")
	row := map[string]any{"a": nil, "b": "2.3", "c": int64(15), "d": 0.0}
	if err := typ.ManyToGo(row, []string{"a", "b", "c", "d"}, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": nil, "b": "2.3", "c": "15", "d": "0"}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("ManyToGo = %#v, want %#v", row, want)
	}
}

type numericStringer string

func (n numericStringer) String() string { return string(n) }

// Numbers and numeric text are bound unchanged (a large decimal string
// keeps all its digits); empty values are NULL.
//
// Ports: Database/Type/DecimalTypeTest::testToDatabase
func TestDecimalTypeToDatabase(t *testing.T) {
	typ := database.NewDecimalType("decimal")
	checkToDatabase(t, typ, []conversion{
		{"", nil}, {nil, nil}, {2, int64(2)}, {2.99, 2.99}, {"2.51", "2.51"},
		{0.123456789, 0.123456789},
		{"1234567890123456789.2", "1234567890123456789.2"},
		{1234567890123456789.2, 1234567890123456789.2},
		{numericStringer("12.5"), "12.5"},
	})
}

// Text that is not a number, or a list, cannot reach a decimal column:
// it is an error rather than a silent zero.
//
// Ports: Database/Type/DecimalTypeTest::testToDatabaseInvalid, Database/Type/DecimalTypeTest::testToDatabaseInvalid2
func TestDecimalTypeToDatabaseInvalid(t *testing.T) {
	typ := database.NewDecimalType("decimal")
	for _, v := range []any{[]any{"3", "4"}, "some data", numericStringer("twelve")} {
		_, err := typ.ToDatabase(v, sqliteDriver(t))
		checkConversionError(t, err)
	}
}

// Request data keeps its text when it is a number, or looks like one
// written with a locale's separators ("1 230,73"), for a validator to
// judge; anything else is nil. A float64 is written as PHP writes it,
// which is why decimals should arrive as text.
//
// Ports: Database/Type/DecimalTypeTest::testMarshal
func TestDecimalTypeMarshal(t *testing.T) {
	checkMarshal(t, database.NewDecimalType("decimal"), []conversion{
		{"some data", nil}, {"", nil}, {nil, nil}, {"2.51", "2.51"}, {"1 230,73", "1 230,73"},
		{"3.5 bears", nil}, {[]any{"3", "4"}, nil},
		{"0.1234567890123456789", "0.1234567890123456789"},
		{1234567890123456789.2, "1.2345678901235E+18"},
	})
}

// DecimalType parses locale-formatted numbers when UseLocaleParser is enabled.
//
// Ports: Database/Type/DecimalTypeTest::testMarshalWithLocaleParsing
func TestDecimalTypeMarshalWithLocaleParsing(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })

	typ := database.NewDecimalType("decimal").UseLocaleParser()

	i18n.SetLocale("de_DE")
	if got := typ.Marshal("1.234,53"); got != "1234.53" {
		t.Errorf("de_DE Marshal(1.234,53) = %#v, want 1234.53", got)
	}
	i18n.SetLocale("en_US")
	if got := typ.Marshal("1,234"); got != "1234" {
		t.Errorf("en_US Marshal(1,234) = %#v, want 1234", got)
	}
	i18n.SetLocale("pt_BR")
	if got := typ.Marshal("5.987.123,231"); got != "5987123.231" {
		t.Errorf("pt_BR Marshal(5.987.123,231) = %#v, want 5987123.231", got)
	}
	typ.UseLocaleParser(false)
}

// DecimalType strips Danish thousands dots under da_DK.
//
// Ports: Database/Type/DecimalTypeTest::testMarshalWithLocaleParsingDanish
func TestDecimalTypeMarshalWithLocaleParsingDanish(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })

	typ := database.NewDecimalType("decimal").UseLocaleParser()
	i18n.SetLocale("da_DK")
	if got := typ.Marshal("47.500"); got != "47500" {
		t.Errorf("da_DK Marshal(47.500) = %#v, want 47500", got)
	}
	typ.UseLocaleParser(false)
}

// Invalid strings return nil when DecimalType uses the locale parser.
//
// Ports: Database/Type/DecimalTypeTest::testMarshalWithLocaleParsingInvalidReturnsNull
func TestDecimalTypeMarshalWithLocaleParsingInvalidReturnsNull(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })

	typ := database.NewDecimalType("decimal").UseLocaleParser()
	i18n.SetLocale("en_US")
	for _, bad := range []string{"invalid", "abc"} {
		if got := typ.Marshal(bad); got != nil {
			t.Errorf("Marshal(%q) = %#v, want nil", bad, got)
		}
	}
	typ.UseLocaleParser(false)
}

// JSON text reads back as the Go value it encodes; NULL is nil.
//
// Ports: Database/Type/JsonTypeTest::testToPHP
func TestJSONTypeToGo(t *testing.T) {
	typ := database.BuildType("json")
	if _, ok := typ.(*database.JSONType); !ok {
		t.Fatalf("json builds %T", typ)
	}
	checkToGo(t, typ, []conversion{
		{nil, nil}, {`"word"`, "word"}, {"2.123", 2.123}, {[]byte(`{"a":[1,"x",true,null]}`),
			map[string]any{"a": []any{int64(1), "x", true, nil}}},
		{"not json", nil}, {"1 2", nil}, {int64(5), nil},
		{"9223372036854775808", 9223372036854775808.0},
	})
	big := database.NewJSONType("json").SetDecodingOptions(database.JSONBigIntAsString)
	checkToGo(t, big, []conversion{{"[9223372036854775808, 7]", []any{"9223372036854775808", int64(7)}}})
}

// A row decodes in place; integers are int64 and other numbers float64,
// as json_decode reads them.
//
// Ports: Database/Type/JsonTypeTest::testManyToPHP
func TestJSONTypeManyToGo(t *testing.T) {
	typ := database.NewJSONType("json")
	row := map[string]any{"a": nil, "b": "[1,2,3]", "c": `"123"`, "d": "2.3"}
	if err := typ.ManyToGo(row, []string{"a", "b", "c", "d"}, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"a": nil, "b": []any{int64(1), int64(2), int64(3)}, "c": "123", "d": 2.3}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("ManyToGo = %#v, want %#v", row, want)
	}
	row = map[string]any{"e": 5}
	checkConversionError(t, typ.ManyToGo(row, []string{"e"}, sqliteDriver(t)))
}

// Values are written as CakePHP writes them, so that text stored by
// either framework is the same: slashes and non-ASCII characters
// escaped unless asked otherwise.
//
// Ports: Database/Type/JsonTypeTest::testToDatabase
func TestJSONTypeToDatabase(t *testing.T) {
	checkToDatabase(t, database.BuildType("json"), []conversion{
		{nil, nil}, {"word", `"word"`}, {2.123, "2.123"},
		{map[string]any{"a": "b"}, `{"a":"b"}`},
		{[]any{"é", "a/b", "<&'\">", "😀"}, tilde(`["~u00e9","a~/b","<&'~">","~ud83d~ude00"]`)},
	})
}

// A stream cannot be stored as JSON, nor can a value JSON has no form
// for; both are errors instead of "{}" or a panic.
//
// Ports: Database/Type/JsonTypeTest::testToDatabaseInvalid
func TestJSONTypeToDatabaseInvalid(t *testing.T) {
	f := openThisFile(t)
	typ := database.NewJSONType("json")
	for _, v := range []any{f, make(chan int), func() {}} {
		_, err := typ.ToDatabase(v, sqliteDriver(t))
		checkConversionError(t, err)
	}
}

// Request data for a JSON column is kept as it is: any value can be
// stored.
//
// Ports: Database/Type/JsonTypeTest::testMarshal
func TestJSONTypeMarshal(t *testing.T) {
	checkMarshal(t, database.NewJSONType("json"), []conversion{
		{nil, nil}, {"", ""}, {"word", "word"}, {2.123, 2.123}, {[]any{1, 2, 3}, []any{1, 2, 3}},
		{map[string]any{"a": 1, "0": 2}, map[string]any{"a": 1, "0": 2}},
	})
}

// The encoding flags change how text is written, as json_encode's do.
//
// Ports: Database/Type/JsonTypeTest::testEncodingOptions
func TestJSONTypeEncodingOptions(t *testing.T) {
	cases := []struct {
		opts database.JSONOptions
		in   any
		want string
	}{
		{database.JSONUnescapedUnicode | database.JSONUnescapedSlashes,
			[]any{"é", "https://cakephp.org/"}, `["é","https://cakephp.org/"]`},
		{database.JSONHexTag | database.JSONHexAmp | database.JSONHexApos | database.JSONHexQuot,
			"<&'\">", tilde(`"~u003C~u0026~u0027~u0022~u003E"`)},
		{database.JSONPrettyPrint, map[string]any{"a": []any{1}, "b": []any{}},
			"{\n    \"a\": [\n        1\n    ],\n    \"b\": []\n}"},
	}
	for _, c := range cases {
		typ := database.NewJSONType("json").SetEncodingOptions(c.opts)
		got, err := typ.ToDatabase(c.in, sqliteDriver(t))
		if err != nil || got != c.want {
			t.Errorf("options %b: ToDatabase(%#v) = %#v, %v; want %#v", c.opts, c.in, got, err, c.want)
		}
	}
}

// A UUID is stored as its 16 bytes; read back, bytes are written as hex
// with each 32 digits grouped as a UUID (a 36-character UUID string
// read as bytes holds two). A stream passes through.
//
// Ports: Database/Type/BinaryUuidTypeTest::testToPHP
func TestBinaryUUIDTypeToGo(t *testing.T) {
	typ := database.BuildType("binaryuuid")
	if _, ok := typ.(*database.BinaryUUIDType); !ok {
		t.Fatalf("binaryuuid builds %T", typ)
	}
	d := sqliteDriver(t)
	got, err := typ.ToGo(nil, d)
	if got != nil || err != nil {
		t.Errorf("ToGo(nil) = %#v, %v", got, err)
	}
	got, err = typ.ToGo(utility.UUID(), d)
	re := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	if s, _ := got.(string); err != nil || len(re.FindAllString(s, -1)) != 2 {
		t.Errorf("ToGo(uuid text) = %#v, %v; want two UUIDs", got, err)
	}
	raw, _ := hex.DecodeString("0123456789abcdef0123456789abcdef")
	checkToGo(t, typ, []conversion{{raw, "01234567-89ab-cdef-0123-456789abcdef"}})
	f := openThisFile(t)
	if got, err := typ.ToGo(f, d); got != f || err != nil {
		t.Errorf("ToGo(file) = %#v, %v", got, err)
	}
	if typ.NewID() == nil {
		t.Error("NewID is nil")
	}
}

// A value that cannot be bytes is an error naming its type.
//
// Ports: Database/Type/BinaryUuidTypeTest::testToPHPFailure
func TestBinaryUUIDTypeToGoFailure(t *testing.T) {
	_, err := database.NewBinaryUUIDType("binaryuuid").ToGo([]any{}, sqliteDriver(t))
	checkConversionError(t, err)
	if err == nil || !strings.Contains(err.Error(), "unable to convert `[]interface {}` into binary uuid") {
		t.Errorf("error = %v", err)
	}
}

// A UUID string, with or without dashes, is packed into 16 bytes; a
// stream or packed bytes are bound as they are.
//
// Ports: Database/Type/BinaryUuidTypeTest::testToDatabase
func TestBinaryUUIDTypeToDatabase(t *testing.T) {
	typ := database.NewBinaryUUIDType("binaryuuid")
	d := sqliteDriver(t)
	u := utility.UUID()
	for _, in := range []string{u, strings.ReplaceAll(u, "-", "")} {
		got, err := typ.ToDatabase(in, d)
		b, _ := got.([]byte)
		if err != nil || hex.EncodeToString(b) != strings.ReplaceAll(u, "-", "") {
			t.Errorf("ToDatabase(%q) = %#v, %v", in, got, err)
		}
	}
	f := openThisFile(t)
	if got, err := typ.ToDatabase(f, d); got != f || err != nil {
		t.Errorf("ToDatabase(file) = %#v, %v", got, err)
	}
	checkToDatabase(t, typ, []conversion{{[]byte{1, 2}, []byte{1, 2}}})
}

// Text that is not UUID-sized is NULL; UUID-sized text that is not
// hexadecimal is an error (PHP would store garbage).
//
// Ports: Database/Type/BinaryUuidTypeTest::testToDatabaseInvalid
func TestBinaryUUIDTypeToDatabaseInvalid(t *testing.T) {
	typ := database.NewBinaryUUIDType("binaryuuid")
	checkToDatabase(t, typ, []conversion{{"mUMPWUxCpaCi685A9fEwJZ", nil}})
	_, err := typ.ToDatabase("zzzzzzzz-zzzz-zzzz-zzzz-zzzzzzzzzzzz", sqliteDriver(t))
	checkConversionError(t, err)
	if !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("err = %v", err)
	}
}

// tilde writes ~ as a backslash, for expected JSON escapes.
func tilde(s string) string { return strings.ReplaceAll(s, "~", "\\") }

// openThisFile opens this test file as a stream (PHP's resource).
func openThisFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open("type_text_values_test.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

// TestDecimalBoundValue: a float bound for a decimal is sent as PHP's
// (string) cast writes it, as CakePHP's PDO::PARAM_STR binding does, so
// that a float condition matches the row a float was saved to; text and
// integers are sent as they are, and a non-decimal still fails.
func TestDecimalBoundValue(t *testing.T) {
	typ := database.NewDecimalType("decimal")
	for _, c := range []struct {
		in, want any
	}{
		{0.1234567890123456789, "0.12345678901235"},
		{2.99, "2.99"},
		{1234567890123456789.2, "1.2345678901235E+18"},
		{"1234567890123456789.2", "1234567890123456789.2"},
		{int64(2), int64(2)},
		{nil, nil},
	} {
		got, err := database.BoundValue(typ, c.in, nil)
		if err != nil || got != c.want {
			t.Errorf("BoundValue(%v) = %#v, %v; want %#v", c.in, got, err, c.want)
		}
	}
	if _, err := database.BoundValue(typ, "some data", nil); !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("BoundValue(some data) error %v, want ErrTypeConversion", err)
	}
	// Types without StatementValue send ToDatabase's result.
	if got, err := database.BoundValue(database.NewFloatType("float"), 0.1234567890123456789, nil); err != nil || got != 0.1234567890123456789 {
		t.Errorf("float BoundValue = %#v, %v", got, err)
	}
}
