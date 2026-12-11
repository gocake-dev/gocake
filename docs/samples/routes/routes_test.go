package routes

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// shop builds the routes of the sample with a staff middleware that marks
// the requests it saw.
func shop(t *testing.T) *routing.RouteCollection {
	t.Helper()
	collection := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(collection, "/", nil)
	Middleware(builder, cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		resp, err := next.Handle(req)
		if resp != nil {
			resp.Header().Set("X-Staff", "checked")
		}
		return resp, err
	}))
	Routes(builder)
	RESTRoutes(routing.NewRouteBuilder(collection, "/", nil))
	return collection
}

// serve routes a request and calls handle with the routed request.
func serve(t *testing.T, routes *routing.RouteCollection, method, target string, handle func(*cakehttp.ServerRequest)) (*cakehttp.Response, error) {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest(method, target, nil))
	return routing.NewRoutingMiddleware(routes).Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if handle != nil {
			handle(req)
		}
		return cakehttp.NewResponse(), nil
	}))
}

func params(t *testing.T, routes *routing.RouteCollection, method, target string) *routing.Params {
	t.Helper()
	var got *routing.Params
	if _, err := serve(t, routes, method, target, func(req *cakehttp.ServerRequest) {
		got, _ = routing.RequestParams(req)
	}); err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return got
}

func TestParsing(t *testing.T) {
	routes := shop(t)
	for _, tc := range []struct {
		method, target, prefix, controller, action string
		pass                                       []string
		ext                                        string
	}{
		{"GET", "/", "", "Products", "index", nil, ""},
		{"GET", "/products/42-blue-mug", "", "Products", "view", []string{"42", "blue-mug"}, ""},
		{"GET", "/cart", "", "Carts", "view", nil, ""},
		{"POST", "/cart", "", "Carts", "add", nil, ""},
		{"GET", "/gift-cards/redeem/X1", "", "GiftCards", "redeem", []string{"X1"}, ""},
		{"GET", "/admin/orders", "Admin", "Orders", "index", nil, ""},
		{"GET", "/api/orders/7.json", "Api", "Orders", "view", []string{"7"}, "json"},
		{"GET", "/api/orders/7/lines", "Api", "Lines", "index", nil, ""},
	} {
		p := params(t, routes, tc.method, tc.target)
		if p.Prefix != tc.prefix || p.Controller != tc.controller || p.Action != tc.action || !slices.Equal(p.Pass, tc.pass) || p.Ext != tc.ext {
			t.Errorf("%s %s = %+v", tc.method, tc.target, p)
		}
	}
	if p := params(t, routes, "GET", "/api/orders/7/lines/3"); p.Named["order_id"] != "7" || p.Named["id"] != "3" {
		t.Errorf("nested resource = %+v", p.Named)
	}

	// {id} must be digits: the product route does not match, and the
	// dashed fallback route takes the rest as an action of Products.
	if p := params(t, routes, "GET", "/products/x-blue-mug"); p.Action != "xBlueMug" {
		t.Errorf("non-numeric id = %+v", p)
	}
	// Lines has only index and view.
	if p := params(t, routes, "DELETE", "/api/orders/7/lines/3"); p.Controller == "Lines" {
		t.Errorf("DELETE line = %+v", p)
	}
	// The admin prefix's routes do not answer a path without it.
	if p := params(t, routes, "GET", "/orders"); p.Prefix != "" || p.Controller != "Orders" {
		t.Errorf("/orders = %+v", p)
	}
}

func TestRedirectAndScopedMiddleware(t *testing.T) {
	if err := routing.SetFullBaseURL("https://shop.example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })
	routes := shop(t)

	resp, err := serve(t, routes, "GET", "/catalogue", nil)
	if err != nil || resp.StatusCode() != http.StatusMovedPermanently || resp.Header().Get("Location") != "https://shop.example.com/" {
		t.Errorf("/catalogue = %v, %v", resp, err)
	}

	resp, err = serve(t, routes, "GET", "/admin/orders", nil)
	if err != nil || resp.Header().Get("X-Staff") != "checked" {
		t.Errorf("/admin/orders = %v, %v", resp, err)
	}
	resp, err = serve(t, routes, "GET", "/cart", nil)
	if err != nil || resp.Header().Get("X-Staff") != "" {
		t.Errorf("/cart ran the staff middleware: %v", err)
	}
}

func TestReverseRouting(t *testing.T) {
	if err := routing.SetFullBaseURL("https://shop.example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })
	routes := shop(t)

	var product, adminPage, publicPage, order string
	var errs []error
	collect := func(s string, err error) string {
		errs = append(errs, err)
		return s
	}
	if _, err := serve(t, routes, "GET", "/", func(req *cakehttp.ServerRequest) {
		product = collect(ProductURL(req, "42", "blue-mug"))
		order = collect(OrderJSON(req, "7"))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := serve(t, routes, "GET", "/admin/orders", func(req *cakehttp.ServerRequest) {
		adminPage = collect(OrdersPage(req, "2"))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := serve(t, routes, "GET", "/cart", func(req *cakehttp.ServerRequest) {
		publicPage = collect(OrdersPage(req, "2"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	for got, want := range map[string]string{
		product:    "/products/42-blue-mug",
		order:      "https://shop.example.com/api/orders/7.json",
		adminPage:  "/admin/orders?page=2",
		publicPage: "/orders?page=2",
	} {
		if got != want {
			t.Errorf("URL = %q, want %q", got, want)
		}
	}
}
