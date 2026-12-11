package routing

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// RouteBuilder connects routes into a collection under a path prefix and
// with parameters shared by its scope, CakePHP's RouteBuilder. Routes are
// defined in code at start-up, so a route that cannot be built panics, as
// regexp.MustCompile does.
type RouteBuilder struct {
	collection     *RouteCollection
	path           string
	params         map[string]string
	namePrefix     string
	defaultOptions RouteOptions
	routeClass     RouteClass
	extensions     []string
	// middleware are the names of the scoped middleware applied to the
	// routes connected from here on.
	middleware []string
}

// NewRouteBuilder returns a builder that adds routes under path to c, with
// params as defaults of every route. The builder has no file extensions
// until SetExtensions.
func NewRouteBuilder(c *RouteCollection, path string, params map[string]string) *RouteBuilder {
	return &RouteBuilder{collection: c, path: path, params: maps.Clone(params), routeClass: PlainRouteClass}
}

// Path returns the static part of the scope's path: up to its first
// placeholder, or ":".
func (b *RouteBuilder) Path() string {
	if i := strings.IndexByte(b.path, '{'); i >= 0 && strings.Contains(b.path, "}") {
		return b.path[:i]
	}
	if i := strings.IndexByte(b.path, ':'); i >= 0 {
		return b.path[:i]
	}
	return b.path
}

// Params returns the scope's parameters.
func (b *RouteBuilder) Params() map[string]string { return maps.Clone(b.params) }

// SetRouteClass sets the class of the routes this builder and the scopes
// it opens afterwards connect.
func (b *RouteBuilder) SetRouteClass(class RouteClass) *RouteBuilder {
	b.routeClass = class
	return b
}

// SetExtensions sets the file extensions of the routes this builder
// connects from now on, and of the scopes it opens; routes already
// connected keep theirs.
func (b *RouteBuilder) SetExtensions(extensions ...string) *RouteBuilder {
	b.extensions = slices.Clone(extensions)
	return b
}

// AddExtensions adds file extensions to the builder's, each once.
func (b *RouteBuilder) AddExtensions(extensions ...string) *RouteBuilder {
	for _, e := range extensions {
		if !slices.Contains(b.extensions, e) {
			b.extensions = append(b.extensions, e)
		}
	}
	return b
}

// Extensions returns the file extensions of the routes the builder
// connects.
func (b *RouteBuilder) Extensions() []string { return slices.Clone(b.extensions) }

// Connect connects a route for template, relative to the scope's path.
// The scope's parameters are added to defaults, plugin defaults to empty,
// and action to "index" unless defaults or a pattern name it. A default
// of "" is PHP's null: it does not conflict with the scope's parameter
// and is kept, and an action of "" is "index". It panics when the route
// cannot be built, a default contradicts the scope, or the route's Name
// is taken (*DuplicateNamedRouteError).
func (b *RouteBuilder) Connect(template string, defaults map[string]string, opts RouteOptions) RouteParser {
	return b.connect(template, defaults, opts, b.routeClass)
}

func (b *RouteBuilder) connect(template string, defaults map[string]string, opts RouteOptions, class RouteClass) RouteParser {
	opts = b.defaultOptions.overlay(opts)
	if opts.Name != "" {
		opts.Name = b.namePrefix + opts.Name
	}
	route := strings.ReplaceAll(b.path+template, "//", "/")
	if route != "/" {
		route = strings.TrimRight(route, "/")
	}
	d := maps.Clone(defaults)
	if d == nil {
		d = map[string]string{}
	}
	// A "" default is PHP's null: isset() is false for it, so it never
	// conflicts with the scope, and an action of "" becomes "index".
	for param, val := range b.params {
		if v := d[param]; v != "" && param != "prefix" && v != val {
			panic(fmt.Sprintf("routing: you cannot define routes that conflict with the scope. "+
				"Scope had %s = %s, while route had %s = %s", param, val, param, v))
		}
		if _, ok := d[param]; !ok {
			d[param] = val
		}
	}
	if _, ok := d["plugin"]; !ok {
		d["plugin"] = ""
	}
	if d["action"] == "" {
		if _, ok := opts.Patterns["action"]; !ok {
			d["action"] = "index"
		}
	}
	if len(opts.Extensions) == 0 {
		opts.Extensions = slices.Clone(b.extensions)
	}
	if len(opts.Middleware) == 0 {
		opts.Middleware = slices.Clone(b.middleware)
	}
	// Panic with the error itself, so a recover can tell the kind
	// (ErrInvalidRoute, *DuplicateNamedRouteError) with errors.As.
	r, err := class(route, d, opts)
	if err != nil {
		panic(fmt.Errorf("routing: %w", err))
	}
	return b.ConnectInstance(r)
}

// ConnectInstance registers an already compiled route with its original template and defaults.
func (b *RouteBuilder) ConnectInstance(r RouteParser) RouteParser {
	if err := b.collection.Add(r); err != nil {
		panic(fmt.Errorf("routing: %w", err))
	}
	return r
}

// Scope opens a nested scope under path (relative to this one) with
// params added to this scope's, and calls fn with its builder. The nested
// builder inherits the route class.
func (b *RouteBuilder) Scope(path string, params map[string]string, fn func(*RouteBuilder)) *RouteBuilder {
	if fn == nil {
		panic("routing: Need a valid Closure to connect routes.")
	}
	if b.path != "/" {
		path = b.path + path
	}
	merged := maps.Clone(params)
	if merged == nil {
		merged = map[string]string{}
	}
	namePrefix := b.namePrefix + merged["_namePrefix"]
	delete(merged, "_namePrefix")
	for k, v := range b.params {
		if _, ok := merged[k]; !ok {
			merged[k] = v
		}
	}
	nested := NewRouteBuilder(b.collection, path, merged)
	nested.namePrefix = namePrefix
	nested.defaultOptions = b.defaultOptions
	nested.routeClass = b.routeClass
	nested.extensions = slices.Clone(b.extensions)
	nested.middleware = slices.Clone(b.middleware)
	fn(nested)
	return b
}

// Fallbacks connects the catch-all routes `/{controller}` (action index)
// and `/{controller}/{action}/*`, with the given route class or, when nil,
// the builder's.
func (b *RouteBuilder) Fallbacks(class RouteClass) *RouteBuilder {
	if class == nil {
		class = b.routeClass
	}
	b.connect("/{controller}", map[string]string{"action": "index"}, RouteOptions{}, class)
	b.connect("/{controller}/{action}/*", nil, RouteOptions{}, class)
	return b
}

// RegisterMiddleware registers middleware on the collection under name,
// RouteBuilder::registerMiddleware; see RouteCollection.RegisterMiddleware.
func (b *RouteBuilder) RegisterMiddleware(name string, middleware cakehttp.Middleware) *RouteBuilder {
	b.collection.RegisterMiddleware(name, middleware)
	return b
}

// MiddlewareGroup registers a middleware group on the collection,
// RouteBuilder::middlewareGroup; see RouteCollection.MiddlewareGroup.
func (b *RouteBuilder) MiddlewareGroup(name string, names []string) *RouteBuilder {
	b.collection.MiddlewareGroup(name, names)
	return b
}

// ApplyMiddleware applies the named middleware or groups to the routes
// this builder connects from here on and to the scopes it opens,
// RouteBuilder::applyMiddleware: RoutingMiddleware runs them, in order,
// for a request such a route matches, after the application's queue
// and before the controller. Names already applied are not repeated. A
// name that is not registered panics with CakePHP's message, since
// routes are built at start-up:
//
//	routes.RegisterMiddleware("csrf", cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}))
//	routes.Scope("/", nil, func(b *routing.RouteBuilder) {
//		b.ApplyMiddleware("csrf")
//		b.Fallbacks(nil)
//	})
func (b *RouteBuilder) ApplyMiddleware(names ...string) *RouteBuilder {
	for _, name := range names {
		if !b.collection.MiddlewareExists(name) {
			panic(fmt.Sprintf("routing: cannot apply `%s` middleware or middleware group. Use `RegisterMiddleware()` to register middleware.", name))
		}
	}
	for _, name := range names {
		if !slices.Contains(b.middleware, name) {
			b.middleware = append(b.middleware, name)
		}
	}
	return b
}

// Middleware returns the names of the middleware applied in this scope,
// RouteBuilder::getMiddleware.
func (b *RouteBuilder) Middleware() []string { return slices.Clone(b.middleware) }
