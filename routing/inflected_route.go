package routing

import (
	"github.com/gocake-dev/gocake/utility"
	"maps"
	"strings"
)

// InflectedRoute translates underscored controller and plugin names.
type InflectedRoute struct{ *Route }

// InflectedRouteClass constructs a route for applications using underscored paths.
func InflectedRouteClass(template string, d map[string]string, o RouteOptions) (RouteParser, error) {
	r, err := NewRoute(template, d, o)
	if err != nil {
		return nil, err
	}
	return &InflectedRoute{r}, nil
}

// Parse camelizes controller and plugin names while preserving the action.
func (r *InflectedRoute) Parse(path, method string) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if p == nil || err != nil {
		return p, err
	}
	p.Route = r
	if !phpEmpty(p.Controller) {
		p.Controller = utility.Camelize(p.Controller, "_")
	}
	if !phpEmpty(p.Plugin) {
		parts := strings.SplitN(p.Plugin, "/", 2)
		for i, v := range parts {
			parts[i] = utility.Camelize(v, "_")
		}
		p.Plugin = strings.Join(parts, "/")
	}
	return p, nil
}

// Match generates underscored controller and plugin segments.
func (r *InflectedRoute) Match(u URLArray, ctx MatchContext) (string, bool) {
	return r.matchInflected(u, ctx, maps.Clone(r.defaults))
}
func (r *InflectedRoute) matchInflected(u URLArray, ctx MatchContext, defaults map[string]string) (string, bool) {
	m := newMatchURL(u)
	for _, key := range []string{"controller", "plugin"} {
		if !phpEmpty(defaults[key]) {
			defaults[key] = utility.Underscore(defaults[key])
		}
		if !phpEmpty(m.vals[key]) {
			m.vals[key] = utility.Underscore(m.vals[key])
		}
	}
	return r.match(m, u, ctx, defaults)
}
