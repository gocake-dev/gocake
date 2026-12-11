package routing

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// CreateRouteBuilder opens a builder with this router's current defaults.
func (c *RouteCollection) CreateRouteBuilder(path string) *RouteBuilder {
	b := NewRouteBuilder(c, path, nil).SetExtensions(c.defaultExtensions...)
	if c.defaultClass != nil {
		b.SetRouteClass(c.defaultClass)
	}
	return b
}

// SetDefaultRouteClass selects the class used by future builders.
func (c *RouteCollection) SetDefaultRouteClass(class RouteClass) { c.defaultClass = class }

// SetDefaultExtensions selects extensions for future builders.
func (c *RouteCollection) SetDefaultExtensions(exts []string, merge bool) {
	if !merge {
		c.defaultExtensions = nil
	}
	for _, ext := range exts {
		if !slices.Contains(c.defaultExtensions, ext) {
			c.defaultExtensions = append(c.defaultExtensions, ext)
		}
	}
}

// RouterExtensions returns both the configured defaults and extensions of connected routes.
func (c *RouteCollection) RouterExtensions() []string {
	out := slices.Clone(c.defaultExtensions)
	for _, ext := range c.extensions {
		if !slices.Contains(out, ext) {
			out = append(out, ext)
		}
	}
	return out
}

// RouteExists checks whether the destination has a matching route.
func (c *RouteCollection) RouteExists(u URLArray, ctx MatchContext) (bool, error) {
	_, err := c.URL(u, ctx)
	var missing *MissingRouteError
	if errors.As(err, &missing) {
		return false, nil
	}
	return err == nil, err
}

// URLFilter changes a URL before dispatch defaults are filled in.
type URLFilter func(URLArray, *cakehttp.ServerRequest) (URLArray, error)

// AddURLFilter registers a URL filter at startup.
func (c *RouteCollection) AddURLFilter(f URLFilter) { c.filters = append(c.filters, f) }

func (c *RouteCollection) filterURL(u URLArray, req *cakehttp.ServerRequest) (URLArray, error) {
	u.Named = maps.Clone(u.Named)
	u.Pass = slices.Clone(u.Pass)
	u.Methods = slices.Clone(u.Methods)
	u.Query = slices.Clone(u.Query)
	for _, f := range c.filters {
		var err error
		u, err = f(u, req)
		if err != nil {
			pc := reflect.ValueOf(f).Pointer()
			file, line := runtime.FuncForPC(pc).FileLine(pc)
			return URLArray{}, fmt.Errorf("URL filter defined in %s on line %d could not be applied. The filter failed with: %w", file, line, err)
		}
	}
	return u, nil
}

// StringURL resolves a string target against the request base, or returns the current URL for an empty target.
func (ctx MatchContext) StringURL(target string, full bool) string {
	if target == "" {
		target = "/"
		if ctx.Request != nil {
			target = ctx.Request.RequestTarget()
		}
	} else if externalTarget(target) {
		return target
	}
	return URL(strings.TrimRight(ctx.Base, "/")+"/"+strings.TrimLeft(target, "/"), full)
}

// NormalizeURL normalizes a path or a routed destination relative to the request base.
func (c *RouteCollection) NormalizeURL(target any, ctx MatchContext) (string, error) {
	var path string
	switch v := target.(type) {
	case URLArray:
		var err error
		path, err = c.URL(v, ctx)
		if err != nil {
			return "", err
		}
	case string:
		path = v
	default:
		return "", fmt.Errorf("%w: unsupported URL type %T", ErrInvalidRoute, target)
	}
	if hasScheme(path) {
		return path, nil
	}
	return Normalize(strings.TrimPrefix(path, ctx.Base)), nil
}

// PathURL generates the URL for a short route path with additional parameters.
func (c *RouteCollection) PathURL(path string, u URLArray, ctx MatchContext) (string, error) {
	u.Path = path
	return c.URL(u, ctx)
}

func expandRoutePath(u URLArray) (URLArray, error) {
	if u.Plugin != "" || u.NoPlugin || u.Prefix != "" || u.NoPrefix || u.Controller != "" || u.Action != "" {
		return URLArray{}, fmt.Errorf("%w: dispatch fields cannot be used when defining route targets with a string route path", ErrInvalidRoute)
	}
	p, err := ParseRoutePath(u.Path)
	if err != nil {
		return URLArray{}, err
	}
	u.Path = ""
	u.Plugin, u.Prefix, u.Controller, u.Action = p.Plugin, p.Prefix, p.Controller, p.Action
	u.NoPlugin, u.NoPrefix = p.Plugin == "", p.Prefix == ""
	if len(p.Pass) > len(u.Pass) {
		u.Pass = append(slices.Clone(u.Pass), p.Pass[len(u.Pass):]...)
	} else {
		u.Pass = slices.Clone(u.Pass)
	}
	if p.Named != nil {
		maps.Copy(p.Named, u.Named)
		u.Named = p.Named
	} else if u.Named != nil {
		u.Named = maps.Clone(u.Named)
	}
	if u.Ext == "" {
		u.Ext = p.Ext
	}
	return u, nil
}
