// Package config holds the blog's routes; its migrations are in the
// migrations subpackage.
package config

import "github.com/gocake-dev/gocake/routing"

// Routes connects the blog's routes: the home page is the articles index,
// /articles/tagged/<tag>/... lists the articles with those tags, URLs are
// dashed ("/my-posts/my-view"), the fallback routes reach any
// controller's actions, and every route also answers with a .json
// extension (/articles.json), which selects the JSON view.
func Routes(routes *routing.RouteBuilder) {
	routes.SetRouteClass(routing.DashedRouteClass)
	routes.SetExtensions("json")
	routes.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/tagged/*", map[string]string{"controller": "Articles", "action": "tags"}, routing.RouteOptions{})
	})
	routes.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})
}
