package routing

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Short route paths use ASCII identifiers, even when parameter values are quoted.
var routePathPattern = regexp.MustCompile(`^(?:([A-Za-z0-9]+(?:/[A-Za-z0-9]+)*)\.)?(?:([A-Za-z0-9]+(?:/[A-Za-z0-9]+)*)/)?([A-Za-z0-9]+)::([A-Za-z0-9_]+)((?:/(?:[A-Za-z][A-Za-z0-9_-]*=)?(?:[A-Za-z0-9_=-]+|["'][^'"]+['"]))+/?)?$`)
var routeParamKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseRoutePath parses a short target such as Blog.Admin/Articles::view/2.
func ParseRoutePath(path string) (URLArray, error) {
	m := routePathPattern.FindStringSubmatch(path)
	if m == nil {
		return URLArray{}, fmt.Errorf("%w: Could not parse a string route path `%s`", ErrInvalidRoute, path)
	}
	u := URLArray{Plugin: m[1], Prefix: m[2], Controller: m[3], Action: m[4]}
	if m[5] == "" {
		return u, nil
	}
	fields := u.routingFields()
	for _, arg := range strings.Split(strings.Trim(m[5], "/"), "/") {
		key, val, ok := strings.Cut(arg, "=")
		if !ok {
			u.Pass = append(u.Pass, arg)
			continue
		}
		if !routeParamKey.MatchString(key) {
			return URLArray{}, fmt.Errorf("%w: Param key `%s` is not valid in route path `%s`", ErrInvalidRoute, key, path)
		}
		val = strings.Trim(val, "'\"")
		if f := fields[key]; f != nil {
			*f = val
			continue
		}
		if u.Named == nil {
			u.Named = map[string]string{}
		}
		u.Named[key] = val
	}
	return u, nil
}

// ConnectPath connects a template to a short string target.
func (b *RouteBuilder) ConnectPath(template, target string, opts RouteOptions) RouteParser {
	u, err := ParseRoutePath(target)
	if err != nil {
		panic(err)
	}
	d := u.Named
	if d == nil {
		d = map[string]string{}
	}
	for key, f := range u.routingFields() {
		if *f != "" {
			d[key] = *f
		}
	}
	opts.PassDefaults = u.Pass
	return b.Connect(template, d, opts)
}

// Method connects a route for one HTTP method to a defaults map or a short string target.
// Matching CakePHP's RouteBuilder::_methodRoute, the builder's extensions and middleware take
// precedence over SetOptions' defaults when not explicitly set on opts.
func (b *RouteBuilder) Method(method, template string, target any, opts RouteOptions) RouteParser {
	opts.Methods = []string{method}
	if opts.Extensions == nil {
		if len(b.extensions) > 0 {
			opts.Extensions = slices.Clone(b.extensions)
		} else {
			opts.Extensions = []string{}
		}
	}
	if opts.Middleware == nil {
		if len(b.middleware) > 0 {
			opts.Middleware = slices.Clone(b.middleware)
		} else {
			opts.Middleware = []string{}
		}
	}
	switch v := target.(type) {
	case string:
		return b.ConnectPath(template, v, opts)
	case map[string]string:
		return b.Connect(template, v, opts)
	case nil:
		return b.Connect(template, nil, opts)
	default:
		panic(fmt.Errorf("%w: unsupported method route target %T", ErrInvalidRoute, target))
	}
}

// URLArrayFromPath combines a short target with additional URL parameters,
// giving the caller's values precedence over the short path's (CakePHP's unwrapShortString).
func URLArrayFromPath(path string, params URLArray) (URLArray, error) {
	params.Path = path
	return expandRoutePath(params)
}
