package view_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/view"
)

func renderJSON(t *testing.T, vars map[string]any, options map[string]any, set *view.Templates, req *cakehttp.ServerRequest) (*view.View, string, error) {
	t.Helper()
	b := view.NewBuilder().SetVars(vars, false).SetClass(view.JSONView)
	for k, v := range options {
		b.SetOption(k, v)
	}
	v := b.Build(set, req)
	out, err := v.Render(context.Background())
	return v, out, err
}

// Ports: View/JsonViewTest::testRenderWithoutView
//
// What `serialize` names is all an API client sees: a missing name is
// left out (or null), aliases rename keys, list order is kept, and strings
// are escaped so the JSON is safe inside HTML unless jsonOptions say
// otherwise. Go differs on NaN and infinities: they are a serialization
// failure, where PHP's partial output writes 0 (specs/view.md).
func TestJSONViewRenderWithoutView(t *testing.T) {
	list := map[string]any{"no": "nope", "user": "fake", "list": []string{"item1", "item2"}}
	escape := `<tag> 'quote' "double-quote" &`
	page := paging.NewPaginatedResultSet([]string{"a", "b", "c"}, paging.Params{})
	for _, tc := range []struct {
		name      string
		vars      map[string]any
		serialize any
		flags     any
		want      string
	}{
		{"string", map[string]any{"data": map[string]any{"user": "fake", "list": []string{"item1", "item2"}}}, "data", nil, `{"list":["item1","item2"],"user":"fake"}`},
		{"string missing", map[string]any{"data": 1}, "no_key", nil, `null`},
		{"list", list, []string{"no", "user"}, nil, `{"no":"nope","user":"fake"}`},
		{"paginated", map[string]any{"users": page}, []string{"users"}, nil, `{"users":["a","b","c"]}`},
		{"empty list", list, []string{}, nil, `null`},
		{"list with missing", list, []string{"no", "user", "no_key"}, nil, `{"no":"nope","user":"fake"}`},
		{"list only missing", list, []string{"no_key"}, nil, `null`},
		{"true", list, true, view.JSONHexQuot, `{"list":["item1","item2"],"no":"nope","user":"fake"}`},
		{"true single", map[string]any{"no": "nope"}, true, nil, `{"no":"nope"}`},
		{"empty string", list, "", nil, `null`},
		{"alias", map[string]any{"original_name": "my epic name", "user": "fake"}, [][2]string{{"new_name", "original_name"}, {"user", "user"}}, nil, `{"new_name":"my epic name","user":"fake"}`},
		{"null value", map[string]any{"null": nil}, []string{"null"}, nil, `{"null":null}`},
		{"false", map[string]any{"false": false}, "false", nil, `false`},
		{"true value", map[string]any{"true": true}, "true", nil, `true`},
		{"empty value", map[string]any{"empty": ""}, "empty", nil, `""`},
		{"zero", map[string]any{"zero": 0}, "zero", nil, `0`},
		{"rfc4627", map[string]any{"s": escape}, "s", nil, `"\u003Ctag\u003E \u0027quote\u0027 \u0022double-quote\u0022 \u0026"`},
		{"no escaping", map[string]any{"s": escape}, "s", false, `"<tag> 'quote' \"double-quote\" &"`},
		{"some escaping", map[string]any{"s": escape}, "s", view.JSONHexTag | view.JSONHexApos, `"\u003Ctag\u003E \u0027quote\u0027 \"double-quote\" &"`},
	} {
		opts := map[string]any{"serialize": tc.serialize}
		if tc.flags != nil {
			opts["jsonOptions"] = tc.flags
		}
		v, out, err := renderJSON(t, tc.vars, opts, nil, nil)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if out != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, out, tc.want)
		}
		if v.ContentType() != "application/json" {
			t.Errorf("%s: ContentType = %q", tc.name, v.ContentType())
		}
	}
	for _, f := range []float64{math.NaN(), math.Inf(1)} {
		if _, _, err := renderJSON(t, map[string]any{"value": f}, map[string]any{"serialize": true}, nil, nil); !errors.Is(err, view.ErrSerializationFailure) {
			t.Errorf("%v: err = %v, want ErrSerializationFailure", f, err)
		}
	}
}

// Ports: View/JsonViewTest::testSerializationFailureException
//
// Data that cannot be encoded is an error, never a half-written body.
func TestJSONViewSerializationFailure(t *testing.T) {
	_, _, err := renderJSON(t, map[string]any{"data": make(chan int)}, map[string]any{"serialize": "data", "jsonOptions": false}, nil, nil)
	if !errors.Is(err, view.ErrSerializationFailure) || err.Error()[:len("serialization of view data failed")] != "serialization of view data failed" {
		t.Errorf("err = %v", err)
	}
}

// Ports: View/JsonViewTest::testRenderSerializeNoHelpers
//
// Serialized output renders no template, so no helper is made.
func TestJSONViewSerializeMakesNoHelpers(t *testing.T) {
	made := 0
	set := view.NewTemplates(fstest.MapFS{}, false)
	set.AddHelper("counting", func(*view.View) any { made++; return nil })
	_, out, err := renderJSON(t, map[string]any{"tags": []string{"cakephp", "framework"}}, map[string]any{"serialize": "tags"}, set, nil)
	if err != nil || out != `["cakephp","framework"]` || made != 0 {
		t.Errorf("out %s, err %v, helpers made %d", out, err, made)
	}
}

// Ports: View/JsonViewTest::testJsonpResponse
//
// With jsonp on, a callback in the query wraps the JSON and makes it
// JavaScript. gocake hardens CakePHP's h(callback): the body starts with
// a comment, and a callback that is not a name path is a 400 rather than
// script the page's origin serves (specs/view.md).
func TestJSONViewJSONP(t *testing.T) {
	data := map[string]any{"data": map[string]any{"user": "fake"}}
	req := func(target string) *cakehttp.ServerRequest {
		return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, target, nil))
	}
	v, out, err := renderJSON(t, data, map[string]any{"serialize": "data", "jsonp": true}, nil, req("/"))
	if err != nil || out != `{"user":"fake"}` || v.ContentType() != "application/json" {
		t.Errorf("no callback: %s %q %v", out, v.ContentType(), err)
	}
	v, out, err = renderJSON(t, data, map[string]any{"serialize": "data", "jsonp": true}, nil, req("/?callback=jfunc"))
	if err != nil || out != `/**/jfunc({"user":"fake"})` || v.ContentType() != "application/javascript" {
		t.Errorf("callback: %s %q %v", out, v.ContentType(), err)
	}
	_, out, err = renderJSON(t, data, map[string]any{"serialize": "data", "jsonp": "jsonCallback"}, nil, req("/?jsonCallback=jfunc&callback=other"))
	if err != nil || out != `/**/jfunc({"user":"fake"})` {
		t.Errorf("named parameter: %s %v", out, err)
	}
	_, out, err = renderJSON(t, data, map[string]any{"serialize": "data", "jsonp": true}, nil, req("/?callback=jQuery.cb_1$"))
	if err != nil || out != `/**/jQuery.cb_1$({"user":"fake"})` {
		t.Errorf("dotted callback: %s %v", out, err)
	}
	for _, bad := range []string{"%3Cscript%3E", "alert(1)//", "1abc", "a%0Ab", "a-b"} {
		_, out, err = renderJSON(t, data, map[string]any{"serialize": "data", "jsonp": true}, nil, req("/?callback="+bad))
		if cakehttp.ErrorStatus(err) != http.StatusBadRequest || out != "" {
			t.Errorf("callback %s: %q %v, want a 400", bad, out, err)
		}
	}
}

// Ports: View/JsonViewTest::testRenderWithView
//
// Without serialize the view renders <path>/json/<template> with no
// layout, and in debug mode serialized output is indented.
func TestJSONViewRenderWithView(t *testing.T) {
	set := view.NewTemplates(fstest.MapFS{
		"layout/default.html":   {Data: []byte(`LAYOUT {{fetch "content"}}`)},
		"Posts/json/index.html": {Data: []byte(`{"user":"{{.user}}","list":["item1","item2"],"paging":null}`)},
	}, false)
	b := view.NewBuilder().SetVar("user", "fake").SetTemplatePath("Posts").SetTemplate("index").SetClass(view.JSONView)
	v := b.Build(set, nil)
	out, err := v.Render(context.Background())
	if err != nil || out != `{"user":"fake","list":["item1","item2"],"paging":null}` || v.ContentType() != "application/json" {
		t.Errorf("out %s, type %q, err %v", out, v.ContentType(), err)
	}

	debug := view.NewTemplates(fstest.MapFS{}, true)
	_, out, err = renderJSON(t, map[string]any{"a": []int{1}}, map[string]any{"serialize": []string{"a"}}, debug, nil)
	if want := "{\n    \"a\": [\n        1\n    ]\n}"; err != nil || out != want {
		t.Errorf("debug: %q, want %q (%v)", out, want, err)
	}
}
