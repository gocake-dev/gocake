// Package routes is the sample of the documentation's routing page: the
// routes of a small shop, reverse routing to them, and asset URLs.
package routes

import (
	"net/http"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// Routes connects the shop's routes. Each scope adds its path and
// parameters to the routes connected inside it.
func Routes(routes *routing.RouteBuilder) {
	routes.SetRouteClass(routing.DashedRouteClass)
	routes.SetExtensions("json")

	routes.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/", map[string]string{"controller": "Products", "action": "index"}, routing.RouteOptions{Name: "home"})
		// /products/42-blue-mug: {id} must be digits, and both
		// placeholders are passed to the action as arguments.
		builder.Connect("/products/{id}-{slug}", map[string]string{"controller": "Products", "action": "view"}, routing.RouteOptions{
			Name:     "product",
			Patterns: map[string]string{"id": routing.IDPattern, "slug": `[a-z0-9-]+`},
			Pass:     []string{"id", "slug"},
		})
		// Short string targets (Controller::action), one per HTTP method.
		builder.Method(http.MethodGet, "/cart", "Carts::view", routing.RouteOptions{Name: "cart"})
		builder.Method(http.MethodPost, "/cart", "Carts::add", routing.RouteOptions{})
		// The old catalogue address answers 301 with the product list,
		// which reverse routes to "/".
		builder.Redirect("/catalogue", routing.URLArray{Controller: "Products", Action: "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})

	// /admin/orders/... goes to the Admin/Orders controller, and every
	// route of the prefix first runs the "staff" middleware.
	routes.Prefix("Admin", nil, func(builder *routing.RouteBuilder) {
		builder.ApplyMiddleware("staff")
		builder.Connect("/orders", map[string]string{"controller": "Orders", "action": "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})
}

// RESTRoutes connects the JSON API: the five resource routes of Orders
// (index, view, add, edit, delete) and, nested in them, those of an
// order's Lines.
func RESTRoutes(routes *routing.RouteBuilder) {
	routes.Scope("/api", map[string]string{"prefix": "Api"}, func(builder *routing.RouteBuilder) {
		builder.SetExtensions("json")
		builder.Resources("Orders", routing.ResourceOptions{}, func(orders *routing.RouteBuilder) {
			orders.Resources("Lines", routing.ResourceOptions{Only: []string{"index", "view"}}, nil)
		})
	})
}

// Middleware registers the scoped middleware the routes name. It must be
// registered before a route applies it.
func Middleware(routes *routing.RouteBuilder, staff cakehttp.Middleware) {
	routes.RegisterMiddleware("staff", staff)
}

// ProductURL links to a product page from within a request, by the
// route's name.
func ProductURL(req *cakehttp.ServerRequest, id, slug string) (string, error) {
	return routing.URLFor(req, routing.URLArray{
		Name:  "product",
		Named: map[string]string{"id": id, "slug": slug},
	})
}

// OrdersPage links to a page of the order list. Inside the Admin prefix
// the link stays in it; NoPrefix leaves it.
func OrdersPage(req *cakehttp.ServerRequest, page string) (string, error) {
	return routing.URLFor(req, routing.URLArray{
		Controller: "Orders",
		Action:     "index",
		Query:      []routing.QueryParam{{Key: "page", Value: page}},
	})
}

// OrderJSON is the absolute URL of an order in the JSON API.
func OrderJSON(req *cakehttp.ServerRequest, id string) (string, error) {
	return routing.URLFor(req, routing.URLArray{
		Prefix:     "Api",
		Controller: "Orders",
		Action:     "view",
		Named:      map[string]string{"id": id},
		Ext:        "json",
		Full:       true,
	})
}
