package requesttest

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestTypedDataHelpersFormAndJSON(t *testing.T) {
	// 1. application/x-www-form-urlencoded body
	form := url.Values{
		"name":       {"Alice"},
		"qty":        {"42"},
		"bad_int":    {"abc"},
		"flag_1":     {"1"},
		"flag_true":  {"TRUE"},
		"flag_on":    {"on"},
		"flag_yes":   {"Yes"},
		"flag_0":     {"0"},
		"flag_false": {"false"},
		"single_id":  {"7"},
		"tag_ids[]":  {"1", "2", " ", "bad", "5"},
	}
	hreq := httptest.NewRequest(http.MethodPost, "/tickets", strings.NewReader(form.Encode()))
	hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}

	if got := req.DataString("name"); got != "Alice" {
		t.Errorf("form DataString(name) = %q, want Alice", got)
	}
	if got := req.DataString("missing"); got != "" {
		t.Errorf("form DataString(missing) = %q, want empty", got)
	}
	if got := req.DataString("tag_ids"); got != "" {
		t.Errorf("form DataString(slice) = %q, want empty", got)
	}
	if n, ok := req.DataInt("qty"); !ok || n != 42 {
		t.Errorf("form DataInt(qty) = (%d, %v), want (42, true)", n, ok)
	}
	if _, ok := req.DataInt("bad_int"); ok {
		t.Errorf("form DataInt(bad_int) unexpectedly succeeded")
	}
	if _, ok := req.DataInt("missing"); ok {
		t.Errorf("form DataInt(missing) unexpectedly succeeded")
	}
	for _, k := range []string{"flag_1", "flag_true", "flag_on", "flag_yes"} {
		if !req.DataBool(k) {
			t.Errorf("form DataBool(%s) = false, want true", k)
		}
	}
	for _, k := range []string{"flag_0", "flag_false", "missing"} {
		if req.DataBool(k) {
			t.Errorf("form DataBool(%s) = true, want false", k)
		}
	}
	if got := req.DataIntSlice("single_id"); !slices.Equal(got, []int{7}) {
		t.Errorf("form DataIntSlice(single_id) = %v, want [7]", got)
	}
	if got := req.DataIntSlice("tag_ids"); !slices.Equal(got, []int{1, 2, 5}) {
		t.Errorf("form DataIntSlice(tag_ids) = %v, want [1 2 5]", got)
	}

	// 2. application/json body (parsed through BodyParserMiddleware)
	jsonBody := `{
		"name": "Bob",
		"count": 99,
		"float_int": 12.0,
		"float_frac": 12.5,
		"is_internal": true,
		"is_public": false,
		"num_bool_true": 1,
		"num_bool_false": 0,
		"tag_ids": [10, "20", 30.0, "skip", 40],
		"nested": {"priority": 3}
	}`
	jhreq := httptest.NewRequest(http.MethodPost, "/api/v1/tickets", strings.NewReader(jsonBody))
	jhreq.Header.Set("Content-Type", "application/json")
	jreq, err := cakehttp.ReadServerRequest(jhreq, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	bp := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	var parsed *cakehttp.ServerRequest
	_, err = bp.Process(jreq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		parsed = r
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	if got := parsed.DataString("name"); got != "Bob" {
		t.Errorf("json DataString(name) = %q, want Bob", got)
	}
	if got := parsed.DataString("count"); got != "99" {
		t.Errorf("json DataString(count) = %q, want 99", got)
	}
	if got := parsed.DataString("is_internal"); got != "true" {
		t.Errorf("json DataString(is_internal) = %q, want true", got)
	}
	if n, ok := parsed.DataInt("count"); !ok || n != 99 {
		t.Errorf("json DataInt(count) = (%d, %v), want (99, true)", n, ok)
	}
	if n, ok := parsed.DataInt("float_int"); !ok || n != 12 {
		t.Errorf("json DataInt(float_int) = (%d, %v), want (12, true)", n, ok)
	}
	if _, ok := parsed.DataInt("float_frac"); ok {
		t.Errorf("json DataInt(float_frac) unexpectedly succeeded for 12.5")
	}
	if n, ok := parsed.DataInt("nested.priority"); !ok || n != 3 {
		t.Errorf("json DataInt(nested.priority) = (%d, %v), want (3, true)", n, ok)
	}
	if !parsed.DataBool("is_internal") || parsed.DataBool("is_public") {
		t.Errorf("json DataBool failed for bools")
	}
	if !parsed.DataBool("num_bool_true") || parsed.DataBool("num_bool_false") {
		t.Errorf("json DataBool failed for numeric 1/0")
	}
	if got := parsed.DataIntSlice("tag_ids"); !slices.Equal(got, []int{10, 20, 30, 40}) {
		t.Errorf("json DataIntSlice(tag_ids) = %v, want [10 20 30 40]", got)
	}

	// 3. Direct json.Number, int64, float64, []string, []int values in ParsedBody
	direct := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", nil)).
		WithParsedBody(map[string]any{
			"num":      json.Number("123"),
			"num_bool": json.Number("1"),
			"i64":      int64(77),
			"f64":      float64(88),
			"strs":     []string{"3", "4"},
			"ints":     []int{5, 6},
		})
	if got := direct.DataString("num"); got != "123" {
		t.Errorf("direct DataString(num) = %q, want 123", got)
	}
	if n, ok := direct.DataInt("num"); !ok || n != 123 {
		t.Errorf("direct DataInt(num) = (%d, %v), want (123, true)", n, ok)
	}
	if !direct.DataBool("num_bool") {
		t.Errorf("direct DataBool(num_bool) = false, want true")
	}
	if n, ok := direct.DataInt("i64"); !ok || n != 77 {
		t.Errorf("direct DataInt(i64) = (%d, %v), want (77, true)", n, ok)
	}
	if n, ok := direct.DataInt("f64"); !ok || n != 88 {
		t.Errorf("direct DataInt(f64) = (%d, %v), want (88, true)", n, ok)
	}
	if got := direct.DataIntSlice("strs"); !slices.Equal(got, []int{3, 4}) {
		t.Errorf("direct DataIntSlice(strs) = %v, want [3 4]", got)
	}
	if got := direct.DataIntSlice("ints"); !slices.Equal(got, []int{5, 6}) {
		t.Errorf("direct DataIntSlice(ints) = %v, want [5 6]", got)
	}
}

func TestParamInt(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets/42/comments", nil)).
		WithParam("ticket_id", "42").
		WithParam("bad", "xyz").
		WithParam("num", 9)

	if n, err := req.ParamInt("ticket_id"); err != nil || n != 42 {
		t.Fatalf("ParamInt(ticket_id) = (%d, %v), want (42, nil)", n, err)
	}
	if n, err := req.ParamInt("num"); err != nil || n != 9 {
		t.Fatalf("ParamInt(num) = (%d, %v), want (9, nil)", n, err)
	}
	var he *cakehttp.HTTPError
	if _, err := req.ParamInt("bad"); !errors.As(err, &he) || he.StatusCode() != http.StatusBadRequest {
		t.Fatalf("ParamInt(bad) err = %v, want 400 HTTPError", err)
	}
	if _, err := req.ParamInt("missing"); !errors.As(err, &he) || he.StatusCode() != http.StatusBadRequest {
		t.Fatalf("ParamInt(missing) err = %v, want 400 HTTPError", err)
	}
}
