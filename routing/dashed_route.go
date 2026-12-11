package routing

import (
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// DashedRoute is a Route whose URLs use dashed names: "/my-posts/my-view"
// reaches controller MyPosts and action myView. It ports CakePHP's
// DashedRoute for parsing.
type DashedRoute struct {
	*Route
}

// NewDashedRoute compiles a DashedRoute.
func NewDashedRoute(template string, defaults map[string]string, opts RouteOptions) (*DashedRoute, error) {
	r, err := NewRoute(template, defaults, opts)
	if err != nil {
		return nil, err
	}
	return &DashedRoute{Route: r}, nil
}

// DashedRouteClass makes a *DashedRoute; CakePHP applications set it as
// the route class of their routes.
func DashedRouteClass(template string, defaults map[string]string, opts RouteOptions) (RouteParser, error) {
	r, err := NewDashedRoute(template, defaults, opts)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Parse parses as Route does, then camelizes the controller and plugin
// ("my-posts" is MyPosts, "vendor/my-plugin" is Vendor/MyPlugin) and turns
// the action into a variable name ("my-view" is myView). Defaults are
// inflected too.
func (r *DashedRoute) Parse(path, method string) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if p == nil || err != nil {
		return p, err
	}
	p.Route = r
	if !phpEmpty(p.Controller) {
		p.Controller = utility.Camelize(p.Controller, "-")
	}
	if !phpEmpty(p.Plugin) {
		p.Plugin = camelizePlugin(p.Plugin)
	}
	if !phpEmpty(p.Action) {
		p.Action = utility.Variable(strings.ReplaceAll(p.Action, "-", "_"))
	}
	return p, nil
}

// camelizePlugin camelizes a plugin name and, separately, its vendor.
func camelizePlugin(plugin string) string {
	plugin = strings.ReplaceAll(plugin, "-", "_")
	vendor, name, ok := strings.Cut(plugin, "/")
	if !ok {
		return utility.Camelize(plugin, "_")
	}
	return utility.Camelize(vendor, "_") + "/" + utility.Camelize(name, "_")
}

// phpEmpty is PHP's empty() for a string: "" and "0".
func phpEmpty(s string) bool { return s == "" || s == "0" }
