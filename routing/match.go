package routing

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// URLArray is what reverse routing turns into a URL, CakePHP's URL array
// (`['controller' => 'Articles', 'action' => 'view', 5, '?' => [...]]`).
// An empty Plugin, Prefix, Controller or Action is unset, as PHP's null.
type URLArray struct {
	// Path specifies a short route target. Its dispatch fields cannot be overridden.
	Path string
	// HTTPS selects the URL scheme when set.
	HTTPS *bool
	// NoBase omits the request base directory.
	NoBase bool
	// Entity supplies missing placeholders on an EntityRoute.
	Entity     any
	Plugin     string
	Prefix     string
	Controller string
	Action     string
	// Pass are the passed arguments, the array's integer keys in order.
	Pass []string
	// Named are the other route elements ("id", "slug", "lang"). A key
	// with the value "" is present but null: it fills its placeholder
	// with nothing (`'optional' => null`).
	Named map[string]string
	// Query is the query string (`?`), in this order.
	Query []QueryParam
	// Ext is the file extension (`_ext`), written after the path.
	Ext string
	// Host, Scheme and Port make the URL absolute (`_host`, `_scheme`,
	// `_port`); what is not given comes from the MatchContext. Port 0 is
	// unset.
	Host   string
	Scheme string
	Port   int
	// Base is the base directory written before the path (`_base`).
	Base string
	// Methods are the HTTP methods the URL is for (`_method`); none means
	// GET.
	Methods []string

	// The fields below are read by RouteCollection.Match and
	// RouteCollection.URL, not by a single route.

	// Name selects the route with that Name option (`_name`).
	Name string
	// NoPlugin and NoPrefix leave the current request's plugin and prefix
	// out of the URL (`'plugin' => null`, `'prefix' => false`); otherwise
	// an empty Plugin or Prefix is taken from the request.
	NoPlugin bool
	NoPrefix bool
	// Fragment is written after the URL with a "#" (`#`).
	Fragment string
	// Full makes the URL absolute with the full base URL (`_full`).
	Full bool
}

// QueryParam is one key and value of a URLArray's query string.
type QueryParam struct {
	Key   string
	Value string
}

// MatchContext is the request context of reverse routing, Route::match's
// `$context`: the current request's routing parameters (for persistent
// parameters) and its host, scheme, port and base directory.
type MatchContext struct {
	Request *cakehttp.ServerRequest
	Params  *Params
	Host    string
	Scheme  string
	Port    int
	Base    string
}

// servicePorts are the TCP ports of the schemes PHP's getservbyname finds
// in a standard services database: a URL on its scheme's port leaves the
// port out.
var servicePorts = map[string]int{
	"ftp": 21, "ssh": 22, "telnet": 23, "smtp": 25, "gopher": 70, "http": 80,
	"pop3": 110, "imap": 143, "imap2": 143, "imap3": 220, "ldap": 389,
	"https": 443, "submissions": 465, "ldaps": 636, "ftps": 990,
	"imaps": 993, "pop3s": 995,
}

// matchURL is a URLArray during matching: the string keys (Named plus the
// four routing fields that are set) and the passed arguments, with the
// indexes that the pass option moved to string keys.
type matchURL struct {
	vals  map[string]string
	pass  []string
	moved map[int]bool
}

func newMatchURL(u URLArray) *matchURL {
	m := &matchURL{vals: maps.Clone(u.Named), pass: u.Pass, moved: map[int]bool{}}
	if m.vals == nil {
		m.vals = map[string]string{}
	}
	for k, v := range map[string]string{"plugin": u.Plugin, "prefix": u.Prefix, "controller": u.Controller, "action": u.Action} {
		if v != "" {
			m.vals[k] = v
		} else {
			delete(m.vals, k)
		}
	}
	return m
}

// isset is PHP's isset on a string key: present and not null ("").
func (m *matchURL) isset(key string) bool { return m.vals[key] != "" }

// Match returns the URL for u when it matches the route, Route::match:
// every default the template does not capture must have its value in u,
// every placeholder a value, every pattern must match, and the passed
// arguments are only allowed on a greedy route. ok is false when the
// route does not match. Other string keys in Named are ignored.
func (r *Route) Match(u URLArray, ctx MatchContext) (string, bool) {
	return r.match(newMatchURL(u), u, ctx, r.defaults)
}

// match ports Route::match against the given defaults (DashedRoute
// matches against its dasherized ones).
func (r *Route) match(m *matchURL, u URLArray, ctx MatchContext, defaults map[string]string) (string, bool) {
	if ctx.Params != nil {
		for _, key := range r.opts.Persist {
			if v, ok := ctx.Params.Get(key); ok && !m.isset(key) {
				m.vals[key] = v
			}
		}
	}

	host := hostOptions{host: u.Host, scheme: u.Scheme, port: u.Port, base: u.Base}
	if r.opts.Host != "" {
		if host.host == "" {
			host.host = r.opts.Host
			if strings.Contains(host.host, "*") {
				host.host = ctx.Host
			}
		}
		if host.host == "" || !r.HostMatches(host.host) {
			return "", false
		}
	}
	if host.host != "" || host.scheme != "" || host.port != 0 {
		if host.host == "" {
			host.host = ctx.Host
		}
		if host.scheme == "" {
			host.scheme = ctx.Scheme
		}
		if host.port == 0 {
			host.port = ctx.Port
		}
		if p, ok := servicePorts[host.scheme]; ok && p == host.port {
			host.port = 0
		}
		host.absolute = true
	}
	if host.base == "" {
		host.base = ctx.Base
	}
	host.ext = u.Ext

	if !r.matchMethod(u.Methods) {
		return "", false
	}

	// Defaults with other values are a fail; a null default ("") matches
	// a URL without the key.
	for key, val := range defaults {
		if m.isset(key) && m.vals[key] != val {
			return "", false
		}
		if !m.isset(key) && val != "" {
			return "", false
		}
	}
	for i, val := range r.opts.PassDefaults {
		if i >= len(m.pass) || m.pass[i] != val {
			return "", false
		}
	}

	// The pass option lets positional arguments fill named elements.
	for i, name := range r.opts.Pass {
		if i < len(m.pass) && !m.isset(name) {
			m.vals[name] = m.pass[i]
			m.moved[i] = true
		}
	}

	for _, key := range r.keys {
		if _, ok := m.vals[key]; !ok {
			return "", false
		}
	}

	var pass []string
	for i, v := range m.pass {
		if m.moved[i] || (i < len(r.opts.PassDefaults) && r.opts.PassDefaults[i] == v) {
			continue
		}
		pass = append(pass, v)
	}
	if !r.greedy && len(pass) > 0 {
		return "", false
	}

	for key, re := range r.matchPatterns {
		if m.isset(key) && !re.MatchString(m.vals[key]) {
			return "", false
		}
	}

	if (slices.Contains(r.keys, "controller") && !m.isset("controller")) ||
		(slices.Contains(r.keys, "action") && !m.isset("action")) {
		return "", false
	}
	if r.writesDotSegment(m.vals, pass) {
		return "", false
	}
	return r.writeURL(m.vals, pass, u.Query, host), true
}

// writesDotSegment reports whether an element value or passed argument
// would be a path segment "." or "..", which rawurlencode leaves as it
// is and a browser or proxy resolves against the path before it (as it
// does %2E). Such a URL leads somewhere else than the route, so unlike
// CakePHP the route does not match. A patterned element keeps its "/",
// and `**` turns every "%2F" in the URL back into "/", so their parts
// count.
func (r *Route) writesDotSegment(vals map[string]string, pass []string) bool {
	dot := func(v string, split bool) bool {
		if !split {
			return v == "." || v == ".."
		}
		for seg := range strings.SplitSeq(v, "/") {
			if seg == "." || seg == ".." {
				return true
			}
		}
		return false
	}
	doubleStar := strings.Contains(r.template, "**")
	for _, key := range r.keys {
		_, patterned := r.matchPatterns[key]
		if dot(vals[key], patterned || doubleStar) {
			return true
		}
	}
	if strings.Contains(r.template, "*") {
		for _, p := range pass {
			if dot(p, doubleStar) {
				return true
			}
		}
	}
	return false
}

// hostOptions are the parts of a URL around its path.
type hostOptions struct {
	host, scheme, base, ext string
	port                    int
	absolute                bool
}

// matchMethod reports whether one of methods (GET when there are none) is
// one the route is restricted to, Route::_matchMethod. A method that is
// not an HTTP method matches nothing.
func (r *Route) matchMethod(methods []string) bool {
	if len(r.methods) == 0 {
		return true
	}
	if len(methods) == 0 {
		methods = []string{"GET"}
	}
	for _, m := range methods {
		if slices.Contains(r.methods, strings.ToUpper(m)) {
			return true
		}
	}
	return false
}

// writeURL fills the template, Route::_writeUrl: the placeholders, then
// `**` (its passed arguments keep their slashes) or `*`.
//
// Unlike CakePHP, which inserts element values raw, the ASCII of every
// element value is rawurlencoded (multibyte UTF-8 stays as it is, and a
// patterned element keeps the "/" its pattern allowed), the placeholders are filled in one pass, and every run of
// slashes is collapsed: a value cannot add a query, a fragment, a
// backslash, a scheme or a leading "//" to the URL, nor fill another
// placeholder (REV-37, specs/routing.md).
func (r *Route) writeURL(vals map[string]string, pass []string, query []QueryParam, h hostOptions) string {
	encoded := make([]string, len(pass))
	for i, p := range pass {
		encoded[i] = utility.RawURLEncode(p)
	}
	passed := strings.Join(encoded, "/")
	pairs := make([]string, 0, 2*len(r.keys))
	for _, key := range r.keys {
		_, patterned := r.matchPatterns[key]
		v := encodeElement(vals[key], patterned)
		pairs = append(pairs, "{"+key+"}", v)
	}
	out := strings.NewReplacer(pairs...).Replace(r.template)
	switch {
	case strings.Contains(r.template, "**"):
		out = strings.ReplaceAll(out, "**", passed)
		out = strings.ReplaceAll(out, "%2F", "/")
	case strings.Contains(r.template, "*"):
		out = strings.ReplaceAll(out, "*", passed)
	}
	out = h.base + out
	for strings.Contains(out, "//") {
		out = strings.ReplaceAll(out, "//", "/")
	}
	if h.absolute {
		host := h.host
		if h.port != 0 {
			host += ":" + strconv.Itoa(h.port)
		}
		scheme := h.scheme
		if scheme == "" {
			scheme = "http"
		}
		out = scheme + "://" + host + out
	}
	if h.ext != "" || len(query) > 0 {
		out = strings.TrimRight(out, "/")
	}
	if h.ext != "" {
		out += "." + h.ext
	}
	if len(query) > 0 {
		out += "?" + buildQuery(query)
	}
	return out
}

// buildQuery is PHP's http_build_query for flat keys and values: each
// urlencoded, pairs joined by "&", in the given order.
func buildQuery(query []QueryParam) string {
	parts := make([]string, len(query))
	for i, q := range query {
		parts[i] = utility.URLEncode(q.Key) + "=" + utility.URLEncode(q.Value)
	}
	return strings.Join(parts, "&")
}

// encodeElement rawurlencodes the ASCII bytes of a route element value;
// bytes of multibyte characters are kept, and so is "/" when keepSlash.
func encodeElement(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || (keepSlash && c == '/') {
			b.WriteByte(c)
		} else {
			b.WriteString(utility.RawURLEncode(s[i : i+1]))
		}
	}
	return b.String()
}

// Match dasherizes the controller, plugin and action of u and of the
// route's defaults, then matches as Route does, DashedRoute::match:
// MyPosts/myView is "/my-posts/my-view".
func (r *DashedRoute) Match(u URLArray, ctx MatchContext) (string, bool) {
	m := newMatchURL(u)
	dasherizeURL(m.vals)
	defaults := maps.Clone(r.defaults)
	dasherizeURL(defaults)
	return r.match(m, u, ctx, defaults)
}

// dasherizeURL dasherizes the controller, plugin and action that are not
// empty, DashedRoute::_dasherize.
func dasherizeURL(vals map[string]string) {
	for _, key := range []string{"controller", "plugin", "action"} {
		if !phpEmpty(vals[key]) {
			vals[key] = utility.Dasherize(vals[key])
		}
	}
}
