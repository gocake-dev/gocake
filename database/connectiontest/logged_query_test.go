package connectiontest

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// loggedDrivers are the three drivers of a connection named "test"; none
// connects, since a logged query only reads their configuration.
func loggedDrivers(t *testing.T) []database.Driver {
	t.Helper()
	var drivers []database.Driver
	for _, name := range []string{"Sqlite", "Mysql", "Postgres"} {
		d, err := database.NewDriver(name, map[string]any{"name": "test"})
		if err != nil {
			t.Fatalf("NewDriver(%s): %v", name, err)
		}
		drivers = append(drivers, d)
	}
	return drivers
}

// interpolated returns q.Interpolate() and fails the test on an error.
func interpolated(t *testing.T, q *database.LoggedQuery) string {
	t.Helper()
	s, err := q.Interpolate()
	if err != nil {
		t.Fatalf("Interpolate: %v", err)
	}
	return s
}

// withRedactor sets r for the rest of the test.
func withRedactor(t *testing.T, r database.LoggedQueryRedactor) {
	t.Helper()
	database.SetLoggedQueryRedactor(r)
	t.Cleanup(func() { database.SetLoggedQueryRedactor(nil) })
}

// A logged query without values reads as its SQL.
//
// Ports: Database/Log/LoggedQueryTest::testStringConversion
func TestLoggedQueryStringConversion(t *testing.T) {
	q := &database.LoggedQuery{Query: "SELECT foo FROM bar"}
	if got := q.String(); got != "SELECT foo FROM bar" {
		t.Fatalf("String() = %q", got)
	}
}

// The log shows the values a query ran with in place of its placeholders,
// so the logged line can be read (and rerun) as it was meant; each kind of
// value is written as the literal it stands for, on every driver.
//
// Ports: Database/Log/LoggedQueryTest::testStringInterpolation, Database/Log/LoggedQueryTest::testStringInterpolationNotNamed
func TestLoggedQueryStringInterpolation(t *testing.T) {
	for _, d := range loggedDrivers(t) {
		named := &database.LoggedQuery{
			Driver: d,
			Query:  "SELECT a FROM b where a = :p1 AND b = :p2 AND c = :p3 AND d = :p4 AND e = :p5 AND f = :p6",
			Params: []database.LoggedParam{
				{Name: "p1", Value: "string"}, {Name: "p3", Value: nil}, {Name: "p2", Value: 3},
				{Name: "p4", Value: true}, {Name: "p5", Value: false}, {Name: "p6", Value: 0},
			},
		}
		want := "SELECT a FROM b where a = 'string' AND b = 3 AND c = NULL AND d = TRUE AND e = FALSE AND f = 0"
		if got := interpolated(t, named); got != want {
			t.Errorf("%s named: got %q, want %q", d.Name(), got, want)
		}

		positional := &database.LoggedQuery{
			Driver: d,
			Query:  "SELECT a FROM b where a = ? AND b = ? AND c = ? AND d = ? AND e = ? AND f = ?",
			Params: []database.LoggedParam{
				{Value: "string"}, {Value: "3"}, {Value: nil}, {Value: true}, {Value: false}, {Value: 0},
			},
		}
		want = "SELECT a FROM b where a = 'string' AND b = '3' AND c = NULL AND d = TRUE AND e = FALSE AND f = 0"
		if got := interpolated(t, positional); got != want {
			t.Errorf("%s positional: got %q, want %q", d.Name(), got, want)
		}
	}
}

// A placeholder used twice shows its value twice, and :p1 is not mistaken
// for the start of :p11 or :p20, whatever order the values were bound in.
//
// Ports: Database/Log/LoggedQueryTest::testStringInterpolationDuplicate, Database/Log/LoggedQueryTest::testStringInterpolationNamed
func TestLoggedQueryStringInterpolationNames(t *testing.T) {
	dup := &database.LoggedQuery{
		Query:  "SELECT a FROM b where a = :p1 AND b = :p1 AND c = :p2 AND d = :p2",
		Params: []database.LoggedParam{{Name: "p1", Value: "string"}, {Name: "p2", Value: 3}},
	}
	if got, want := interpolated(t, dup), "SELECT a FROM b where a = 'string' AND b = 'string' AND c = 3 AND d = 3"; got != want {
		t.Errorf("duplicate: got %q, want %q", got, want)
	}

	prefixes := &database.LoggedQuery{
		Query: "SELECT a FROM b where a = :p1 AND b = :p11 AND c = :p20 AND d = :p2",
		Params: []database.LoggedParam{
			{Name: "p11", Value: "test"}, {Name: "p1", Value: "string"}, {Name: "p2", Value: 3}, {Name: "p20", Value: 5},
		},
	}
	if got, want := interpolated(t, prefixes), "SELECT a FROM b where a = 'string' AND b = 'test' AND c = 5 AND d = 3"; got != want {
		t.Errorf("named: got %q, want %q", got, want)
	}
}

// Quotes and backslashes in a value are escaped so the literal cannot end
// early, and $ (special in PHP's replacement) is kept as it is.
//
// Ports: Database/Log/LoggedQueryTest::testStringInterpolationSpecialChars
func TestLoggedQueryStringInterpolationSpecialChars(t *testing.T) {
	q := &database.LoggedQuery{
		Query: "SELECT a FROM b where a = :p1 AND b = :p2 AND c = :p3 AND d = :p4",
		Params: []database.LoggedParam{
			{Name: "p1", Value: "$2y$10$dUAIj"}, {Name: "p2", Value: "$0.23"},
			{Name: "p3", Value: `a\0b\1c\d`}, {Name: "p4", Value: "a'b"},
		},
	}
	want := `SELECT a FROM b where a = '$2y$10$dUAIj' AND b = '$0.23' AND c = 'a\\0b\\1c\\d' AND d = 'a''b'`
	if got := interpolated(t, q); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Binary values (a binary UUID) are written in hexadecimal so the log line
// stays readable text; a tab is ordinary text and is kept.
//
// Ports: Database/Log/LoggedQueryTest::testBinaryInterpolation, Database/Log/LoggedQueryTest::testBinaryInterpolationIgnored
func TestLoggedQueryBinaryInterpolation(t *testing.T) {
	uuid := strings.ReplaceAll(utility.UUID(), "-", "")
	raw, err := hex.DecodeString(uuid)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{string(raw), raw} {
		q := &database.LoggedQuery{
			Query:  "SELECT a FROM b where a = :p1",
			Params: []database.LoggedParam{{Name: "p1", Value: value}},
		}
		if got, want := interpolated(t, q), "SELECT a FROM b where a = '"+uuid+"'"; got != want {
			t.Errorf("%T: got %q, want %q", value, got, want)
		}
	}

	tab := &database.LoggedQuery{
		Query:  "SELECT a FROM b where a = :p1",
		Params: []database.LoggedParam{{Name: "p1", Value: "a\tz"}},
	}
	if got, want := interpolated(t, tab), "SELECT a FROM b where a = 'a\tz'"; got != want {
		t.Errorf("tab: got %q, want %q", got, want)
	}
}

// A value that contains a placeholder is written as it is: the query is
// read once, so one value cannot pull another into its literal (CakePHP
// replaces "?" one after another in the growing string).
func TestLoggedQueryInterpolationDoesNotRescan(t *testing.T) {
	q := &database.LoggedQuery{
		Query:  "SELECT a FROM b WHERE a = ? AND b = ? AND c = :c0",
		Params: []database.LoggedParam{{Value: "x?"}, {Value: ":c0"}, {Name: "c0", Value: "y"}},
	}
	want := "SELECT a FROM b WHERE a = 'x?' AND b = ':c0' AND c = 'y'"
	if got := interpolated(t, q); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A "?" or ":name" inside a string literal, a quoted identifier or a
// comment is text, not a placeholder: the builder's compiled SQL reaches the
// log with "?" placeholders, and a literal holding "?" must not take the
// first value and shift every later one (review 250). CakePHP logs the
// named placeholders, so its literals never meet a "?" from the builder.
func TestLoggedQueryInterpolationSkipsQuotedText(t *testing.T) {
	q := &database.LoggedQuery{
		Query:  "SELECT \"a?\" FROM b WHERE t = 'why? :c0' AND id = ? AND n = ? -- ok?\n",
		Params: []database.LoggedParam{{Value: 5}, {Value: "x"}},
	}
	want := "SELECT \"a?\" FROM b WHERE t = 'why? :c0' AND id = 5 AND n = 'x' -- ok?\n"
	if got := interpolated(t, q); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The structured context a log engine receives: the SQL with its
// placeholders, rows, milliseconds and role, plus the connection name when
// the driver is known. A query with only its SQL set has zero counts.
//
// Ports: Database/Log/LoggedQueryTest::testGetContext, Database/Log/LoggedQueryTest::testGetContextWithDriver, Database/Log/LoggedQueryTest::testSetContext
func TestLoggedQueryContext(t *testing.T) {
	q := &database.LoggedQuery{Query: "SELECT a FROM b where a = :p1", NumRows: 10, Took: 15 * time.Millisecond}
	got, err := q.Context()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"query": "SELECT a FROM b where a = :p1", "numRows": 10, "took": 15.0, "role": ""}
	if !equalContext(got, want) {
		t.Errorf("Context() = %v, want %v", got, want)
	}

	bare := &database.LoggedQuery{Query: "SELECT a FROM b where a = :p1"}
	got, err = bare.Context()
	if err != nil {
		t.Fatal(err)
	}
	want = map[string]any{"query": "SELECT a FROM b where a = :p1", "numRows": 0, "took": 0.0, "role": ""}
	if !equalContext(got, want) {
		t.Errorf("bare Context() = %v, want %v", got, want)
	}

	for _, d := range loggedDrivers(t) {
		q.Driver = d
		got, err := q.Context()
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"query": "SELECT a FROM b where a = :p1", "numRows": 10, "took": 15.0,
			"role": "write", "connection": "test",
		}
		if !equalContext(got, want) {
			t.Errorf("%s: Context() = %v, want %v", d.Name(), got, want)
		}
	}
}

// equalContext compares two logging contexts value by value and type.
func equalContext(got, want map[string]any) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// The connection name tells a shared log which connection ran a query.
//
// Ports: Database/Log/LoggedQueryTest::testGetConnectionName
func TestLoggedQueryConnectionName(t *testing.T) {
	q := &database.LoggedQuery{}
	if got := q.ConnectionName(); got != "" {
		t.Errorf("without a driver: %q", got)
	}
	for _, d := range loggedDrivers(t) {
		q.Driver = d
		if got := q.ConnectionName(); got != "test" {
			t.Errorf("%s: %q", d.Name(), got)
		}
	}
}

// Structured loggers serialise a logged query as JSON, including the error
// it failed with.
//
// Ports: Database/Log/LoggedQueryTest::testJsonSerialize
func TestLoggedQueryJSON(t *testing.T) {
	failure := errors.New("You fail!")
	q := &database.LoggedQuery{
		Query:   "SELECT a FROM b where a = :p1",
		Params:  []database.LoggedParam{{Name: "p1", Value: "$2y$10$dUAIj"}},
		NumRows: 4,
		Error:   failure,
	}
	got, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"query":"SELECT a FROM b where a = :p1","numRows":4,"params":{"p1":"$2y$10$dUAIj"},"took":0,` +
		`"error":{"class":"*errors.errorString","message":"You fail!"}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	positional := &database.LoggedQuery{Query: "SELECT ?", Params: []database.LoggedParam{{Value: 1}}}
	got, err = json.Marshal(positional)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"query":"SELECT ?","numRows":0,"params":[1],"took":0,"error":null}`; string(got) != want {
		t.Errorf("positional: got %s, want %s", got, want)
	}
}

// A redactor keeps secrets bound as values out of the rendered SQL.
//
// Ports: Database/Log/LoggedQueryTest::testRedactorAppliedToInterpolatedString
func TestLoggedQueryRedactorInterpolatedString(t *testing.T) {
	withRedactor(t, func(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
		for i := range params {
			if params[i].Name == "secret" {
				params[i].Value = "«REDACTED»"
			}
		}
		return query, params, nil
	})
	q := &database.LoggedQuery{
		Query:  "SELECT a FROM b WHERE a = :secret AND b = :other",
		Params: []database.LoggedParam{{Name: "secret", Value: "super-private"}, {Name: "other", Value: "visible"}},
	}
	if got, want := q.String(), "SELECT a FROM b WHERE a = '«REDACTED»' AND b = 'visible'"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if q.Params[0].Value != "super-private" {
		t.Errorf("the redactor changed the query's own params: %v", q.Params)
	}
}

// replaceSecretKey is a redactor that scrubs a secret written into the SQL.
func replaceSecretKey(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
	return strings.ReplaceAll(query, "SECRET-KEY", "«REDACTED»"), params, nil
}

// Secrets written into the SQL itself are scrubbed too, both in the
// rendered line and in the context structured loggers read.
//
// Ports: Database/Log/LoggedQueryTest::testRedactorRewritesInlinedQueryText, Database/Log/LoggedQueryTest::testRedactorAppliedToGetContext
func TestLoggedQueryRedactorInlinedQueryText(t *testing.T) {
	withRedactor(t, replaceSecretKey)
	q := &database.LoggedQuery{Query: "SELECT AES_DECRYPT(field, 'SECRET-KEY') FROM t"}
	want := "SELECT AES_DECRYPT(field, '«REDACTED»') FROM t"
	if got := q.String(); got != want {
		t.Errorf("String() = %q", got)
	}
	ctx, err := q.Context()
	if err != nil {
		t.Fatal(err)
	}
	if ctx["query"] != want {
		t.Errorf("Context()[query] = %q", ctx["query"])
	}
}

// JSON, read by structured loggers, carries the redacted SQL and values.
//
// Ports: Database/Log/LoggedQueryTest::testRedactorAppliedToJsonSerialize
func TestLoggedQueryRedactorJSON(t *testing.T) {
	withRedactor(t, func(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
		for i := range params {
			if params[i].Name == "secret" {
				params[i].Value = "«REDACTED»"
			}
		}
		return replaceSecretKey(query, params)
	})
	q := &database.LoggedQuery{
		Query:  "SELECT AES_DECRYPT(field, 'SECRET-KEY') FROM t WHERE x = :secret",
		Params: []database.LoggedParam{{Name: "secret", Value: "super-private"}},
	}
	encoded, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Query  string            `json:"query"`
		Params map[string]string `json:"params"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Query != "SELECT AES_DECRYPT(field, '«REDACTED»') FROM t WHERE x = :secret" {
		t.Errorf("query = %q", decoded.Query)
	}
	if len(decoded.Params) != 1 || decoded.Params["secret"] != "«REDACTED»" {
		t.Errorf("params = %v", decoded.Params)
	}
}

// Clearing the redactor restores the plain rendering.
//
// Ports: Database/Log/LoggedQueryTest::testRedactorCanBeCleared
func TestLoggedQueryRedactorCleared(t *testing.T) {
	withRedactor(t, func(query string, params []database.LoggedParam) (string, []database.LoggedParam, error) {
		for i := range params {
			params[i].Value = "«REDACTED»"
		}
		return query, params, nil
	})
	database.SetLoggedQueryRedactor(nil)
	q := &database.LoggedQuery{Query: "SELECT a FROM b WHERE a = :p1", Params: []database.LoggedParam{{Name: "p1", Value: "visible"}}}
	if got, want := q.String(), "SELECT a FROM b WHERE a = 'visible'"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A failing redactor must not fall back to the raw values it was meant to
// scrub: its error reaches the caller, and String shows no SQL at all.
//
// Ports: Database/Log/LoggedQueryTest::testRedactorThatThrowsPropagates
func TestLoggedQueryRedactorErrorPropagates(t *testing.T) {
	blewUp := errors.New("redactor blew up")
	withRedactor(t, func(string, []database.LoggedParam) (string, []database.LoggedParam, error) {
		return "", nil, blewUp
	})
	q := &database.LoggedQuery{Query: "SELECT a FROM b WHERE a = :p1", Params: []database.LoggedParam{{Name: "p1", Value: "visible"}}}
	if _, err := q.Interpolate(); !errors.Is(err, blewUp) {
		t.Errorf("Interpolate err = %v", err)
	}
	if _, err := q.Context(); !errors.Is(err, blewUp) {
		t.Errorf("Context err = %v", err)
	}
	if _, err := json.Marshal(q); !errors.Is(err, blewUp) {
		t.Errorf("MarshalJSON err = %v", err)
	}
	if s := q.String(); strings.Contains(s, "visible") || strings.Contains(s, "SELECT") || !strings.Contains(s, "redactor blew up") {
		t.Errorf("String() = %q", s)
	}
}
