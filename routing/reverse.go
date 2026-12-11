package routing

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/cakehttp"
)

// ErrNoRoutes is returned by URLFor for a request that did not pass
// through RoutingMiddleware.
var ErrNoRoutes = errors.New("routing: the request has no routes (RoutingMiddleware did not run)")

// ErrNoHost is returned for a URL that is absolute (it has a Scheme, Host
// or Port) when no host is known: the URL has no Host, the match context
// none, and no full base URL is set. gocake never takes the host from the
// request, whose Host header the client chooses.
var ErrNoHost = errors.New("routing: an absolute URL needs a host: set the full base URL (SetFullBaseURL) or give the URL a Host")

// RoutesAttribute is the request attribute under which RoutingMiddleware
// puts the *RouteCollection, so that URLFor can reverse route.
const RoutesAttribute = "routes"

// BaseAttribute is the request attribute holding the path the application
// is mounted under ("/shop" for an application served at /shop/...),
// CakePHP's request `base`. RequestContext writes it before every URL it
// reverse routes, redirect routes included. Nothing in gocake sets it yet:
// an application served under a sub-path sets it on each request in a
// middleware placed before RoutingMiddleware.
const BaseAttribute = "base"

// Match returns the URL of the first route that matches u,
// RouteCollection::match. With a Name, only the route with that Name
// option is tried, with its defaults filling what u leaves out, and its
// URL is returned as the route wrote it. Otherwise the routes are tried by
// their DefaultName, the most specific names first (prefix, plugin,
// controller and action, then with placeholders in their place), each
// name's routes in the order added; the URL has no leading or trailing
// "/" unless it is "/". No match is a *MissingRouteError.
func (c *RouteCollection) Match(u URLArray, ctx MatchContext) (string, error) {
	if u.absolute() && u.Host == "" && ctx.Host == "" {
		return "", ErrNoHost
	}
	if u.Name != "" {
		name := u.Name
		u.Name = ""
		r, ok := c.named[name]
		if !ok {
			return "", &MissingRouteError{URL: name}
		}
		// 'plugin' => null and 'prefix' => false stay in `$url +
		// $route->defaults`, and a route whose defaults set a plugin or
		// prefix then fails its defaults check.
		d := r.Defaults()
		left := (u.NoPlugin && d["plugin"] != "") || (u.NoPrefix && d["prefix"] != "")
		if !left {
			out, ok, err := matchRoute(r, withDefaults(u, r), ctx)
			if err != nil {
				return "", err
			}
			if ok && out != "" {
				return out, nil
			}
		}
		msg := fmt.Sprintf("A named route was found for `%s`, but matching failed. Passed parameters: `%s`.", name, u.describe())
		return "", &MissingRouteError{URL: name, Message: msg}
	}
	for _, name := range routeNames(u) {
		for _, r := range c.table[name] {
			out, ok, err := matchRoute(r, u, ctx)
			if err != nil {
				return "", err
			}
			if ok && out != "" {
				if out == "/" {
					return out, nil
				}
				return strings.Trim(out, "/"), nil
			}
		}
	}
	return "", &MissingRouteError{URL: u.describe()}
}

func matchRoute(r RouteParser, u URLArray, ctx MatchContext) (string, bool, error) {
	if entity, ok := r.(interface {
		MatchEntity(URLArray, MatchContext) (string, bool, error)
	}); ok {
		return entity.MatchEntity(u, ctx)
	}
	path, ok := r.Match(u, ctx)
	return path, ok, nil
}

// withDefaults is `$url + $route->defaults`: the route's defaults and pass
// defaults fill what u does not have, and its methods stand in for none.
func withDefaults(u URLArray, r RouteParser) URLArray {
	d := r.Defaults()
	for key, field := range map[string]*string{"plugin": &u.Plugin, "prefix": &u.Prefix, "controller": &u.Controller, "action": &u.Action} {
		if *field == "" {
			*field = d[key]
		}
		delete(d, key)
	}
	named := make(map[string]string, len(u.Named)+len(d))
	for k, v := range d {
		named[k] = v
	}
	for k, v := range u.Named {
		named[k] = v
	}
	u.Named = named
	if pd := r.Options().PassDefaults; len(pd) > len(u.Pass) {
		u.Pass = append(append([]string(nil), u.Pass...), pd[len(u.Pass):]...)
	}
	if len(u.Methods) == 0 {
		u.Methods = r.Methods()
	}
	return u
}

// routeNames are the route names to try for u, most specific first,
// RouteCollection::_getNames. A placeholder name stands for any value:
// "_controller", "_action", "_plugin", "_prefix".
func routeNames(u URLArray) []string {
	controller, action := strings.ToLower(u.Controller), strings.ToLower(u.Action)
	names := func(pre string) []string {
		return []string{
			pre + controller + ":" + action,
			pre + controller + ":_action",
			pre + "_controller:" + action,
			pre + "_controller:_action",
		}
	}
	var pres []string
	plugin, prefix := strings.ToLower(u.Plugin), strings.ToLower(u.Prefix)
	switch {
	case plugin == "" && prefix == "":
		pres = []string{""}
	case prefix == "":
		pres = []string{plugin + ".", "_plugin."}
	case plugin == "":
		pres = []string{prefix + ":", "_prefix:"}
	default:
		pres = []string{
			prefix + ":" + plugin + ".", prefix + ":_plugin.",
			"_prefix:" + plugin + ".", "_prefix:_plugin.",
		}
	}
	var out []string
	for _, pre := range pres {
		out = append(out, names(pre)...)
	}
	return out
}

// describe renders u for error messages as PHP's json_encode writes the
// URL array: the routing fields that are set (`"plugin":null` and
// `"prefix":false` for NoPlugin and NoPrefix), the passed arguments by
// index, the other elements sorted (a Go map has no insertion order), then
// the special keys. Passed arguments alone are a JSON array, and nothing
// at all is "[]", as for a PHP list. "/" is written "\/" and non-ASCII
// as \u escapes; a string that is not UTF-8 makes the whole text "", as
// json_encode's false does.
func (u URLArray) describe() string {
	type pair struct {
		key string
		val any
	}
	var pairs []pair
	add := func(key string, val any) { pairs = append(pairs, pair{key, val}) }
	for _, f := range [...]struct {
		key, val string
		none     bool
		noneVal  any
	}{
		{"plugin", u.Plugin, u.NoPlugin, nil}, {"prefix", u.Prefix, u.NoPrefix, false},
		{"controller", u.Controller, false, nil}, {"action", u.Action, false, nil},
	} {
		switch {
		case f.val != "":
			add(f.key, f.val)
		case f.none:
			add(f.key, f.noneVal)
		}
	}
	for i, p := range u.Pass {
		add(strconv.Itoa(i), p)
	}
	for _, k := range slices.Sorted(maps.Keys(u.Named)) {
		add(k, u.Named[k])
	}
	if len(u.Query) > 0 {
		var keys []string
		vals := map[string]string{}
		for _, q := range u.Query {
			if _, seen := vals[q.Key]; !seen {
				keys = append(keys, q.Key)
			}
			vals[q.Key] = q.Value
		}
		q := make([]pair, len(keys))
		for i, k := range keys {
			q[i] = pair{k, vals[k]}
		}
		add("?", q)
	}
	for _, f := range [...]struct{ key, val string }{
		{"_ext", u.Ext}, {"_host", u.Host}, {"_scheme", u.Scheme}, {"_base", u.Base},
	} {
		if f.val != "" {
			add(f.key, f.val)
		}
	}
	if u.Port != 0 {
		add("_port", u.Port)
	}
	if len(u.Methods) > 0 {
		add("_method", u.Methods)
	}

	var b strings.Builder
	valid := true
	var write func(v any)
	write = func(v any) {
		switch v := v.(type) {
		case nil:
			b.WriteString("null")
		case bool:
			b.WriteString(strconv.FormatBool(v))
		case int:
			b.WriteString(strconv.Itoa(v))
		case string:
			valid = phpJSONString(&b, v) && valid
		case []string:
			b.WriteByte('[')
			for i, s := range v {
				if i > 0 {
					b.WriteByte(',')
				}
				write(s)
			}
			b.WriteByte(']')
		case []pair:
			b.WriteByte('{')
			for i, p := range v {
				if i > 0 {
					b.WriteByte(',')
				}
				write(p.key)
				b.WriteByte(':')
				write(p.val)
			}
			b.WriteByte('}')
		}
	}
	if len(pairs) == len(u.Pass) {
		write(u.Pass)
	} else {
		write(pairs)
	}
	if !valid {
		return ""
	}
	return b.String()
}

// phpJSONString writes s as PHP's json_encode writes a string with no
// flags: quotes and backslashes escaped, "/" as "\/", \b \f \n \r \t,
// other control characters and every non-ASCII character as a \u escape
// of four hex digits (a surrogate pair beyond the BMP); "<", ">" and "&" as they are. It reports
// false for a string that is not valid UTF-8.
func phpJSONString(b *strings.Builder, s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '/':
			b.WriteString(`\/`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			switch {
			case r < 0x20 || (r > 0x7f && r < 0x10000):
				fmt.Fprintf(b, `\u%04x`, r)
			case r >= 0x10000:
				r1, r2 := utf16.EncodeRune(r)
				fmt.Fprintf(b, `\u%04x\u%04x`, r1, r2)
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return true
}

// URL returns the URL for u, Router::url with an array, in the request
// context ctx (RequestContext; the zero MatchContext outside a request).
//
// Without a Name, u is completed from the current request's parameters
// (ctx.Params): with neither Action nor another Controller, the current
// action; the current prefix unless u has a Prefix or NoPrefix; the
// current plugin and controller unless u has them (or NoPlugin); action
// "index" otherwise. The extension is not carried over. The URL is a
// path that starts with "/" (ctx.Base in front), absolute with
// FullBaseURL when u.Full is set, and ends with the Fragment.
//
// A URL with a Scheme, Host or Port is absolute: what it leaves out comes
// from ctx and, when ctx has no host, from FullBaseURL, whose path then
// goes before the route's path. Without either the error is ErrNoHost.
// No route matching is a *MissingRouteError.
func (c *RouteCollection) URL(u URLArray, ctx MatchContext) (string, error) {
	if ctx.Request != nil && reflect.ValueOf(u).IsZero() {
		return ctx.StringURL("", false), nil
	}
	if u.Path != "" {
		var err error
		u, err = expandRoutePath(u)
		if err != nil {
			return "", err
		}
	}
	if u.HTTPS != nil {
		u.Scheme = "http"
		if *u.HTTPS {
			u.Scheme = "https"
		}
	}
	if u.NoBase {
		ctx.Base = ""
		u.Base = ""
	}
	params := ctx.Params
	if params == nil {
		params = &Params{Action: "index"}
	}
	frag := ""
	if u.Fragment != "" {
		frag = "#" + u.Fragment
	}
	full := u.Full
	u.Fragment, u.Full = "", false

	if len(c.filters) > 0 {
		var err error
		u, err = c.filterURL(u, ctx.Request)
		if err != nil {
			return "", err
		}
	}
	if u.Name == "" {
		if u.Action == "" && (u.Controller == "" || u.Controller == params.Controller) {
			u.Action = params.Action
		}
		if u.Prefix == "" && !u.NoPrefix {
			u.Prefix = params.Prefix
		}
		if u.Plugin == "" && !u.NoPlugin {
			u.Plugin = params.Plugin
		}
		if u.Controller == "" {
			u.Controller = params.Controller
		}
		if u.Action == "" {
			u.Action = "index"
		}
	}
	if ctx.Host == "" {
		if base, ok := fullBaseParts(); ok {
			ctx.Scheme, ctx.Host, ctx.Port = base.scheme, base.host, base.port
			if u.absolute() && u.Host == "" && u.Base == "" && ctx.Base == "" && !u.NoBase {
				u.Base = base.path
			}
		}
	}
	ctx.Params = params

	out, err := c.Match(u, ctx)
	if err != nil {
		return "", err
	}
	return URL(out, full) + frag, nil
}

// RequestContext is the reverse routing context of req, what
// Router::setRequest keeps: its routing parameters. Unlike CakePHP it
// takes no scheme, host or port from the request: RouteCollection.URL
// takes them from FullBaseURL. The base directory is the request's
// BaseAttribute.
func RequestContext(req *cakehttp.ServerRequest) MatchContext {
	ctx := MatchContext{Request: req}
	if base, ok := req.Attribute(BaseAttribute); ok {
		ctx.Base, _ = base.(string)
	}
	if p, ok := RequestParams(req); ok {
		ctx.Params = p
	}
	return ctx
}

// absolute reports whether u is an absolute URL: it has a Host, Scheme or
// Port (Full alone prefixes FullBaseURL instead).
func (u URLArray) absolute() bool {
	return u.Host != "" || u.Scheme != "" || u.Port != 0
}

// baseParts are FullBaseURL taken apart.
type baseParts struct {
	scheme, host, path string
	port               int
}

// fullBaseParts returns the parts of FullBaseURL; ok is false when none
// is set.
func fullBaseParts() (baseParts, bool) {
	base := FullBaseURL()
	if base == "" {
		return baseParts{}, false
	}
	var b baseParts
	var rest string
	b.scheme, rest, _ = strings.Cut(base, "://")
	hostport, path, hasPath := strings.Cut(rest, "/")
	if hasPath {
		b.path = "/" + path
	}
	b.host = hostport
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		b.host = h
		if strings.Contains(h, ":") {
			b.host = "[" + h + "]" // an IPv6 address keeps its brackets
		}
		if n, err := strconv.Atoi(p); err == nil {
			b.port = n
		}
	}
	return b, true
}

// URLFor returns the URL for u from within a request, Router::url with an
// array: it reverse routes with the collection RoutingMiddleware put on
// req, in RequestContext(req). A request that did not pass through
// RoutingMiddleware has no routes: the error is ErrNoRoutes.
func URLFor(req *cakehttp.ServerRequest, u URLArray) (string, error) {
	v, _ := req.Attribute(RoutesAttribute)
	c, ok := v.(*RouteCollection)
	if !ok || c == nil {
		return "", ErrNoRoutes
	}
	return c.URL(u, RequestContext(req))
}
