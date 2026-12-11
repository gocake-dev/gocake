package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func requestWithHeader(name, value string) *cakehttp.ServerRequest {
	r := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	if name != "" {
		r.Header.Set(name, value)
	}
	return cakehttp.NewServerRequest(r)
}

// Ports: Http/ContentTypeNegotiationTest::testPreferredTypeNoAccept, Http/ContentTypeNegotiationTest::testPreferredTypeFirefoxHtml, Http/ContentTypeNegotiationTest::testPreferredTypeFirstMatch, Http/ContentTypeNegotiationTest::testPreferredTypeQualValue, Http/ContentTypeNegotiationTest::testPreferredTypeSimple
//
// The controller picks a JSON or an HTML view by the type the client
// prefers among those it can render; a browser's Accept must keep HTML.
func TestPreferredType(t *testing.T) {
	if got := cakehttp.PreferredType(requestWithHeader("", "")); got != "" {
		t.Errorf("no Accept: %q", got)
	}
	if got := cakehttp.PreferredType(requestWithHeader("Accept", "")); got != "" {
		t.Errorf("empty Accept: %q", got)
	}
	firefox := requestWithHeader("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	for _, tc := range []struct {
		choices []string
		want    string
	}{
		{nil, "text/html"},
		{[]string{"text/html", "application/xml"}, "text/html"},
		{[]string{"application/xml"}, "application/xml"},
		{[]string{"application/json"}, ""},
	} {
		if got := cakehttp.PreferredType(firefox, tc.choices...); got != tc.want {
			t.Errorf("firefox, %v: %q, want %q", tc.choices, got, tc.want)
		}
	}
	for header, want := range map[string]string{
		"application/json":                        "application/json",
		"application/json,application/xml":        "application/json",
		"text/plain;q=0.8,application/json;q=0.9": "application/json",
		"text/xml,application/xml,application/xhtml+xml,text/html;q=0.9,text/plain;q=0.8,image/png,*/*;q=0.5": "text/xml",
	} {
		if got := cakehttp.PreferredType(requestWithHeader("Accept", header)); got != want {
			t.Errorf("%q: %q, want %q", header, got, want)
		}
	}
	jsonOnly := requestWithHeader("Accept", "application/json")
	if got := cakehttp.PreferredType(jsonOnly, "text/html"); got != "" {
		t.Errorf("no common type: %q", got)
	}
	if got := cakehttp.PreferredType(jsonOnly, "text/html", "application/json"); got != "application/json" {
		t.Errorf("common type: %q", got)
	}
}

// Ports: Http/ContentTypeNegotiationTest::testParseAccept, Http/ContentTypeNegotiationTest::testParseAcceptLanguage
//
// Groups come best quality first and keep the header's order inside a
// quality, which decides ties between types the client likes equally.
func TestParseAcceptHeaders(t *testing.T) {
	got := cakehttp.ParseAcceptHeader(requestWithHeader("Accept", "application/json;q=0.5,application/xml;q=0.6,application/pdf;q=0.3"))
	want := []cakehttp.AcceptGroup{
		{Quality: "0.6", Values: []string{"application/xml"}},
		{Quality: "0.5", Values: []string{"application/json"}},
		{Quality: "0.3", Values: []string{"application/pdf"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	got = cakehttp.ParseAcceptHeader(requestWithHeader("Accept", "application/pdf;q=0.3,application/json;q=0.5,application/xml;q=0.5"))
	want = []cakehttp.AcceptGroup{
		{Quality: "0.5", Values: []string{"application/json", "application/xml"}},
		{Quality: "0.3", Values: []string{"application/pdf"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sorting: got %v, want %v", got, want)
	}

	if got := cakehttp.ParseAcceptLanguageHeader(requestWithHeader("Accept-Language", "")); len(got) != 0 {
		t.Errorf("empty Accept-Language: %v", got)
	}
	got = cakehttp.ParseAcceptLanguageHeader(requestWithHeader("Accept-Language", "es_mx,en_ca"))
	if !reflect.DeepEqual(got, []cakehttp.AcceptGroup{{Quality: "1.0", Values: []string{"es_mx", "en_ca"}}}) {
		t.Errorf("got %v", got)
	}
	got = cakehttp.ParseAcceptLanguageHeader(requestWithHeader("Accept-Language", "en-US,en;q=0.8,pt-BR;q=0.6,pt;q=0.4"))
	want = []cakehttp.AcceptGroup{
		{Quality: "1.0", Values: []string{"en-US"}},
		{Quality: "0.8", Values: []string{"en"}},
		{Quality: "0.6", Values: []string{"pt-BR"}},
		{Quality: "0.4", Values: []string{"pt"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A refused type (q=0) is never preferred, and a malformed header gives
// groups, not a panic.
func TestParseAcceptRefusedAndMalformed(t *testing.T) {
	if got := cakehttp.PreferredType(requestWithHeader("Accept", "application/json;q=0"), "application/json"); got != "" {
		t.Errorf("refused type chosen: %q", got)
	}
	for _, h := range []string{",,,", ";;;", "q=", ";q=", "a;q=x,b;q=0.5,c;q=", "0"} {
		_ = cakehttp.ParseAccept(h)
	}
}

// Ports: Http/ContentTypeNegotiationTest::testAcceptLanguage, Http/ContentTypeNegotiationTest::testAcceptedLanguage
//
// Language codes are compared lower-cased with "-"; the caller's code is
// lower-cased but not normalized.
func TestAcceptedLanguages(t *testing.T) {
	r := requestWithHeader("Accept-Language", "en_US,en_CA")
	if cakehttp.AcceptLanguage(r, "es-mx") || !cakehttp.AcceptLanguage(r, "en-ca") || !cakehttp.AcceptLanguage(r, "en-CA") || cakehttp.AcceptLanguage(r, "en_CA") {
		t.Error("AcceptLanguage results differ from CakePHP's")
	}
	got := cakehttp.AcceptedLanguages(requestWithHeader("Accept-Language", "pt-BR;q=0.6,en_US,en_CA;q=0.8"))
	if !slices.Equal(got, []string{"en-us", "en-ca", "pt-br"}) {
		t.Errorf("AcceptedLanguages = %v", got)
	}
}

// Ports: Http/ResponseTest::testGetType, Http/ResponseTest::testWithTypeAlias, Http/ResponseTest::testWithTypeFull, Http/ResponseTest::testWithTypeInvalidType
//
// A view sets the response's type by alias ("json"); an unknown alias is
// an error, not a broken header.
func TestResponseSetType(t *testing.T) {
	r := cakehttp.NewResponse()
	if r.Type() != "text/html" || r.Header().Get("Content-Type") != "text/html; charset=UTF-8" {
		t.Fatalf("default type %q", r.Header().Get("Content-Type"))
	}
	for _, tc := range []struct{ in, header, typ string }{
		{"pdf", "application/pdf", "application/pdf"},
		{"custom/stuff", "custom/stuff", "custom/stuff"},
		{"json", "application/json", "application/json"},
		{"application/json", "application/json", "application/json"},
		{"text/html; charset=UTF-8", "text/html; charset=UTF-8", "text/html"},
		{"mp3", "audio/mpeg", "audio/mpeg"},
		{"js", "application/javascript; charset=UTF-8", "application/javascript"},
		{"xml", "application/xml; charset=UTF-8", "application/xml"},
		{"txt", "text/plain; charset=UTF-8", "text/plain"},
	} {
		r := cakehttp.NewResponse()
		if err := r.SetType(tc.in); err != nil {
			t.Fatalf("SetType(%q): %v", tc.in, err)
		}
		if got := r.Header().Get("Content-Type"); got != tc.header || r.Type() != tc.typ {
			t.Errorf("SetType(%q): header %q, Type %q", tc.in, got, r.Type())
		}
	}
	err := cakehttp.NewResponse().SetType("beans")
	if !errors.Is(err, cakehttp.ErrInvalidContentType) || err.Error() != "invalid content type: `beans` is an invalid content type" {
		t.Errorf("SetType(beans) = %v", err)
	}
	nc := cakehttp.NewResponse().SetStatus(http.StatusNotModified)
	if err := nc.SetType("pdf"); err != nil || nc.Type() != "" {
		t.Errorf("304: %v, type %q", err, nc.Type())
	}
}
