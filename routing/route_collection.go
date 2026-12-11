package routing

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// MissingRouteError is returned when no route matches a URL,
// MissingRouteException. It is a 404.
type MissingRouteError struct {
	URL    string
	Method string
	// Message replaces the standard message when it is set (a named
	// route that was found but did not match).
	Message string
}

func (e *MissingRouteError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Method != "" {
		return fmt.Sprintf("A `%s` route matching `%s` could not be found.", e.Method, e.URL)
	}
	return fmt.Sprintf("A route matching `%s` could not be found.", e.URL)
}

// StatusCode returns 404.
func (e *MissingRouteError) StatusCode() int { return http.StatusNotFound }

// DuplicateNamedRouteError is returned when a route is added under a name
// another route already has, DuplicateNamedRouteException.
type DuplicateNamedRouteError struct {
	Name string
	// Template is the template of the route that has the name.
	Template string
}

func (e *DuplicateNamedRouteError) Error() string {
	return fmt.Sprintf("A route named `%s` has already been connected to `%s`.", e.Name, e.Template)
}

// RouteCollection holds the connected routes and parses request paths,
// CakePHP's RouteCollection. Routes are added at start-up; parsing only
// reads, so one collection serves concurrent requests.
type RouteCollection struct {
	defaultClass      RouteClass
	defaultExtensions []string
	filters           []URLFilter
	routes            []RouteParser
	// static holds the routes without placeholders or `*`, by template.
	static map[string][]RouteParser
	// paths holds every route by its static path; sortedPaths are the keys
	// in reverse byte order, which tries longer prefixes first.
	paths       map[string][]RouteParser
	sortedPaths []string
	// extensions are the file extensions of all the routes, plus those
	// set with SetExtensions.
	extensions []string
	// middleware are the scoped middleware by name, and middlewareGroups
	// the groups of their names.
	middleware       map[string]cakehttp.Middleware
	middlewareGroups map[string][]string
	// named holds the routes by their Name option; table holds every route
	// by its DefaultName, in the order added, for reverse routing.
	named map[string]RouteParser
	table map[string][]RouteParser
}

// NewRouteCollection returns an empty collection.
func NewRouteCollection() *RouteCollection {
	return &RouteCollection{
		static: map[string][]RouteParser{}, paths: map[string][]RouteParser{},
		middleware: map[string]cakehttp.Middleware{}, middlewareGroups: map[string][]string{},
		named: map[string]RouteParser{}, table: map[string][]RouteParser{},
	}
}

// Add adds a route. Routes with the same static path are tried in the
// order they were added. A route whose Name option another route already
// has is not added: the error is a *DuplicateNamedRouteError.
func (c *RouteCollection) Add(r RouteParser) error {
	if name := r.Options().Name; name != "" {
		if other, ok := c.named[name]; ok {
			return &DuplicateNamedRouteError{Name: name, Template: other.Template()}
		}
		c.named[name] = r
	}
	key := r.DefaultName()
	c.table[key] = append(c.table[key], r)
	c.routes = append(c.routes, r)
	path := r.StaticPath()
	if path == r.Template() {
		c.static[path] = append(c.static[path], r)
	}
	if exts := r.Extensions(); len(exts) > 0 {
		c.SetExtensions(exts, true)
	}
	c.paths[path] = append(c.paths[path], r)
	c.sortedPaths = slices.Sorted(maps.Keys(c.paths))
	slices.Reverse(c.sortedPaths)
	return nil
}

// Named returns the routes that have a Name option, by name.
func (c *RouteCollection) Named() map[string]RouteParser { return maps.Clone(c.named) }

// Routes returns the routes in the order they were added.
func (c *RouteCollection) Routes() []RouteParser { return slices.Clone(c.routes) }

// Parse finds the route for a path (percent-encoded, as in the request)
// and method, RouteCollection::parseRequest. Routes whose template equals
// the path are tried first, then the routes of every static path that the
// path starts with, longest first. query, the parsed query string, fills
// Params.Query. No match is a *MissingRouteError.
func (c *RouteCollection) Parse(path, method string, query url.Values) (*Params, error) {
	return c.parse(path, method, query, nil)
}

func (c *RouteCollection) parse(path, method string, query url.Values, req *cakehttp.ServerRequest) (*Params, error) {
	urlPath := path
	if strings.Contains(urlPath, "%") {
		urlPath = urldecodeSegments(urlPath)
	}
	if urlPath != "/" {
		urlPath = strings.TrimRight(urlPath, "/")
	}
	try := func(routes []RouteParser, static bool) (*Params, error) {
		for _, r := range routes {
			p, err := parseRoute(r, path, method, req)
			if err != nil || p == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if len(query) > 0 {
				if static && len(p.Query) != 0 {
					p.Query = maps.Clone(p.Query)
					maps.Copy(p.Query, query)
				} else {
					p.Query = query
				}
			}
			return p, nil
		}
		return nil, nil
	}
	if p, err := try(c.static[urlPath], true); p != nil || err != nil {
		return p, err
	}
	for _, prefix := range c.sortedPaths {
		if !strings.HasPrefix(urlPath, prefix) {
			continue
		}
		if p, err := try(c.paths[prefix], false); p != nil || err != nil {
			return p, err
		}
	}
	return nil, &MissingRouteError{URL: urlPath}
}

// Extensions returns the file extensions the collection's routes can
// parse, RouteCollection::getExtensions.
func (c *RouteCollection) Extensions() []string { return slices.Clone(c.extensions) }

// SetExtensions adds extensions to the collection's, each once, or with
// merge false replaces them. It changes the list only, not the routes.
func (c *RouteCollection) SetExtensions(extensions []string, merge bool) {
	if !merge {
		c.extensions = nil
	}
	for _, e := range extensions {
		if !slices.Contains(c.extensions, e) {
			c.extensions = append(c.extensions, e)
		}
	}
}

// ParseRequest parses the request's path, method and query (the request's
// Query, read within the server's input limits).
func (c *RouteCollection) ParseRequest(req *cakehttp.ServerRequest) (*Params, error) {
	return c.parse(req.Path(), req.Method(), req.Query(), req)
}

// ParseRouteRequest checks the request host before delegating its path and method to the route.
func ParseRouteRequest(r RouteParser, req *cakehttp.ServerRequest) (*Params, error) {
	return parseRoute(r, req.Path(), req.Method(), req)
}

func parseRoute(r RouteParser, path, method string, req *cakehttp.ServerRequest) (*Params, error) {
	if req != nil {
		if !matchesRequestHost(r, req) {
			return nil, nil
		}
		if cp, ok := r.(ContextParser); ok {
			return cp.ParseContext(path, method, RequestContext(req))
		}
	}
	return r.Parse(path, method)
}

func matchesRequestHost(r RouteParser, req *cakehttp.ServerRequest) bool {
	matcher, ok := r.(interface{ HostMatches(string) bool })
	if !ok {
		return true
	}
	authority := url.URL{Host: req.Host()}
	return matcher.HostMatches(authority.Hostname())
}

// RegisterMiddleware registers middleware under name, for routes to
// apply (RouteBuilder.ApplyMiddleware), RouteCollection::registerMiddleware.
// A name registered again is replaced. Registering is part of building
// the routes at start-up; a nil middleware panics.
func (c *RouteCollection) RegisterMiddleware(name string, middleware cakehttp.Middleware) *RouteCollection {
	if middleware == nil {
		panic(fmt.Sprintf("routing: nil middleware registered as %q", name))
	}
	c.middleware[name] = middleware
	return c
}

// MiddlewareGroup registers a group of registered middleware under
// name, RouteCollection::middlewareGroup; applying the group applies
// them in this order. A name that is registered middleware, or a member
// that is not, panics with CakePHP's message. A group registered again
// is replaced.
func (c *RouteCollection) MiddlewareGroup(name string, names []string) *RouteCollection {
	if c.HasMiddleware(name) {
		panic(fmt.Sprintf("routing: cannot add middleware group '%s'. A middleware by this name has already been registered.", name))
	}
	for _, m := range names {
		if !c.HasMiddleware(m) {
			panic(fmt.Sprintf("routing: cannot add '%s' middleware to group '%s'. It has not been registered.", m, name))
		}
	}
	c.middlewareGroups[name] = slices.Clone(names)
	return c
}

// HasMiddleware reports whether middleware is registered under name.
func (c *RouteCollection) HasMiddleware(name string) bool {
	_, ok := c.middleware[name]
	return ok
}

// HasMiddlewareGroup reports whether a middleware group has name.
func (c *RouteCollection) HasMiddlewareGroup(name string) bool {
	_, ok := c.middlewareGroups[name]
	return ok
}

// MiddlewareExists reports whether name is registered middleware or a
// middleware group.
func (c *RouteCollection) MiddlewareExists(name string) bool {
	return c.HasMiddleware(name) || c.HasMiddlewareGroup(name)
}

// ErrUnknownMiddleware is returned by Middleware for a name that is
// neither registered middleware nor a group.
var ErrUnknownMiddleware = errors.New("middleware has not been registered")

// Middleware resolves names (middleware and groups, groups expanded in
// place) to the registered middleware, RouteCollection::getMiddleware.
// An unknown name is an error wrapping ErrUnknownMiddleware.
func (c *RouteCollection) Middleware(names []string) ([]cakehttp.Middleware, error) {
	var out []cakehttp.Middleware
	for _, name := range names {
		if group, ok := c.middlewareGroups[name]; ok {
			members, err := c.Middleware(group)
			if err != nil {
				return nil, err
			}
			out = append(out, members...)
			continue
		}
		m, ok := c.middleware[name]
		if !ok {
			return nil, fmt.Errorf("%w: the middleware named `%s` has not been registered. Use RegisterMiddleware() to define it", ErrUnknownMiddleware, name)
		}
		out = append(out, m)
	}
	return out, nil
}
