package acceptance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The depot is the second application: a small inventory with a JSON API on
// resource routes under /api, scaffolded HTML pages and console commands. Its
// model uses all four association types:
//
//	Suppliers hasMany Products            Products belongsTo Suppliers
//	Products hasOne ProductDetails        Products hasMany StockMovements
//	Products belongsToMany Categories     (join table categories_products)
//
// Categories has columns named "group" and "order", which are reserved words
// in all three databases, so nothing works unless identifiers are quoted.

type obj = map[string]any

var apiClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type apiResponse struct {
	t      *testing.T
	what   string
	status int
	header http.Header
	raw    string
	data   obj
}

// api sends a JSON request. body may be nil, a string (sent as is) or
// anything json.Marshal accepts.
func api(t *testing.T, method, path string, body any) *apiResponse {
	t.Helper()
	var reader io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(v)
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, baseURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := apiClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v\n--- last server output ---\n%s", method, path, err, lastLines(serverLog.String(), 30))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	r := &apiResponse{t: t, what: method + " " + path, status: resp.StatusCode, header: resp.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &r.data)
	return r
}

func (r *apiResponse) fail(format string, args ...any) {
	r.t.Helper()
	r.t.Fatalf("%s -> %d: %s\nbody: %s", r.what, r.status, fmt.Sprintf(format, args...), truncate(r.raw, 1500))
}

func (r *apiResponse) mustStatus(want int) *apiResponse {
	r.t.Helper()
	if r.status != want {
		r.fail("want status %d", want)
	}
	if want != http.StatusNoContent {
		if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			r.fail("want Content-Type application/json, got %q", ct)
		}
		if r.data == nil {
			r.fail("the body should be a JSON object")
		}
	}
	return r
}

// object returns the JSON object under key.
func (r *apiResponse) object(key string) obj {
	r.t.Helper()
	o, ok := r.data[key].(obj)
	if !ok {
		r.fail("the response should have an object under %q", key)
	}
	return o
}

// list returns the JSON array of objects under key.
func (r *apiResponse) list(key string) []obj {
	r.t.Helper()
	return objects(r.t, r.data, key, r.what)
}

func objects(t *testing.T, o obj, key, what string) []obj {
	t.Helper()
	items, ok := o[key].([]any)
	if !ok {
		t.Fatalf("%s: want an array under %q, got %T", what, key, o[key])
	}
	out := make([]obj, 0, len(items))
	for _, item := range items {
		m, ok := item.(obj)
		if !ok {
			t.Fatalf("%s: %q should hold objects, got %T", what, key, item)
		}
		out = append(out, m)
	}
	return out
}

// mustHaveError checks that a 422 names the field, CakePHP style:
// {"errors": {"field": {"rule": "message"}}}; path may be nested ("a.b").
func (r *apiResponse) mustHaveError(path string) *apiResponse {
	r.t.Helper()
	r.mustStatus(http.StatusUnprocessableEntity)
	var cur any = r.object("errors")
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(obj)
		if !ok || m[part] == nil {
			r.fail("want a validation error for %q", path)
		}
		cur = m[part]
	}
	if m, ok := cur.(obj); !ok || len(m) == 0 {
		r.fail("the error for %q should map rule names to messages", path)
	}
	return r
}

func idOf(t *testing.T, o obj) string {
	t.Helper()
	n, ok := o["id"].(float64)
	if !ok || n < 1 {
		t.Fatalf("want a positive numeric id, got %v in %v", o["id"], o)
	}
	return fmt.Sprintf("%.0f", n)
}

func names(items []obj) []string {
	var out []string
	for _, item := range items {
		out = append(out, fmt.Sprint(item["name"]))
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func newSupplier(t *testing.T) (id, name string) {
	t.Helper()
	name = "Supplier " + uniq()
	r := api(t, "POST", "/api/suppliers", obj{"name": name, "email": uniq() + "@example.com"}).mustStatus(201)
	return idOf(t, r.object("supplier")), name
}

func newCategory(t *testing.T) (id, name string) {
	t.Helper()
	name = "Category " + uniq()
	r := api(t, "POST", "/api/categories", obj{"name": name, "group": "tools", "order": 1}).mustStatus(201)
	return idOf(t, r.object("category")), name
}

// newProduct creates a product with its detail record and categories in one
// request, which exercises saving hasOne and belongsToMany associations.
func newProduct(t *testing.T, supplierID string, categoryIDs ...string) (id, name, sku string) {
	t.Helper()
	name, sku = "Product "+uniq(), "SKU-"+uniq()
	body := obj{
		"name": name, "price": "9.50", "supplier_id": json.Number(supplierID),
		"product_detail": obj{"sku": sku, "weight": 250},
	}
	if len(categoryIDs) > 0 {
		ids := []json.Number{}
		for _, c := range categoryIDs {
			ids = append(ids, json.Number(c))
		}
		body["categories"] = obj{"_ids": ids}
	}
	r := api(t, "POST", "/api/products", body).mustStatus(201)
	return idOf(t, r.object("product")), name, sku
}

func TestApiCreateAndReadSupplier(t *testing.T) {
	name := "Supplier " + uniq()
	email := uniq() + "@example.com"
	created := api(t, "POST", "/api/suppliers", obj{"name": name, "email": email}).mustStatus(201).object("supplier")
	id := idOf(t, created)
	got := api(t, "GET", "/api/suppliers/"+id, nil).mustStatus(200).object("supplier")
	if got["name"] != name || got["email"] != email {
		t.Fatalf("read back %v, want name %q and email %q", got, name, email)
	}
	for _, field := range []string{"created", "modified"} {
		if s, _ := got[field].(string); s == "" {
			t.Fatalf("the Timestamp behavior should set %q, got %v", field, got[field])
		}
	}
}

func TestApiListSuppliers(t *testing.T) {
	_, a := newSupplier(t)
	_, b := newSupplier(t)
	got := names(api(t, "GET", "/api/suppliers?limit=100&sort=id&direction=desc", nil).mustStatus(200).list("suppliers"))
	if !contains(got, a) || !contains(got, b) {
		t.Fatalf("the newest suppliers should be listed, got %v", got)
	}
}

func TestApiUpdateSupplierWithPutAndPatch(t *testing.T) {
	id, _ := newSupplier(t)
	before := api(t, "GET", "/api/suppliers/"+id, nil).mustStatus(200).object("supplier")
	for _, method := range []string{"PUT", "PATCH"} {
		name := "Renamed " + uniq()
		got := api(t, method, "/api/suppliers/"+id, obj{"name": name}).mustStatus(200).object("supplier")
		if got["name"] != name {
			t.Fatalf("%s should rename the supplier, got %v", method, got)
		}
		if got["email"] != before["email"] {
			t.Fatalf("%s with only a name must keep the email, got %v", method, got)
		}
	}
}

func TestApiDeleteSupplier(t *testing.T) {
	id, _ := newSupplier(t)
	r := api(t, "DELETE", "/api/suppliers/"+id, nil).mustStatus(204)
	if r.raw != "" {
		r.fail("a 204 has no body")
	}
	api(t, "GET", "/api/suppliers/"+id, nil).mustStatus(404)
	api(t, "DELETE", "/api/suppliers/"+id, nil).mustStatus(404)
}

func TestApiMissingRecordIsJson404(t *testing.T) {
	for _, path := range []string{"/api/suppliers/99999999", "/api/products/99999999", "/api/nothing-here", "/api/products/99999999/movements"} {
		r := api(t, "GET", path, nil).mustStatus(404)
		if msg, _ := r.data["message"].(string); msg == "" {
			r.fail("a JSON error has a message")
		}
		if code, _ := r.data["code"].(float64); code != 404 {
			r.fail("a JSON error repeats the status in \"code\"")
		}
		for _, leak := range []string{"goroutine ", ".go:", "SELECT ", "panic"} {
			if strings.Contains(r.raw, leak) {
				r.fail("with DEBUG=false an error must not leak %q", leak)
			}
		}
	}
}

func TestApiNonNumericIdIs404(t *testing.T) {
	for _, path := range []string{"/api/suppliers/abc", "/api/suppliers/1%20OR%201=1", "/api/products/1;DROP", "/api/suppliers/-1"} {
		r := api(t, "GET", path, nil)
		if r.status != 404 && r.status != 400 {
			r.fail("want 404 or 400")
		}
	}
}

func TestApiValidationErrors(t *testing.T) {
	api(t, "POST", "/api/suppliers", obj{"name": "", "email": "a@example.com"}).mustHaveError("name")
	api(t, "POST", "/api/suppliers", obj{"email": "a@example.com"}).mustHaveError("name")
	api(t, "POST", "/api/suppliers", obj{"name": "x", "email": "not an email"}).mustHaveError("email")
	id, _ := newSupplier(t)
	api(t, "PUT", "/api/suppliers/"+id, obj{"name": ""}).mustHaveError("name")
	api(t, "POST", "/api/products", obj{"name": "x", "price": "abc", "supplier_id": json.Number(id)}).mustHaveError("price")
	api(t, "POST", "/api/products", obj{"name": "x", "price": "-1", "supplier_id": json.Number(id)}).mustHaveError("price")
}

// An existsIn rule: a product cannot point at a supplier that is not there.
func TestApiProductNeedsExistingSupplier(t *testing.T) {
	body := obj{"name": "Orphan " + uniq(), "price": "1.00", "supplier_id": 99999999}
	api(t, "POST", "/api/products", body).mustHaveError("supplier_id")
}

func TestApiMalformedJsonIs400(t *testing.T) {
	for _, body := range []string{"{", `{"name": }`, "\xff\xfe", strings.Repeat("[", 100000)} {
		r := api(t, "POST", "/api/suppliers", body)
		if r.status != 400 {
			r.fail("want 400 for a body that is not JSON")
		}
	}
	for _, body := range []string{"null", "[]", `"text"`, "7", `{"name": {"a": 1}}`, `{"name": ["x"]}`} {
		r := api(t, "POST", "/api/suppliers", body)
		if r.status != 400 && r.status != 422 {
			r.fail("want 400 or 422 for JSON of the wrong shape")
		}
	}
	mustBeAlive(t)
}

func TestApiOversizedBodyIsRefused(t *testing.T) {
	body := obj{"name": strings.Repeat("n", 2*maxBodyBytes), "email": "a@example.com"}
	r := api(t, "POST", "/api/suppliers", body)
	if r.status != http.StatusRequestEntityTooLarge {
		r.fail("want 413")
	}
	mustBeAlive(t)
}

// Fields the client may not set are ignored, not stored.
func TestApiMassAssignmentIsGuarded(t *testing.T) {
	got := api(t, "POST", "/api/suppliers", obj{
		"name": "Guarded " + uniq(), "email": uniq() + "@example.com",
		"id": 987654321, "created": "2001-01-01 00:00:00",
	}).mustStatus(201).object("supplier")
	if idOf(t, got) == "987654321" {
		t.Fatal("the client chose the primary key")
	}
	if s, _ := got["created"].(string); strings.HasPrefix(s, "2001") {
		t.Fatal("the client chose the created timestamp")
	}
}

// One request saves a product, its hasOne detail and its belongsToMany
// categories; reading it back contains all four associations.
func TestApiProductWithAllAssociations(t *testing.T) {
	supplierID, supplierName := newSupplier(t)
	c1, c1name := newCategory(t)
	c2, c2name := newCategory(t)
	id, name, sku := newProduct(t, supplierID, c1, c2)
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": 5, "note": "delivery"}).mustStatus(201)
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": -2, "note": "sale"}).mustStatus(201)

	r := api(t, "GET", "/api/products/"+id, nil).mustStatus(200)
	p := r.object("product")
	if p["name"] != name {
		r.fail("want product %q", name)
	}
	if s, ok := p["supplier"].(obj); !ok || s["name"] != supplierName {
		r.fail("belongsTo: want the supplier %q under \"supplier\"", supplierName)
	}
	if d, ok := p["product_detail"].(obj); !ok || d["sku"] != sku {
		r.fail("hasOne: want the detail with sku %q under \"product_detail\"", sku)
	}
	cats := names(objects(t, p, "categories", r.what))
	if len(cats) != 2 || !contains(cats, c1name) || !contains(cats, c2name) {
		r.fail("belongsToMany: want both categories, got %v", cats)
	}
	moves := objects(t, p, "stock_movements", r.what)
	if len(moves) != 2 {
		r.fail("hasMany: want 2 stock movements, got %d", len(moves))
	}
	if stock, _ := p["stock"].(float64); stock != 3 {
		r.fail("the virtual field \"stock\" should be the sum of the movements (3), got %v", p["stock"])
	}
}

// Nested contain: a supplier with its products and each product's categories.
func TestApiSupplierContainsProductsAndTheirCategories(t *testing.T) {
	supplierID, _ := newSupplier(t)
	c, cname := newCategory(t)
	_, p1, _ := newProduct(t, supplierID, c)
	_, p2, _ := newProduct(t, supplierID)
	r := api(t, "GET", "/api/suppliers/"+supplierID, nil).mustStatus(200)
	products := objects(t, r.object("supplier"), "products", r.what)
	if got := names(products); len(got) != 2 || !contains(got, p1) || !contains(got, p2) {
		r.fail("hasMany: want both products, got %v", got)
	}
	for _, p := range products {
		cats := names(objects(t, p, "categories", r.what))
		if p["name"] == p1 && (len(cats) != 1 || cats[0] != cname) {
			r.fail("nested contain: %q should carry its category, got %v", p1, cats)
		}
		if p["name"] == p2 && len(cats) != 0 {
			r.fail("nested contain: %q has no categories, got %v", p2, cats)
		}
	}
}

// Saving a product whose detail is invalid saves nothing: the save is atomic.
func TestApiInvalidAssociatedDataSavesNothing(t *testing.T) {
	supplierID, _ := newSupplier(t)
	name := "Half saved " + uniq()
	body := obj{"name": name, "price": "1.00", "supplier_id": json.Number(supplierID), "product_detail": obj{"sku": ""}}
	api(t, "POST", "/api/products", body).mustHaveError("product_detail.sku")
	if n := dbQuery(t, "SELECT COUNT(*) FROM products WHERE name = '"+name+"'"); n != "0" {
		t.Fatalf("the product row was saved although its detail was invalid (%s rows)", n)
	}
}

// An isUnique application rule on the hasOne record.
func TestApiSkuIsUnique(t *testing.T) {
	supplierID, _ := newSupplier(t)
	_, _, sku := newProduct(t, supplierID)
	body := obj{"name": "Twin " + uniq(), "price": "1.00", "supplier_id": json.Number(supplierID), "product_detail": obj{"sku": sku}}
	api(t, "POST", "/api/products", body).mustHaveError("product_detail.sku")
}

// belongsToMany with the replace strategy: the ids sent are the ids kept.
func TestApiReplaceCategories(t *testing.T) {
	supplierID, _ := newSupplier(t)
	c1, _ := newCategory(t)
	c2, c2name := newCategory(t)
	c3, c3name := newCategory(t)
	id, _, _ := newProduct(t, supplierID, c1, c2)
	api(t, "PATCH", "/api/products/"+id, obj{"categories": obj{"_ids": []json.Number{json.Number(c2), json.Number(c3)}}}).mustStatus(200)
	r := api(t, "GET", "/api/products/"+id, nil).mustStatus(200)
	got := names(objects(t, r.object("product"), "categories", r.what))
	if len(got) != 2 || !contains(got, c2name) || !contains(got, c3name) {
		r.fail("want exactly the categories sent, got %v", got)
	}
	if n := dbQuery(t, "SELECT COUNT(*) FROM categories_products WHERE product_id = "+id); n != "2" {
		t.Fatalf("the join table should hold 2 rows for the product, found %s", n)
	}
	if n := dbQuery(t, "SELECT COUNT(*) FROM categories WHERE id = "+c1); n != "1" {
		t.Fatal("unlinking a category must not delete the category")
	}
}

// Filtering through an association (matching / innerJoinWith).
func TestApiProductsByCategory(t *testing.T) {
	supplierID, _ := newSupplier(t)
	c, _ := newCategory(t)
	_, in1, _ := newProduct(t, supplierID, c)
	_, in2, _ := newProduct(t, supplierID, c)
	_, out, _ := newProduct(t, supplierID)
	got := names(api(t, "GET", "/api/products?category_id="+c, nil).mustStatus(200).list("products"))
	if len(got) != 2 || !contains(got, in1) || !contains(got, in2) || contains(got, out) {
		t.Fatalf("want exactly the two products in the category, got %v", got)
	}
}

func TestApiProductsArePaginatedAndSorted(t *testing.T) {
	supplierID, _ := newSupplier(t)
	c, _ := newCategory(t)
	prefix := "Sorted " + uniq() + " "
	for _, letter := range []string{"b", "d", "a", "c", "e"} {
		body := obj{"name": prefix + letter, "price": "1.00", "supplier_id": json.Number(supplierID),
			"product_detail": obj{"sku": "SKU-" + uniq()}, "categories": obj{"_ids": []json.Number{json.Number(c)}}}
		api(t, "POST", "/api/products", body).mustStatus(201)
	}
	base := "/api/products?category_id=" + c + "&sort=name&limit=2"
	page := func(query string) []string {
		return names(api(t, "GET", base+query, nil).mustStatus(200).list("products"))
	}
	want := func(got []string, letters ...string) {
		t.Helper()
		if len(got) != len(letters) {
			t.Fatalf("want %v, got %v", letters, got)
		}
		for i, letter := range letters {
			if got[i] != prefix+letter {
				t.Fatalf("want %v, got %v", letters, got)
			}
		}
	}
	want(page("&direction=asc"), "a", "b")
	want(page("&direction=asc&page=2"), "c", "d")
	want(page("&direction=asc&page=3"), "e")
	want(page("&direction=desc"), "e", "d")
	api(t, "GET", base+"&page=4", nil).mustStatus(404)
	// A sort field that is not a column is ignored, never sent to the database.
	api(t, "GET", "/api/products?sort=name%3BDROP%20TABLE%20products", nil).mustStatus(200)
	api(t, "GET", "/api/products?sort=nosuchcolumn", nil).mustStatus(200)
}

// The nested resource route /api/products/{product_id}/movements.
func TestApiNestedMovements(t *testing.T) {
	supplierID, _ := newSupplier(t)
	id, _, _ := newProduct(t, supplierID)
	other, _, _ := newProduct(t, supplierID)
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": 7, "note": "first"}).mustStatus(201)
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": 1}).mustStatus(201)
	api(t, "POST", "/api/products/"+other+"/movements", obj{"quantity": 100}).mustStatus(201)
	moves := api(t, "GET", "/api/products/"+id+"/movements", nil).mustStatus(200).list("movements")
	if len(moves) != 2 {
		t.Fatalf("want this product's 2 movements, got %d", len(moves))
	}
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": "many"}).mustHaveError("quantity")
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": 0}).mustHaveError("quantity")
	api(t, "POST", "/api/products/99999999/movements", obj{"quantity": 1}).mustStatus(404)
}

// Dependent associations: deleting a supplier deletes its products, and with
// them their details, movements and category links, but not the categories.
func TestApiDeleteCascades(t *testing.T) {
	supplierID, _ := newSupplier(t)
	c, _ := newCategory(t)
	id, _, _ := newProduct(t, supplierID, c)
	api(t, "POST", "/api/products/"+id+"/movements", obj{"quantity": 4}).mustStatus(201)
	api(t, "DELETE", "/api/suppliers/"+supplierID, nil).mustStatus(204)
	api(t, "GET", "/api/products/"+id, nil).mustStatus(404)
	for table, column := range map[string]string{"products": "id", "product_details": "product_id", "stock_movements": "product_id", "categories_products": "product_id"} {
		if n := dbQuery(t, "SELECT COUNT(*) FROM "+table+" WHERE "+column+" = "+id); n != "0" {
			t.Fatalf("%s still holds %s rows of the deleted supplier's product", table, n)
		}
	}
	api(t, "GET", "/api/categories/"+c, nil).mustStatus(200)
}

// Columns named after SQL keywords work everywhere, including in ORDER BY
// and WHERE: the query builder quotes identifiers.
func TestApiReservedWordColumns(t *testing.T) {
	group := "grp" + uniq()
	var ids []string
	for _, order := range []int{3, 1, 2} {
		r := api(t, "POST", "/api/categories", obj{"name": fmt.Sprintf("%s-%d", group, order), "group": group, "order": order}).mustStatus(201)
		c := r.object("category")
		if c["group"] != group || c["order"] != float64(order) {
			r.fail("want group %q and order %d back", group, order)
		}
		ids = append(ids, idOf(t, c))
	}
	got := names(api(t, "GET", "/api/categories?group="+group+"&sort=order&direction=asc", nil).mustStatus(200).list("categories"))
	if len(got) != 3 || got[0] != group+"-1" || got[1] != group+"-2" || got[2] != group+"-3" {
		t.Fatalf("want the group's categories sorted by the \"order\" column, got %v", got)
	}
	up := api(t, "PATCH", "/api/categories/"+ids[0], obj{"order": 9, "group": group}).mustStatus(200).object("category")
	if up["order"] != float64(9) {
		t.Fatalf("want order 9 after the update, got %v", up["order"])
	}
	// Request input must never become an identifier.
	api(t, "GET", "/api/categories?group=x%27%20OR%20%271%27%3D%271", nil).mustStatus(200)
	if got := api(t, "GET", "/api/categories?group=x%27%20OR%20%271%27%3D%271", nil).list("categories"); len(got) != 0 {
		t.Fatalf("a quote in a filter value matched %d rows", len(got))
	}
}

// The API prefix has no session and no CSRF cookie: it is stateless.
func TestApiIsStateless(t *testing.T) {
	r := api(t, "GET", "/api/suppliers", nil).mustStatus(200)
	if cookies := r.header.Values("Set-Cookie"); len(cookies) != 0 {
		r.fail("the API should not set cookies, got %v", cookies)
	}
}

func TestApiUnsupportedMethods(t *testing.T) {
	for _, c := range []struct{ method, path string }{{"DELETE", "/api/suppliers"}, {"PUT", "/api/suppliers"}, {"POST", "/api/suppliers/1"}, {"BREW", "/api/suppliers"}} {
		r := api(t, c.method, c.path, nil)
		if r.status != 404 && r.status != 405 {
			r.fail("want 404 or 405 for a method the resource does not have")
		}
	}
}

// Many clients at once: the pool, the ORM and the handlers hold up.
func TestApiConcurrentWrites(t *testing.T) {
	supplierID, _ := newSupplier(t)
	id, _, _ := newProduct(t, supplierID)
	const clients, each = 8, 5
	errs := make(chan string, clients*each)
	done := make(chan bool)
	for c := 0; c < clients; c++ {
		go func() {
			defer func() { done <- true }()
			for i := 0; i < each; i++ {
				body := strings.NewReader(`{"quantity": 1}`)
				resp, err := apiClient.Post(baseURL+"/api/products/"+id+"/movements", "application/json", body)
				if err != nil {
					errs <- err.Error()
					continue
				}
				resp.Body.Close()
				if resp.StatusCode != 201 {
					errs <- "status " + resp.Status
				}
			}
		}()
	}
	for c := 0; c < clients; c++ {
		<-done
	}
	close(errs)
	for e := range errs {
		t.Fatalf("a concurrent write failed: %s", e)
	}
	p := api(t, "GET", "/api/products/"+id, nil).mustStatus(200).object("product")
	if stock, _ := p["stock"].(float64); stock != clients*each {
		t.Fatalf("want stock %d after %d concurrent movements, got %v", clients*each, clients*each, p["stock"])
	}
}
