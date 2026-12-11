// Package config holds the depot's routes; its migrations are in the
// migrations subpackage.
package config

import (
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// Routes connects the depot's routes. The JSON API lives under the Api
// prefix (/api), whose controllers are in controller/api: each resource
// answers GET /api/<name> (index), POST /api/<name> (add), and GET, PUT,
// PATCH and DELETE /api/<name>/<id> (view, edit, delete), also with a
// .json extension. A product's stock movements are nested under it:
// GET and POST /api/products/<product_id>/movements.
//
// The HTML pages (the scaffolded /categories and /products, and the
// suppliers under the Admin prefix, /admin/suppliers) are reached by
// dashed routes, /<controller>/<action>/<id>, and only they are protected
// against cross-site request forgery: the "csrf" middleware is applied to
// their scopes, so the stateless API sets no cookie and needs no token.
// Suppliers have no unprefixed pages.
func Routes(routes *routing.RouteBuilder) {
	routes.RegisterMiddleware("csrf", cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}))
	routes.Prefix("Api", nil, func(builder *routing.RouteBuilder) {
		builder.SetExtensions("json")
		builder.Resources("Suppliers", routing.ResourceOptions{}, nil)
		builder.Resources("Products", routing.ResourceOptions{}, func(products *routing.RouteBuilder) {
			products.Resources("StockMovements", routing.ResourceOptions{
				Path: "movements", Only: []string{"index", "create"},
			}, nil)
		})
		builder.Resources("Categories", routing.ResourceOptions{}, nil)
	})
	routes.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.SetRouteClass(routing.DashedRouteClass)
		builder.ApplyMiddleware("csrf")
		pages(builder, "Categories", "Products")
	})
	routes.Prefix("Admin", nil, func(builder *routing.RouteBuilder) {
		builder.SetRouteClass(routing.DashedRouteClass)
		builder.ApplyMiddleware("csrf")
		pages(builder, "Suppliers")
	})
}

// pages connects the HTML pages of the controllers: /<controller> is the
// index and /<controller>/<action>/<id> any action. They are connected
// one by one rather than with catch-all fallbacks, so that an unknown
// path under /api is a 404 from the API's side and never meets the
// pages' CSRF check.
func pages(builder *routing.RouteBuilder, controllers ...string) {
	for _, name := range controllers {
		builder.Scope("/"+utility.Dasherize(name), map[string]string{"controller": name}, func(b *routing.RouteBuilder) {
			b.Connect("/", map[string]string{"action": "index"}, routing.RouteOptions{})
			b.Connect("/{action}/*", nil, routing.RouteOptions{})
		})
	}
}
