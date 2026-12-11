package routing

import (
	"errors"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// RoutingMiddleware parses each request with the collection and puts the
// *Params on it (RequestParams reads them back) and the matched route
// under RouteAttribute, CakePHP's RoutingMiddleware. The collection
// itself goes under RoutesAttribute, for URLFor. Parameters already on
// the request that the route does not set are kept (a CSRF token, a
// prefix), as `Router::parseRequest($request) + $params` does. A request
// that already carries a controller is passed on as it is. A path no route matches ends the request with a
// *MissingRouteError (404). The scoped middleware of the route that
// matched (RouteBuilder.ApplyMiddleware) runs next, in order, before the
// rest of the queue.
type RoutingMiddleware struct {
	routes *RouteCollection
}

// NewRoutingMiddleware returns the middleware for routes.
func NewRoutingMiddleware(routes *RouteCollection) *RoutingMiddleware {
	return &RoutingMiddleware{routes: routes}
}

// RoutingApplication connects an application's routes at startup.
type RoutingApplication interface {
	Routes(*RouteBuilder)
}

// LoadRoutes connects app's routes followed by its enabled plugin routes into
// routes (allocating a new RouteCollection when routes is nil) and returns it.
func LoadRoutes(routes *RouteCollection, app RoutingApplication) *RouteCollection {
	if routes == nil {
		routes = NewRouteCollection()
	}
	builder := routes.CreateRouteBuilder("/")
	app.Routes(builder)
	if plugins, ok := app.(core.PluginApplication); ok {
		PluginRoutes(plugins.Plugins(), builder)
	}
	return routes
}

// Process routes the request.
func (m *RoutingMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	req = req.WithAttribute(RoutesAttribute, m.routes)
	existing, ok := RequestParams(req)
	if ok && existing.Controller != "" {
		return next.Handle(req)
	}
	params, err := m.routes.ParseRequest(req)
	if err != nil {
		var redirect *RedirectError
		if errors.As(err, &redirect) {
			response := cakehttp.NewResponse().SetStatus(redirect.Status).SetLocation(redirect.Location)
			for k, values := range redirect.Headers {
				for _, value := range values {
					response.Header().Add(k, value)
				}
			}
			return response, nil
		}
		return nil, err
	}
	if ok {
		keepEarlier(params, existing)
	}
	req = req.WithAttribute(ParamsAttribute, params).WithAttribute(RouteAttribute, params.Route)
	if len(params.Middleware) == 0 {
		return next.Handle(req)
	}
	scoped, err := m.routes.Middleware(params.Middleware)
	if err != nil {
		return nil, err
	}
	return cakehttp.NewMiddlewareQueue(scoped...).Run(req, next)
}

// keepEarlier copies into params the parameters of earlier that the route
// did not set: PHP's array union, where the parsed keys win. A routing
// field the route left "" counts as unset unless the route has a default
// for it (PHP's null default is a key, which the union keeps).
func keepEarlier(params, earlier *Params) {
	var defaults map[string]string
	if params.Route != nil {
		defaults = params.Route.Defaults()
	}
	for _, k := range []string{"plugin", "prefix", "controller", "action", "_ext"} {
		v, set := earlier.Get(k)
		if !set {
			continue
		}
		if _, parsed := params.Get(k); parsed {
			continue
		}
		if _, hasDefault := defaults[k]; hasDefault {
			continue
		}
		params.set(k, v)
	}
	for k, v := range earlier.Named {
		if _, set := params.Named[k]; !set {
			params.set(k, v)
		}
	}
}
