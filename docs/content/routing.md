---
title: "Routing"
linkTitle: "Routing"
group: "The Basics"
weight: 5
description: "The routing package: connecting URL templates to controllers and actions, scopes and prefixes, resources, extensions, redirects, host and method conditions, scoped middleware, reverse routing, and asset URLs."
---

The package `github.com/gocake-dev/gocake/routing` turns a request's
path into the controller and action that handle it, and turns a
controller and action back into a URL. It is the counterpart of
CakePHP's `Cake\Routing`.

| CakePHP | gocake |
|---|---|
| `config/routes.php` | a function taking a `*routing.RouteBuilder` |
| `$routes->connect('/x', [...], [...])` | `builder.Connect("/x", map[string]string{...}, routing.RouteOptions{...})` |
| `$routes->connect('/x', 'Articles::view')` | `builder.ConnectPath("/x", "Articles::view", opts)` |
| `$routes->get()`, `->post()`, ... | `builder.Method(http.MethodGet, ...)` |
| `$routes->scope()`, `->prefix()`, `->plugin()` | `Scope`, `Prefix`, `Plugin` |
| `$routes->resources()` | `Resources(name, routing.ResourceOptions{...}, fn)` |
| `$routes->redirect()` | `Redirect`, answered by a `*routing.RedirectRoute` |
| `DashedRoute::class`, `InflectedRoute::class`, `EntityRoute::class` | `routing.DashedRouteClass`, `routing.InflectedRouteClass`, `routing.EntityRouteClass` |
| `Router::url([...])`, `$this->Url->build()` | `routing.URLFor(req, routing.URLArray{...})` |
| `Router::addUrlFilter()` | `collection.AddURLFilter` |
| `Router::fullBaseUrl()` | `routing.SetFullBaseURL`, set from `APP_BASE_URL` |
| `RoutingMiddleware`, `AssetMiddleware` | `routing.NewRoutingMiddleware`, `routing.NewAssetMiddleware` |
| `Asset::url()`, `Asset::cssUrl()` | `routing.Asset{...}.URL`, `.CSSURL` |

Routes are code: they are connected once at start-up, and a route that
cannot be built (a bad pattern, a name used twice) panics there, as
`regexp.MustCompile` does. A `*routing.RouteCollection` only reads once
it is built, so one collection serves concurrent requests.

## Connecting routes

A route is a URL template with `{placeholders}`, the defaults that say
where it goes, and options. Placeholders take any segment unless
`Patterns` restricts them (Go regular expressions); `Pass` hands their
values to the action as arguments. `Name` lets links ask for the route by
name. `SetRouteClass(routing.DashedRouteClass)` makes the fallback routes
read `/gift-cards/redeem` as `GiftCards::redeem`:

```go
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
```

Routes are tried in the order they were connected; the first that
matches wins, so specific routes come before `Fallbacks`. A path no route
matches ends the request with a `*routing.MissingRouteError`, a 404.

`SetExtensions("json")` lets every route also answer `/products.json`;
the extension found is `Params.Ext`, and it selects the JSON view.

## Redirects

`Redirect` connects a route that answers with a redirect instead of
reaching a controller. The target is a URL string, a `routing.URLArray`
or a defaults map; an array is reverse routed when the request arrives.
`RouteOptions.Status` picks the code (301 by default), and a non-nil
`Persist` carries the passed arguments over to the target. The location
is absolute, built from the full base URL.

## Resources

`Resources` connects the five REST routes of a controller (`GET /orders`
is `index`, `GET /orders/{id}` is `view`, `POST` is `add`, `PUT` and
`PATCH` are `edit`, `DELETE` is `delete`). Inside its function, nested
resources get the parent's id as a placeholder (`{order_id}`):

```go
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
```

`ResourceOptions` also renames actions (`Actions`), adds routes (`Map`),
changes the id pattern (`ID`) or the path (`Path`, `Inflect`).

## Scoped middleware

Middleware registered on the builder under a name runs only for the
requests whose route applies it (`ApplyMiddleware` in a scope, or
`RouteOptions.Middleware`), after routing and before the controller.
`MiddlewareGroup` names a list of them:

```go
// Middleware registers the scoped middleware the routes name. It must be
// registered before a route applies it.
func Middleware(routes *routing.RouteBuilder, staff cakehttp.Middleware) {
	routes.RegisterMiddleware("staff", staff)
}
```

## Hosts

`RouteOptions.Host` restricts a route to a host name; `*` matches any
labels before the rest:

```go
// StoreRoutes connects each store's front page on its own subdomain:
// acme.stores.example.com/ is the Acme store.
func StoreRoutes(routes *routing.RouteBuilder) {
	routes.Connect("/", map[string]string{"controller": "Stores", "action": "view"}, routing.RouteOptions{Host: "*.stores.example.com"})
}
```

## Route classes

A builder's route class decides how a template is parsed and matched.
`routing.PlainRouteClass` uses the names as written,
`routing.DashedRouteClass` dasherizes them (`GiftCards` is
`gift-cards`), `routing.InflectedRouteClass` underscores them
(`gift_cards`), `routing.PluginShortRouteClass` reaches a plugin's
controller of the same name with the plugin's name alone, and
`routing.EntityRouteClass` fills the placeholders a link leaves out from
the entity it is given:

```go
// ArticleRoutes connects article pages whose URL is filled from an article
// itself: the EntityRoute class reads the missing placeholders from the
// entity's fields (by their column names).
func ArticleRoutes(routes *routing.RouteBuilder) {
	routes.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.SetRouteClass(routing.EntityRouteClass)
		builder.Connect("/{category_id}/{slug}", map[string]string{"controller": "Articles", "action": "view"}, routing.RouteOptions{Name: "article"})
	})
}

// Article is the entity the article route reads.
type Article struct {
	CategoryID int `orm:"category_id"`
	Slug       string
}

// ArticleURL is the address of an article.
func ArticleURL(routes *routing.RouteCollection, a *Article) (string, error) {
	return routes.URL(routing.URLArray{Name: "article", Entity: a}, routing.MatchContext{})
}
```

A route class is a function, `routing.RouteClass`, so an application can
write its own: build a `*routing.Route` with `routing.NewRoute` and wrap
it.

## Reverse routing

A link names where it goes, never the path: a `routing.URLArray` is
CakePHP's URL array, and `routing.URLFor(req, u)` finds the route that
produces it, within the current request. What the array leaves out
(prefix, plugin) comes from the request, so a link inside `/admin` stays
there unless it sets `NoPrefix`:

```go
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
```

`Full` makes a URL absolute with the full base URL that `SetFullBaseURL`
set at start-up; `Ext` adds an extension:

```go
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
```

gocake never builds an absolute URL from the request's `Host` header,
which the client chooses: with no full base URL set, full URLs are paths.

`Path` takes the short form, `Plugin.Prefix/Controller::action/arg`
(`routing.ParseRoutePath` reads it), and `Pass`, `Fragment`, `Host`,
`Scheme` and `Port` fill the rest of the URL. Outside a request,
`collection.URL(u, routing.MatchContext{})` reverse routes with no
current request.

## Persistent parameters and URL filters

`RouteOptions.Persist` copies route elements from the current request
into links that leave them out; a URL filter changes every array before
it is matched:

```go
// LocalisedRoutes connects pages under a language: /fr/pages/about. Links
// built from such a page keep its language (Persist), and links built
// anywhere else get English from the URL filter.
func LocalisedRoutes(collection *routing.RouteCollection) {
	builder := routing.NewRouteBuilder(collection, "/", nil)
	builder.Connect("/{lang}/pages/{page}", map[string]string{"controller": "Pages", "action": "display"}, routing.RouteOptions{
		Patterns: map[string]string{"lang": "en|fr"},
		Persist:  []string{"lang"},
	})
	collection.AddURLFilter(func(u routing.URLArray, req *cakehttp.ServerRequest) (routing.URLArray, error) {
		if params, ok := routing.RequestParams(req); u.Controller == "Pages" && u.Named["lang"] == "" && (!ok || params.Named["lang"] == "") {
			u.Named = map[string]string{"lang": "en", "page": u.Named["page"]}
		}
		return u, nil
	})
}
```

## The middleware

`routing.NewRoutingMiddleware(collection)` parses each request, puts its
`*routing.Params` on it (`routing.RequestParams(req)` reads them back) and
the matched route under `routing.RouteAttribute`, answers redirect routes,
and runs the route's scoped middleware. An application that implements
`routing.RoutingApplication` (`Routes(*routing.RouteBuilder)`) can populate
a collection (including its plugins' routes) with `routing.LoadRoutes`.

`routing.NewAssetMiddleware(webroot, routing.AssetOptions{})` serves the
files of the webroot (and, under `/<plugin>/`, a loaded plugin's
webroot) before routing, with `Last-Modified` and a cache lifetime; it
never serves a path outside them. The application pages show where both
go in the queue.

An application served under a sub-path (`/shop/...`) sets `BasePath` on
`cakehttp.ServerConfig` (or `APP_BASE_PATH` in the environment). The
server strips the mount prefix before routing, sets
`routing.BaseAttribute` (`"base"`) and `"webroot"` on each request, and
answers 404 outside that prefix; reverse routing and redirects then
write the sub-path before every URL:

```go
// MountedServer serves app under a sub-path such as "/shop": incoming
// requests have the prefix stripped before routing, and reverse routing
// and redirects write it before every generated URL.
func MountedServer(app cakehttp.Application, basePath string) *cakehttp.Server {
	return cakehttp.NewServer(app, cakehttp.ServerConfig{BasePath: basePath}, nil)
}
```

## Asset URLs

`routing.Asset` builds the URLs of the webroot's files and of plugin
assets (`Plugin.file`). `CSSURL`, `ScriptURL` and `ImageURL` add the
folder and extension; a timestamp makes browsers fetch a file again when
it changes:

```go
// StylesheetURL is the URL of a stylesheet of the webroot, versioned with
// the file's modification time so that browsers fetch it again when it
// changes.
func StylesheetURL(webroot fs.FS, name string) string {
	assets := routing.Asset{Files: webroot}
	return assets.CSSURL(name, routing.AssetURLOptions{Timestamp: routing.TimestampForce})
}
```

With `routing.TimestampDefault` the setting `Asset.timestamp` decides
(`true` only in debug mode, `"force"` always).
