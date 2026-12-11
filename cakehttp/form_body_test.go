package cakehttp_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// TestParseForm checks PHP's rules for form field names, which forms
// built by FormHelper rely on (tags[_ids][] for associations, Model.field
// names).
func TestParseForm(t *testing.T) {
	tests := []struct {
		in   string
		want map[string]any
	}{
		{"a=1&b=2", map[string]any{"a": "1", "b": "2"}},
		{"a=1&a=2", map[string]any{"a": "2"}},
		{"a+b=x%20y&c.d=%2B", map[string]any{"a_b": "x y", "c_d": "+"}},
		{"a[]=1&a[]=2", map[string]any{"a": []any{"1", "2"}}},
		{"a[b][c]=1&a[b][d]=2", map[string]any{"a": map[string]any{"b": map[string]any{"c": "1", "d": "2"}}}},
		{"tags[_ids][]=3&tags[_ids][]=5", map[string]any{"tags": map[string]any{"_ids": []any{"3", "5"}}}},
		{"a[5]=x&a[]=y", map[string]any{"a": map[string]any{"5": "x", "6": "y"}}},
		{"a[05]=x&a[]=y", map[string]any{"a": map[string]any{"05": "x", "0": "y"}}},
		{"a[b=1", map[string]any{"a_b": "1"}},
		{"a[b]c=1", map[string]any{"a": map[string]any{"b": "1"}}},
		{"a=1&a[x]=2", map[string]any{"a": map[string]any{"x": "2"}}},
		{"=1&[x]=2&%20=3&flag", map[string]any{"flag": ""}},
		{"n%00ame=v%00", map[string]any{"n": "v\x00"}},
		{"bad=%zz%4", map[string]any{"bad": "%zz%4"}},
		{"", map[string]any{}},
	}
	for _, tt := range tests {
		got := cakehttp.ParseForm(tt.in, cakehttp.FormLimits{})
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseForm(%q) = %#v, want %#v", tt.in, got, tt.want)
		}
	}
}

// TestParseFormLimits: hostile bodies cannot make the parser build deep
// or wide structures, as PHP's max_input_nesting_level and max_input_vars
// stop them.
func TestParseFormLimits(t *testing.T) {
	deep := "a" + strings.Repeat("[x]", 65) + "=1"
	got := cakehttp.ParseForm("a[k]=keep&"+deep+"&b=2", cakehttp.FormLimits{})
	if !reflect.DeepEqual(got, map[string]any{"b": "2"}) {
		t.Errorf("too deep: %#v", got)
	}
	ok := "a" + strings.Repeat("[x]", 64) + "=1"
	if got := cakehttp.ParseForm(ok, cakehttp.FormLimits{}); got["a"] == nil {
		t.Error("64 levels are allowed")
	}

	var b strings.Builder
	for i := range 1500 {
		b.WriteString("f" + strconv.Itoa(i) + "=1&")
	}
	if got := cakehttp.ParseForm(b.String(), cakehttp.FormLimits{}); len(got) != cakehttp.DefaultMaxInputVars {
		t.Errorf("%d fields, want %d", len(got), cakehttp.DefaultMaxInputVars)
	}
	if got := cakehttp.ParseForm(b.String(), cakehttp.FormLimits{MaxInputVars: 10}); len(got) != 10 {
		t.Errorf("%d fields, want 10", len(got))
	}
}

func formRequest(t *testing.T, method, body string, headers map[string]string) *cakehttp.ServerRequest {
	t.Helper()
	r := httptest.NewRequest(method, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// Ports: Http/ServerRequestFactoryTest::testFormUrlEncodedBodyParsing
// PUT, PATCH and DELETE forms are parsed like POST, so edit forms work.
func TestReadServerRequestFormBody(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		req := formRequest(t, method, "Article[title]=Testing&action=update", nil)
		want := map[string]any{"Article": map[string]any{"title": "Testing"}, "action": "update"}
		if got := req.ParsedBody(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v", method, got)
		}
	}
	if got := formRequest(t, "GET", "a=1", nil).ParsedBody(); len(got) != 0 {
		t.Errorf("GET body parsed: %v", got)
	}
}

// Ports: Http/ServerRequestFactoryTest::testMethodOverrides, Http/ServerRequestFactoryTest::testGetServerParams
// HTML forms can only GET or POST; `_method` and the override header let
// them reach PUT and DELETE actions, and the original method is kept.
// Deviation (specs/http.md): the override is upper-cased, so `delete` is
// DELETE, which the CSRF middleware checks; CakePHP keeps it as sent.
func TestReadServerRequestMethodOverride(t *testing.T) {
	req := formRequest(t, "POST", "_method=delete&a=1", nil)
	if req.Method() != http.MethodDelete || req.OriginalMethod() != http.MethodPost || req.Data("_method") != nil {
		t.Errorf("method %s, original %s, body %v", req.Method(), req.OriginalMethod(), req.ParsedBody())
	}
	req = formRequest(t, "POST", "a=1", map[string]string{"X-Http-Method-Override": "PUT"})
	if req.Method() != http.MethodPut || req.DataString("a") != "1" {
		t.Errorf("header override: %s %v", req.Method(), req.ParsedBody())
	}
	req = formRequest(t, "POST", "_method=PUT", nil)
	if req.OriginalMethod() != http.MethodPost {
		t.Errorf("original method %s", req.OriginalMethod())
	}
}

// Ports: Http/ServerRequestFactoryTest::testMethodOverrideEmptyParsedBody
// Overriding to a method without a body drops the body.
func TestReadServerRequestOverrideEmptiesBody(t *testing.T) {
	for _, req := range []*cakehttp.ServerRequest{
		formRequest(t, "POST", "_method=GET&foo=bar", nil),
		formRequest(t, "POST", "foo=bar", map[string]string{"X-Http-Method-Override": "GET"}),
	} {
		if req.Method() != http.MethodGet || len(req.ParsedBody()) != 0 {
			t.Errorf("%s %v", req.Method(), req.ParsedBody())
		}
	}
}

// Ports: Http/ServerRequestTest::testGetData, Http/ServerRequestTest::testGetParsedBody, Http/ServerRequestTest::testWithParsedBody, Http/ServerRequestTest::testWithoutData
// Controllers read form fields by dotted path; requests stay immutable.
func TestServerRequestData(t *testing.T) {
	req := formRequest(t, "POST", "Model[field]=value&Model[list][]=a&title=t", nil)
	if req.Data("Model.field") != "value" || req.Data("Model.list.0") != "a" || req.Data("title") != "t" {
		t.Errorf("Data: %v", req.ParsedBody())
	}
	if req.Data("Model.missing") != nil || req.Data("title.x") != nil || req.Data("Model.list.1") != nil {
		t.Error("missing paths should be nil")
	}
	if len(req.Data("").(map[string]any)) != 2 {
		t.Error("Data(\"\") is the whole body")
	}
	if got := formRequest(t, "GET", "", nil).ParsedBody(); got == nil || len(got) != 0 {
		t.Errorf("no body: %#v", got)
	}
	changed := req.WithParsedBody(map[string]any{"x": "y"})
	if changed.DataString("x") != "y" || req.Data("x") != nil {
		t.Error("WithParsedBody must copy")
	}
	without := req.WithoutData("title")
	if without.Data("title") != nil || req.Data("title") != "t" {
		t.Error("WithoutData must copy")
	}
}

// FuzzFormBody: parsing a form body or query string never panics, never
// exceeds the field limit, and only produces strings, lists and maps.
func FuzzFormBody(f *testing.F) {
	for _, seed := range []string{
		"a=1&b=2", "a[]=1&a[]=2", "a[b][c]=d", "a[b=1", "a[b]c=1", "%zz=%", "a[5]=x&a[]=y",
		"=&&==", "a" + strings.Repeat("[", 70) + "=1", "a" + strings.Repeat("[x]", 70) + "=1",
		"_method=DELETE&_csrfToken=x", "a=1&a[x]=2&a[]=3",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		limits := cakehttp.FormLimits{MaxInputVars: 50, MaxNestingLevel: 8}
		got := cakehttp.ParseForm(s, limits)
		if len(got) > limits.MaxInputVars {
			t.Fatalf("%d top-level fields over the limit", len(got))
		}
		var check func(v any, depth int)
		check = func(v any, depth int) {
			if depth > limits.MaxNestingLevel+1 {
				t.Fatalf("nested %d deep", depth)
			}
			switch v := v.(type) {
			case string:
			case []any:
				for _, e := range v {
					check(e, depth+1)
				}
			case map[string]any:
				for _, e := range v {
					check(e, depth+1)
				}
			default:
				t.Fatalf("unexpected %T", v)
			}
		}
		check(got, 0)
	})
}
