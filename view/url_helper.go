package view

import (
	"fmt"
	"html"
	"io/fs"
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

// AssetURLBuilder is the strategy interface UrlHelper uses to build asset
// URLs (CakePHP's assetUrlClassName). By default it uses routing.Asset.
type AssetURLBuilder interface {
	ImageURL(path string, o routing.AssetURLOptions) string
	CSSURL(path string, o routing.AssetURLOptions) string
	ScriptURL(path string, o routing.AssetURLOptions) string
	URL(path string, o routing.AssetURLOptions) string
	Webroot(file, theme string) string
	Timestamp(path string, mode routing.AssetTimestampMode) string
}

// UrlHelper generates route and asset URLs, CakePHP's UrlHelper.
type UrlHelper struct {
	*BaseHelper
	routes *routing.RouteCollection
	asset  AssetURLBuilder
}

// NewUrlHelper constructs a UrlHelper bound to v with optional config.
// Supported config keys:
//   - "routes": *routing.RouteCollection (overrides request-attached routes)
//   - "assetBuilder": AssetURLBuilder (custom asset URL builder)
//   - "webrootFS": fs.FS (webroot file system for timestamp/theme probing)
//   - "config": *core.Configure
//   - "plugins": *core.PluginCollection
func NewUrlHelper(v *View, config ...map[string]any) *UrlHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	h := &UrlHelper{
		BaseHelper: NewBaseHelper(v, nil, cfg),
	}
	if cfg != nil {
		if rc, ok := cfg["routes"].(*routing.RouteCollection); ok {
			h.routes = rc
		}
		if ab, ok := cfg["assetBuilder"].(AssetURLBuilder); ok {
			h.asset = ab
		}
	}
	return h
}

// SetRoutes attaches a RouteCollection to UrlHelper for reverse routing.
func (h *UrlHelper) SetRoutes(routes *routing.RouteCollection) *UrlHelper {
	h.routes = routes
	return h
}

// SetAssetBuilder sets a custom AssetURLBuilder (CakePHP's assetUrlClassName).
func (h *UrlHelper) SetAssetBuilder(b AssetURLBuilder) *UrlHelper {
	h.asset = b
	return h
}

func (h *UrlHelper) assetBuilder() AssetURLBuilder {
	if h.asset != nil {
		return h.asset
	}
	a := routing.Asset{}
	if h.view != nil {
		a.Request = h.view.request
		if h.view.templates != nil && h.view.templates.plugins != nil {
			a.Plugins = h.view.templates.plugins
		}
	}
	if fsys, ok := h.GetConfig("webrootFS").(fs.FS); ok {
		a.Files = fsys
	}
	if cfg, ok := h.GetConfig("config").(*core.Configure); ok {
		a.Config = cfg
	}
	if pl, ok := h.GetConfig("plugins").(*core.PluginCollection); ok {
		a.Plugins = pl
	}
	return a
}

// BuildOptions configures UrlHelper.Build and BuildFromPath.
type BuildOptions struct {
	FullBase bool
	// Escape defaults to true when EscapeSet is false; use Escape: false (via
	// map or BuildWithOptions) to disable HTML-escaping.
	Escape *bool
}

func parseBuildOptions(opts map[string]any) (fullBase bool, escape bool) {
	escape = true
	if opts == nil {
		return false, true
	}
	if fb, ok := opts["fullBase"].(bool); ok {
		fullBase = fb
	}
	if e, ok := opts["escape"].(bool); ok {
		escape = e
	}
	return fullBase, escape
}

// Build generates a URL from target (string, routing.URLArray, map[string]any,
// or nil for the current request), escaping HTML entities by default,
// UrlHelper::build.
func (h *UrlHelper) Build(target any, opts ...map[string]any) (string, error) {
	var optMap map[string]any
	if len(opts) > 0 {
		optMap = opts[0]
	}
	fullBase, escape := parseBuildOptions(optMap)

	var req = h.request()
	var u string
	var err error

	switch t := target.(type) {
	case nil:
		if req != nil {
			u = routing.RequestContext(req).StringURL(req.RequestTarget(), fullBase)
		} else {
			u = routing.URL("/", fullBase)
		}
	case string:
		if t == "" {
			if req != nil {
				u = routing.RequestContext(req).StringURL(req.RequestTarget(), fullBase)
			} else {
				u = routing.URL("/", fullBase)
			}
		} else if req != nil {
			u = routing.RequestContext(req).StringURL(t, fullBase)
		} else {
			u = routing.URL(t, fullBase)
		}
	case routing.URLArray:
		if fullBase {
			t.Full = true
		}
		u, err = h.reverseURL(t)
	case *routing.URLArray:
		if t == nil {
			u = routing.URL("/", fullBase)
		} else {
			cp := *t
			if fullBase {
				cp.Full = true
			}
			u, err = h.reverseURL(cp)
		}
	case map[string]any:
		ua := mapToURLArray(t)
		if fullBase {
			ua.Full = true
		}
		u, err = h.reverseURL(ua)
	default:
		return "", fmt.Errorf("url: unsupported target type %T", target)
	}
	if err != nil {
		return "", err
	}
	if escape {
		return html.EscapeString(u), nil
	}
	return u, nil
}

// BuildFromPath generates a URL from a CakePHP route path string such as
// "Articles::view" or "Admin/Articles::edit", UrlHelper::buildFromPath.
func (h *UrlHelper) BuildFromPath(routePath string, params map[string]any, opts ...map[string]any) (string, error) {
	var optMap map[string]any
	if len(opts) > 0 {
		optMap = opts[0]
	}
	fullBase, escape := parseBuildOptions(optMap)
	ua := mapToURLArray(params)
	if fullBase {
		ua.Full = true
	}
	rc := h.routeCollection()
	if rc == nil {
		return "", fmt.Errorf("url: no route collection available for path %q", routePath)
	}
	ctx := routing.MatchContext{}
	if req := h.request(); req != nil {
		ctx = routing.RequestContext(req)
	}
	u, err := rc.PathURL(routePath, ua, ctx)
	if err != nil {
		return "", err
	}
	if escape {
		return html.EscapeString(u), nil
	}
	return u, nil
}

func (h *UrlHelper) request() *cakehttp.ServerRequest {
	if h.view == nil {
		return nil
	}
	return h.view.request
}

func (h *UrlHelper) routeCollection() *routing.RouteCollection {
	if h.routes != nil {
		return h.routes
	}
	if req := h.request(); req != nil {
		if raw, ok := req.Attribute("routes"); ok {
			if rc, ok := raw.(*routing.RouteCollection); ok {
				return rc
			}
		}
	}
	return nil
}

func (h *UrlHelper) reverseURL(ua routing.URLArray) (string, error) {
	if h.routes != nil {
		ctx := routing.MatchContext{}
		if req := h.request(); req != nil {
			ctx = routing.RequestContext(req)
		}
		return h.routes.URL(ua, ctx)
	}
	if req := h.request(); req != nil {
		return routing.URLFor(req, ua)
	}
	return "", fmt.Errorf("url: no routes configured to reverse %+v", ua)
}

func mapToURLArray(m map[string]any) routing.URLArray {
	var u routing.URLArray
	if m == nil {
		return u
	}
	for k, v := range m {
		switch k {
		case "controller":
			u.Controller, _ = v.(string)
		case "action":
			u.Action, _ = v.(string)
		case "plugin":
			if b, ok := v.(bool); ok && !b {
				u.NoPlugin = true
			} else if s, ok := v.(string); ok {
				u.Plugin = s
			}
		case "prefix":
			if b, ok := v.(bool); ok && !b {
				u.NoPrefix = true
			} else if s, ok := v.(string); ok {
				u.Prefix = s
			}
		case "_name":
			u.Name, _ = v.(string)
		case "_path":
			u.Path, _ = v.(string)
		case "_ext":
			u.Ext, _ = v.(string)
		case "_full":
			u.Full, _ = v.(bool)
		case "_scheme":
			u.Scheme, _ = v.(string)
		case "_host":
			u.Host, _ = v.(string)
		case "_port":
			if p, ok := v.(int); ok {
				u.Port = p
			}
		case "_base":
			if b, ok := v.(bool); ok && !b {
				u.NoBase = true
			}
		case "#":
			u.Fragment, _ = v.(string)
		case "?":
			switch q := v.(type) {
			case []routing.QueryParam:
				u.Query = append(u.Query, q...)
			case map[string]any:
				for _, qk := range slices.Sorted(maps.Keys(q)) {
					u.Query = append(u.Query, routing.QueryParam{Key: qk, Value: fmt.Sprint(q[qk])})
				}
			case map[string]string:
				for _, qk := range slices.Sorted(maps.Keys(q)) {
					u.Query = append(u.Query, routing.QueryParam{Key: qk, Value: q[qk]})
				}
			}
		case "pass":
			if ps, ok := v.([]string); ok {
				u.Pass = append(u.Pass, ps...)
			} else if pa, ok := v.([]any); ok {
				for _, item := range pa {
					u.Pass = append(u.Pass, fmt.Sprint(item))
				}
			}
		default:
			if u.Named == nil {
				u.Named = map[string]string{}
			}
			u.Named[k] = fmt.Sprint(v)
		}
	}
	return u
}

func (h *UrlHelper) toAssetOpts(opts map[string]any) routing.AssetURLOptions {
	var o routing.AssetURLOptions
	if h.view != nil {
		o.Theme = h.view.theme
	}
	if opts == nil {
		return o
	}
	if theme, ok := opts["theme"].(string); ok {
		o.Theme = theme
	}
	if pp, ok := opts["pathPrefix"].(string); ok {
		o.PathPrefix = &pp
	}
	if ext, ok := opts["ext"].(string); ok {
		o.Ext = &ext
	}
	if pl, ok := opts["plugin"].(bool); ok && !pl {
		o.NoPlugin = true
	}
	switch fb := opts["fullBase"].(type) {
	case bool:
		o.Full = fb
	case string:
		o.FullBase = fb
	}
	switch ts := opts["timestamp"].(type) {
	case bool:
		if ts {
			o.Timestamp = routing.TimestampDebug
		} else {
			o.Timestamp = routing.TimestampOff
		}
	case string:
		if ts == "force" {
			o.Timestamp = routing.TimestampForce
		}
	case routing.AssetTimestampMode:
		o.Timestamp = ts
	}
	return o
}

// Image returns the escaped URL for an image asset, UrlHelper::image.
func (h *UrlHelper) Image(path string, opts ...map[string]any) string {
	var m map[string]any
	if len(opts) > 0 {
		m = opts[0]
	}
	return html.EscapeString(h.assetBuilder().ImageURL(path, h.toAssetOpts(m)))
}

// CSS returns the escaped URL for a stylesheet asset, UrlHelper::css.
func (h *UrlHelper) CSS(path string, opts ...map[string]any) string {
	var m map[string]any
	if len(opts) > 0 {
		m = opts[0]
	}
	return html.EscapeString(h.assetBuilder().CSSURL(path, h.toAssetOpts(m)))
}

// Script returns the escaped URL for a JavaScript asset, UrlHelper::script.
func (h *UrlHelper) Script(path string, opts ...map[string]any) string {
	var m map[string]any
	if len(opts) > 0 {
		m = opts[0]
	}
	return html.EscapeString(h.assetBuilder().ScriptURL(path, h.toAssetOpts(m)))
}

// AssetURL returns the escaped URL for a general asset, UrlHelper::assetUrl.
func (h *UrlHelper) AssetURL(path string, opts ...map[string]any) string {
	var m map[string]any
	if len(opts) > 0 {
		m = opts[0]
	}
	return html.EscapeString(h.assetBuilder().URL(path, h.toAssetOpts(m)))
}

// AssetTimestamp appends a modification timestamp query param to path,
// UrlHelper::assetTimestamp.
func (h *UrlHelper) AssetTimestamp(path string, timestamp ...any) string {
	mode := routing.TimestampDefault
	if len(timestamp) > 0 {
		switch ts := timestamp[0].(type) {
		case bool:
			if ts {
				mode = routing.TimestampDebug
			} else {
				mode = routing.TimestampOff
			}
		case string:
			if ts == "force" {
				mode = routing.TimestampForce
			}
		case routing.AssetTimestampMode:
			mode = ts
		}
	}
	return html.EscapeString(h.assetBuilder().Timestamp(path, mode))
}

// Webroot returns the webroot path for file (respecting the view's theme),
// UrlHelper::webroot.
func (h *UrlHelper) Webroot(file string) string {
	theme := ""
	if h.view != nil {
		theme = h.view.theme
	}
	return html.EscapeString(h.assetBuilder().Webroot(file, theme))
}
