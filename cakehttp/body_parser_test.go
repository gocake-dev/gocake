package cakehttp_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/cakehttp"
)

// parseBody runs m on a request with the method, content type and body,
// and returns the parsed body the next handler saw.
func parseBody(t *testing.T, m *cakehttp.BodyParserMiddleware, method, contentType, body string) (map[string]any, error) {
	t.Helper()
	r := httptest.NewRequest(method, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	var seen map[string]any
	_, err := m.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		seen = req.ParsedBody()
		return cakehttp.NewResponse(), nil
	}))
	return seen, err
}

var bodyMethods = []string{http.MethodPatch, http.MethodPut, http.MethodPost, http.MethodDelete}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testConstructorMethodsOption, Http/Middleware/BodyParserMiddlewareTest::testSetMethodsReturn, Http/Middleware/BodyParserMiddlewareTest::testConstructorJsonOption
//
// The methods and the content types a parser covers are what decide which
// requests have their body replaced, so both must be configurable.
func TestBodyParserOptions(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{Methods: []string{"PUT"}})
	if got := m.Methods(); !slices.Equal(got, []string{"PUT"}) {
		t.Errorf("Methods() = %v", got)
	}
	m = cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	if got := m.Methods(); !slices.Equal(got, []string{"PUT", "POST", "PATCH", "DELETE"}) {
		t.Errorf("default Methods() = %v", got)
	}
	if m.SetMethods([]string{"PUT"}) != m || !slices.Equal(m.Methods(), []string{"PUT"}) {
		t.Errorf("SetMethods did not return m or set the methods: %v", m.Methods())
	}
	if got := m.ParserTypes(); !slices.Equal(got, []string{"application/json", "text/json"}) {
		t.Errorf("default ParserTypes() = %v", got)
	}
	none := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{NoJSON: true})
	if got := none.ParserTypes(); len(got) != 0 {
		t.Errorf("NoJSON ParserTypes() = %v", got)
	}
}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testAddParserReturn, Http/Middleware/BodyParserMiddlewareTest::testAddParserOverwrite
//
// An application replaces a built-in parser by adding its own for the
// same type; the last one added must win.
func TestBodyParserAddParser(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{NoJSON: true})
	first := func([]byte) (map[string]any, error) { return map[string]any{"first": true}, nil }
	second := func([]byte) (map[string]any, error) { return map[string]any{"0": "overridden"}, nil }
	if m.AddParser([]string{"application/json"}, first) != m {
		t.Fatal("AddParser did not return m")
	}
	m.AddParser([]string{"Application/JSON"}, second)
	if got := m.ParserTypes(); !slices.Equal(got, []string{"application/json"}) {
		t.Fatalf("ParserTypes() = %v", got)
	}
	got, err := parseBody(t, m, http.MethodPost, "application/json", "{}")
	if err != nil || !reflect.DeepEqual(got, map[string]any{"0": "overridden"}) {
		t.Errorf("parsed body = %v, %v; want the second parser's", got, err)
	}
}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testInvokeMismatchedType, Http/Middleware/BodyParserMiddlewareTest::testInvokeNoParseOnSafe
//
// Bodies of other types, and of GET and HEAD, are left alone.
func TestBodyParserSkips(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	for _, method := range bodyMethods {
		got, err := parseBody(t, m, method, "text/csv", "a,b,c")
		if err != nil || len(got) != 0 {
			t.Errorf("%s text/csv: %v, %v", method, got, err)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		got, err := parseBody(t, m, method, "application/json", `{"title": "yay"}`)
		if err != nil || len(got) != 0 {
			t.Errorf("%s json: %v, %v", method, got, err)
		}
	}
}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testInvokeParse, Http/Middleware/BodyParserMiddlewareTest::testInvokeCaseInsensitiveContentType, Http/Middleware/BodyParserMiddlewareTest::testInvokeParseStripCharset
//
// A JSON API's request data reaches the controller as the parsed body,
// whatever the case of the type and with a charset parameter.
func TestBodyParserParsesJSON(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	want := map[string]any{"title": "yay"}
	for _, method := range bodyMethods {
		for _, ct := range []string{"application/json", "ApPlIcAtIoN/JSoN", "text/json"} {
			got, err := parseBody(t, m, method, ct, `{"title": "yay"}`)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s: %v, %v", method, ct, got, err)
			}
		}
	}
	got, err := parseBody(t, m, http.MethodPost, "application/json; charset=utf-8", `{"title": "yay"}`)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("with charset: %v, %v", got, err)
	}
}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testInvokeParseNoArray
//
// The parsed body is always an array in CakePHP: scalars and lists are
// cast, null and an empty body are empty.
func TestBodyParserScalars(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	for body, want := range map[string]map[string]any{
		"":        {},
		"true":    {"0": true},
		"false":   {"0": false},
		"0":       {"0": int64(0)},
		"0.1":     {"0": 0.1},
		`"cake"`:  {"0": "cake"},
		"null":    {},
		`[1,"a"]`: {"0": int64(1), "1": "a"},
	} {
		got, err := parseBody(t, m, http.MethodPost, "application/json", body)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %#v, %v; want %#v", body, got, err, want)
		}
	}
}

// Ports: Http/Middleware/BodyParserMiddlewareTest::testInvokeParseInvalidJson
//
// A body that is not JSON is the client's mistake: 400, never a 500.
func TestBodyParserInvalidJSON(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	for _, body := range []string{"lol", "{", `{"a":1}}`, `{"a":1} {}`, "[1,]", `{1:2}`, "\xff"} {
		_, err := parseBody(t, m, http.MethodPost, "application/json", body)
		if cakehttp.ErrorStatus(err) != http.StatusBadRequest {
			t.Errorf("%q: error %v (status %d), want 400", body, err, cakehttp.ErrorStatus(err))
		}
	}
}

// DecodeJSON keeps the shapes the rest of the framework reads: nested
// objects as maps, arrays as slices, integers as int64.
func TestDecodeJSONShapes(t *testing.T) {
	got, err := cakehttp.DecodeJSON([]byte(`{"a":{"b":[1,2.5,"x",null,{"c":true}]},"big":12345678901234567890,"e":1e2}`), cakehttp.FormLimits{})
	want := map[string]any{
		"a":   map[string]any{"b": []any{int64(1), 2.5, "x", nil, map[string]any{"c": true}}},
		"big": 12345678901234567890.0,
		"e":   100.0,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("DecodeJSON = %#v, %v", got, err)
	}
}

// HOST-01: a JSON body nested deeper than MaxNestingLevel, or holding more
// than MaxInputVars values, is refused before it is built, so hostile
// input costs neither unbounded recursion nor unbounded memory.
func TestDecodeJSONLimits(t *testing.T) {
	limits := cakehttp.FormLimits{MaxNestingLevel: 3, MaxInputVars: 4}
	for body, ok := range map[string]bool{
		`[[[]]]`:               true,
		`[[[[]]]]`:             false,
		`{"a":{"b":{"c":1}}}`:  true,
		`{"a":{"b":{"c":{}}}}`: false,
		`[1,2,3,4]`:            true,
		`[1,2,3,4,5]`:          false,
		`{"a":[1,2],"b":1}`:    true,
		`{"a":[1,2,3],"b":1}`:  false,
	} {
		_, err := cakehttp.DecodeJSON([]byte(body), limits)
		if ok && err != nil {
			t.Errorf("%s: %v, want it decoded", body, err)
		}
		if !ok && !errors.Is(err, cakehttp.ErrJSONLimit) {
			t.Errorf("%s: %v, want ErrJSONLimit", body, err)
		}
	}
	// The defaults: 64 levels and 1000 values.
	deep := strings.Repeat("[", 64) + strings.Repeat("]", 64)
	if _, err := cakehttp.DecodeJSON([]byte(deep), cakehttp.FormLimits{}); err != nil {
		t.Errorf("64 levels: %v", err)
	}
	for _, body := range []string{
		strings.Repeat("[", 65) + strings.Repeat("]", 65),
		strings.Repeat(`{"a":`, 100000) + "1" + strings.Repeat("}", 100000),
		"[" + strings.Repeat("1,", 1000) + "1]",
	} {
		if _, err := cakehttp.DecodeJSON([]byte(body), cakehttp.FormLimits{}); !errors.Is(err, cakehttp.ErrJSONLimit) {
			t.Errorf("%.20s...: %v, want ErrJSONLimit", body, err)
		}
	}
	// Through the middleware, the refusal is a 400.
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{Limits: limits})
	if _, err := parseBody(t, m, http.MethodPost, "application/json", `[1,2,3,4,5]`); cakehttp.ErrorStatus(err) != http.StatusBadRequest {
		t.Errorf("over the limit through the middleware: %v", err)
	}
}

// HOST-01: the query string is read within MaxInputVars pairs, like a form
// body; names are not expanded, so it nests one level at most.
func TestQueryLimits(t *testing.T) {
	var sb strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&sb, "f%d=%d&", i, i)
	}
	r := httptest.NewRequest(http.MethodGet, "/?"+sb.String()+"last=1", nil)
	q := cakehttp.NewServerRequest(r).Query()
	if len(q) != cakehttp.DefaultMaxInputVars || q.Get("f999") != "999" || q.Has("f1000") || q.Has("last") {
		t.Errorf("default limit: %d names, f999=%q, f1000 %v", len(q), q.Get("f999"), q.Has("f1000"))
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{MaxInputVars: 10})
	if err != nil {
		t.Fatal(err)
	}
	if q := req.Query(); len(q) != 10 || q.Has("f10") {
		t.Errorf("limit 10: %d names", len(q))
	}
	r = httptest.NewRequest(http.MethodGet, "/?a[b][c]=1&bad=%zz&x=1;y=2&a=%20b&a=c", nil)
	q = cakehttp.NewServerRequest(r).Query()
	if q.Get("a[b][c]") != "1" || q.Get("bad") != "%zz" || q.Get("x") != "1;y=2" || !slices.Equal(q["a"], []string{" b", "c"}) {
		t.Errorf("query = %v", q)
	}
}

// REV-18: PHP fills $_GET splitting on "&" only and decoding with
// urldecode, so a search for "a;b" or "100%" reaches the controller as
// typed. net/url drops such pairs, which silently lost the user's input.
func TestQueryKeepsSemicolonsAndMalformedEscapes(t *testing.T) {
	for raw, want := range map[string]string{
		"q=a;b":       "a;b",
		"q=100%":      "100%",
		"q=50%25+off": "50% off",
		"q=%4":        "%4",
		"q=%e2%82%ac": "\u20ac",
	} {
		r := httptest.NewRequest(http.MethodGet, "/articles", nil)
		r.URL.RawQuery = raw
		q := cakehttp.NewServerRequest(r).Query()
		if !slices.Equal(q["q"], []string{want}) || len(q) != 1 {
			t.Errorf("?%s: Query() = %q, want q=%q", raw, q, want)
		}
		if got := cakehttp.ParseForm(raw, cakehttp.FormLimits{})["q"]; got != want {
			t.Errorf("?%s: ParseForm q = %q, want %q", raw, got, want)
		}
	}
}

// FuzzDecodeJSON: decoding a JSON body never panics, agrees with
// encoding/json about what is valid JSON when it is within the limits,
// and never builds more than the limits allow.
func FuzzDecodeJSON(f *testing.F) {
	for _, seed := range []string{
		`{"a":1}`, `[1,2,[3]]`, `"x"`, `null`, ``, `lol`, `{"a":{"b":{"c":{}}}}`,
		`[[[[[[[[[[]]]]]]]]]]`, `{"a":1}}`, `1e999`, `-0`, `{"":[]}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		limits := cakehttp.FormLimits{MaxInputVars: 20, MaxNestingLevel: 4}
		got, err := cakehttp.DecodeJSON([]byte(s), limits)
		if err != nil {
			if !errors.Is(err, cakehttp.ErrJSONLimit) && json.Valid([]byte(s)) && utf8.ValidString(s) {
				t.Fatalf("valid JSON refused: %v", err)
			}
			return
		}
		if s != "" && !json.Valid([]byte(s)) {
			t.Fatalf("invalid JSON accepted: %#v", got)
		}
		values := 0
		var check func(v any, depth int)
		check = func(v any, depth int) {
			if depth > limits.MaxNestingLevel {
				t.Fatalf("nested %d deep", depth)
			}
			switch v := v.(type) {
			case []any:
				for _, e := range v {
					values++
					check(e, depth+1)
				}
			case map[string]any:
				for _, e := range v {
					values++
					check(e, depth+1)
				}
			}
		}
		for _, v := range got {
			check(v, 1)
		}
		if values > limits.MaxInputVars {
			t.Fatalf("%d nested values over the limit", values)
		}
	})
}

// TestBodyParserJSONStrictAsJSONDecode: json_decode fails on a body of
// white space and on invalid UTF-8, and BodyParserMiddleware answers
// those with 400; encoding/json would read the second with U+FFFD in
// place of the bad bytes, so a client could smuggle bytes the
// application never sees. Only an empty body is an empty map.
func TestBodyParserJSONStrictAsJSONDecode(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	for _, body := range []string{" ", "\n\t ", "{\"a\":\"\xff\"}", "\"\xc3\x28\""} {
		_, err := parseBody(t, m, http.MethodPost, "application/json", body)
		var he *cakehttp.HTTPError
		if !errors.As(err, &he) || he.Code != http.StatusBadRequest {
			t.Errorf("body %q: err = %v, want a 400", body, err)
		}
	}
	got, err := parseBody(t, m, http.MethodPost, "application/json", "")
	if err != nil || len(got) != 0 {
		t.Errorf("empty body: %v, %v; want an empty map", got, err)
	}
}
