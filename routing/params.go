package routing

import (
	"net/url"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Params are the routing parameters of a request, CakePHP's `params`
// request attribute: where the request goes (plugin, prefix, controller,
// action), the passed arguments, and the other placeholders and defaults
// of the route that matched.
type Params struct {
	Plugin     string
	Prefix     string
	Controller string
	Action     string
	// Pass holds the passed arguments: the route's pass defaults, the
	// segments of a greedy `*`, the rest of the path for `**`, and named
	// placeholders listed in RouteOptions.Pass (first).
	Pass []string
	// Named holds the placeholders and defaults that are not one of the
	// fields above (an `{id}`, a custom default, `_name`).
	Named map[string]string
	// Ext is the file extension parsed off the path ("json"), CakePHP's
	// `_ext`; "" when there was none.
	Ext string
	// Query is the parsed query string, nil when the URL has none
	// (CakePHP's `?` key).
	Query url.Values
	// MatchedRoute is the template of the route that matched.
	MatchedRoute string
	// Route is the route that matched.
	Route RouteParser
	// Middleware names the scoped middleware of the matched route,
	// CakePHP's `_middleware`; RoutingMiddleware runs it.
	Middleware []string
}

// Get returns the parameter name: one of plugin, prefix, controller,
// action and _ext, or a named parameter.
func (p *Params) Get(name string) (string, bool) {
	switch name {
	case "plugin":
		return p.Plugin, p.Plugin != ""
	case "prefix":
		return p.Prefix, p.Prefix != ""
	case "controller":
		return p.Controller, p.Controller != ""
	case "action":
		return p.Action, p.Action != ""
	case "_ext":
		return p.Ext, p.Ext != ""
	}
	v, ok := p.Named[name]
	return v, ok
}

// set stores a parameter by its CakePHP key.
func (p *Params) set(name, value string) {
	switch name {
	case "plugin":
		p.Plugin = value
	case "prefix":
		p.Prefix = value
	case "controller":
		p.Controller = value
	case "action":
		p.Action = value
	case "_ext":
		p.Ext = value
	default:
		if p.Named == nil {
			p.Named = map[string]string{}
		}
		p.Named[name] = value
	}
}

// ParamsAttribute is the request attribute that holds the *Params.
const ParamsAttribute = "params"

// RouteAttribute is the request attribute that holds the matched RouteParser.
const RouteAttribute = "route"

// RequestParams returns the routing parameters that RoutingMiddleware put
// on req.
func RequestParams(req *cakehttp.ServerRequest) (*Params, bool) {
	v, ok := req.Attribute(ParamsAttribute)
	if !ok {
		return nil, false
	}
	p, ok := v.(*Params)
	return p, ok && p != nil
}
