package routing

// PluginShortRoute dispatches a plugin's short URL to its namesake controller.
type PluginShortRoute struct{ *InflectedRoute }

// PluginShortRouteClass constructs an inflected plugin shortcut.
func PluginShortRouteClass(template string, defaults map[string]string, opts RouteOptions) (RouteParser, error) {
	r, err := NewRoute(template, defaults, opts)
	if err != nil {
		return nil, err
	}
	return &PluginShortRoute{&InflectedRoute{r}}, nil
}

// Parse uses the inflected plugin name as the controller.
func (r *PluginShortRoute) Parse(path, method string) (*Params, error) {
	p, err := r.InflectedRoute.Parse(path, method)
	if p != nil {
		p.Controller = p.Plugin
		p.Route = r
	}
	return p, err
}

// Match generates a shortcut when the controller belongs at the plugin root.
func (r *PluginShortRoute) Match(u URLArray, ctx MatchContext) (string, bool) {
	if u.Controller != "" && u.Plugin != "" && u.Controller != u.Plugin {
		return "", false
	}
	defaults := r.Defaults()
	defaults["controller"] = u.Controller
	return r.matchInflected(u, ctx, defaults)
}
