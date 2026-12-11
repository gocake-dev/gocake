package routing

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// ErrInvalidRoute is wrapped by the errors of route definitions: an invalid
// HTTP method or a pattern that does not compile.
var ErrInvalidRoute = errors.New("invalid route")

// validMethods are the HTTP methods a route can be restricted to.
var validMethods = []string{"GET", "PUT", "POST", "PATCH", "DELETE", "OPTIONS", "HEAD"}

// placeholderRegex finds `{name}` placeholders, Route::PLACEHOLDER_REGEX.
var placeholderRegex = regexp.MustCompile(`\{([a-zA-Z][a-zA-Z0-9\-_]*)\}`)

// RouteOptions are a route's options; CakePHP passes them in the
// `$options` array.
type RouteOptions struct {
	// Host restricts the route to a hostname, with * matching across labels
	// (case-insensitive). Matching uses the request's Host header, so Host
	// is for routing, not authorisation.
	Host string
	// Status specifies the redirect response code, defaulting to 301.
	Status int
	// RedirectClass overrides the route class used by RouteBuilder.Redirect.
	RedirectClass RouteClass
	// Patterns restrict placeholders: {"id": `[0-9]+`}. They are Go
	// regular expressions (RE2), not PCRE. A placeholder with a pattern and
	// a default is optional.
	Patterns map[string]string
	// Pass lists placeholders whose values are also passed to the action,
	// in this order, before the other passed arguments.
	Pass []string
	// Methods restricts the HTTP methods the route matches (CakePHP's
	// `_method` default). Empty means any method.
	Methods []string
	// PassDefaults are passed arguments the route always adds (CakePHP's
	// integer-keyed defaults, as in `['action' => 'display', 'home']`).
	PassDefaults []string
	// RawSegments keeps the path's percent-escapes instead of decoding
	// them (CakePHP's `'_urldecode' => false`).
	RawSegments bool
	// Name is the route's name (`_name`).
	Name string
	// Extensions are the file extensions parsed off the end of the path
	// ("json" for /articles.json), CakePHP's `_ext` option. The one found
	// is Params.Ext. They are matched in this order, lower-cased.
	Extensions []string
	// Middleware names the scoped middleware that RoutingMiddleware runs
	// for a request this route matches (CakePHP's `_middleware`): names
	// registered on the collection, or middleware groups.
	Middleware []string
	// Persist names route elements that reverse routing copies from the
	// current request's parameters when the URL array leaves them out
	// (CakePHP's `persist`).
	Persist []string
}

// RouteParser is a route as the collection uses it. *Route implements it;
// a route class with its own parsing (DashedRoute) wraps a *Route.
type RouteParser interface {
	// Template returns the route template.
	Template() string
	// StaticPath returns the part of the template before its first
	// placeholder or `*`.
	StaticPath() string
	// Parse matches path (still percent-encoded) and method. It returns
	// nil when the route does not match, and an error for a request that
	// no route can accept (an unknown HTTP method).
	Parse(path, method string) (*Params, error)
	// Name returns the route's name: its Name option, or else the name
	// made from its template and defaults.
	Name() string
	// DefaultName returns the name made from the template and defaults,
	// the key under which the collection looks the route up for reverse
	// routing.
	DefaultName() string
	// Options returns the options the route was built with.
	Options() RouteOptions
	// Defaults returns the defaults that the template does not capture.
	Defaults() map[string]string
	// Methods returns the HTTP methods the route is restricted to.
	Methods() []string
	// Extensions returns the file extensions the route parses.
	Extensions() []string
	// Middleware returns the names of the scoped middleware the route
	// applies (RouteBuilder.ApplyMiddleware).
	Middleware() []string
	// Match returns the URL for u when it matches the route (reverse
	// routing); ok is false when it does not.
	Match(u URLArray, ctx MatchContext) (url string, ok bool)
}

// RouteClass makes a route from a template, CakePHP's `routeClass` option.
type RouteClass func(template string, defaults map[string]string, opts RouteOptions) (RouteParser, error)

// PlainRouteClass makes a *Route: parameters are used as they appear in the
// URL. It is the default route class.
func PlainRouteClass(template string, defaults map[string]string, opts RouteOptions) (RouteParser, error) {
	r, err := NewRoute(template, defaults, opts)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Route is one route: a template such as "/{controller}/{action}/*"
// compiled to a regular expression, defaults that fill parameters the
// template does not capture, and options. It ports CakePHP's Route for
// parsing and reverse routing (Match).
type Route struct {
	template           string
	definitionDefaults map[string]string
	hostPattern        *regexp.Regexp
	defaults           map[string]string
	opts               RouteOptions
	methods            []string
	regex              *regexp.Regexp
	// keys are the placeholder names, in reverse order of name.
	keys   []string
	greedy bool
	// matchPatterns are the Patterns anchored for Route::match, grouped
	// so that an alternation holds for the whole value: "^(?:" + pattern
	// + ")$" (PHP applies them without the group).
	matchPatterns map[string]*regexp.Regexp
}

// NewRoute compiles a route. Unlike CakePHP, which compiles on first use,
// it compiles at once, so that a bad pattern is an error where the route is
// defined.
func NewRoute(template string, defaults map[string]string, opts RouteOptions) (*Route, error) {
	// The route keeps its own copies: a caller changing its maps and
	// slices after Connect must not change how the route parses.
	r := &Route{template: template, definitionDefaults: maps.Clone(defaults), defaults: maps.Clone(defaults), opts: opts.clone()}
	r.SetHost(opts.Host)
	r.SetExtensions(opts.Extensions)
	if r.defaults == nil {
		r.defaults = map[string]string{}
	}
	if len(opts.Methods) > 0 {
		m, err := normalizeMethods(opts.Methods)
		if err != nil {
			return nil, err
		}
		r.methods = m
	}
	if err := r.compile(); err != nil {
		return nil, err
	}
	return r, nil
}

// SetHost sets the host restriction before the route serves requests.
func (r *Route) SetHost(host string) *Route {
	r.opts.Host = host
	r.hostPattern = nil
	if host != "" {
		r.hostPattern = regexp.MustCompile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(host), `\*`, ".*") + "$")
	}
	return r
}

// HostMatches reports whether host meets the configured restriction.
func (r *Route) HostMatches(host string) bool {
	return r.hostPattern == nil || r.hostPattern.MatchString(host)
}

// SetMethods validates and replaces the route's allowed HTTP methods.
func (r *Route) SetMethods(methods []string) (*Route, error) {
	normalized, err := normalizeMethods(methods)
	if err != nil {
		return nil, err
	}
	r.opts.Methods = slices.Clone(methods)
	r.methods = normalized
	return r, nil
}

// SetPatterns adds or replaces constraints and recompiles the route atomically.
func (r *Route) SetPatterns(patterns map[string]string) (*Route, error) {
	opts := r.Options()
	if opts.Patterns == nil {
		opts.Patterns = map[string]string{}
	}
	maps.Copy(opts.Patterns, patterns)
	updated, err := NewRoute(r.template, r.definitionDefaults, opts)
	if err != nil {
		return nil, err
	}
	*r = *updated
	return r, nil
}

// SetPass replaces the ordered placeholders passed to the action.
func (r *Route) SetPass(names []string) *Route {
	r.opts.Pass = slices.Clone(names)
	return r
}

// SetPersist replaces the parameters carried forward during URL generation.
func (r *Route) SetPersist(names []string) *Route {
	r.opts.Persist = slices.Clone(names)
	return r
}

// SetExtensions replaces the file extensions the route parses; they are
// lower-cased. Like the rest of a route's definition, call it before the
// route serves requests.
func (r *Route) SetExtensions(extensions []string) *Route {
	exts := make([]string, len(extensions))
	for i, e := range extensions {
		exts[i] = strings.ToLower(e)
	}
	r.opts.Extensions = exts
	return r
}

// Extensions returns the file extensions the route parses.
func (r *Route) Extensions() []string { return slices.Clone(r.opts.Extensions) }

// SetMiddleware replaces the names of the scoped middleware the route
// applies, Route::setMiddleware. Call it before the route serves
// requests.
func (r *Route) SetMiddleware(names []string) *Route {
	r.opts.Middleware = slices.Clone(names)
	return r
}

// Middleware returns the names of the scoped middleware the route
// applies, Route::getMiddleware.
func (r *Route) Middleware() []string { return slices.Clone(r.opts.Middleware) }

// parseExtension removes the first of the route's extensions that ends
// path ("/foo/bar.xml.gz" → "/foo/bar", "xml.gz" when "xml.gz" is listed
// before "gz"), Route::_parseExtension. Without a match path is returned
// as it is, with ext "".
func (r *Route) parseExtension(path string) (string, string) {
	if len(r.opts.Extensions) == 0 || !strings.Contains(path, ".") {
		return path, ""
	}
	for _, ext := range r.opts.Extensions {
		if strings.HasSuffix(path, "."+ext) {
			return path[:len(path)-len(ext)-1], ext
		}
	}
	return path, ""
}

// normalizeMethods upper-cases methods and checks them.
func normalizeMethods(methods []string) ([]string, error) {
	out := make([]string, len(methods))
	for i, m := range methods {
		u := strings.ToUpper(m)
		if !slices.Contains(validMethods, u) {
			return nil, fmt.Errorf("%w: invalid HTTP method received. `%s` is invalid", ErrInvalidRoute, u)
		}
		out[i] = u
	}
	return out, nil
}

// Template returns the route template.
func (r *Route) Template() string { return r.template }

// Defaults returns the defaults that the template does not capture.
func (r *Route) Defaults() map[string]string { return maps.Clone(r.defaults) }

// Name returns the Name option, or DefaultName when it is empty; it is
// the name `cake routes` lists (CakePHP's `$options['_name'] ??
// $route->getName()`).
func (r *Route) Name() string {
	if r.opts.Name != "" {
		return r.opts.Name
	}
	return r.DefaultName()
}

// DefaultName is the name made from the template and defaults, CakePHP's
// Route::getName: prefix, plugin, controller and action joined by ":",
// "." and ":", lower-cased. A placeholder for one of them contributes
// "_<key>", a default its value; an empty default ("" stands for PHP's
// null) contributes nothing. The Name option is ignored.
func (r *Route) DefaultName() string {
	var b strings.Builder
	for _, k := range [...]struct{ key, glue string }{
		{"prefix", ":"}, {"plugin", "."}, {"controller", ":"}, {"action", ""},
	} {
		switch {
		case strings.Contains(r.template, "{"+k.key+"}"):
			b.WriteString("_" + k.key + k.glue)
		case r.defaults[k.key] != "":
			b.WriteString(r.defaults[k.key] + k.glue)
		}
	}
	return strings.ToLower(b.String())
}

// Options returns the route's options.
func (r *Route) Options() RouteOptions { return r.opts.clone() }

// clone returns o with its own copies of the maps and slices.
func (o RouteOptions) clone() RouteOptions {
	o.Patterns = maps.Clone(o.Patterns)
	o.Pass = slices.Clone(o.Pass)
	o.Methods = slices.Clone(o.Methods)
	o.PassDefaults = slices.Clone(o.PassDefaults)
	o.Extensions = slices.Clone(o.Extensions)
	o.Middleware = slices.Clone(o.Middleware)
	o.Persist = slices.Clone(o.Persist)
	return o
}

// Methods returns the HTTP methods the route is restricted to, upper-cased.
func (r *Route) Methods() []string { return slices.Clone(r.methods) }

// Keys returns the placeholder names, in reverse order of name.
func (r *Route) Keys() []string { return slices.Clone(r.keys) }

// Regexp returns the compiled pattern's source.
func (r *Route) Regexp() string { return r.regex.String() }

// Greedy reports whether the template ends in `*` or `**`.
func (r *Route) Greedy() bool { return r.greedy }

// compile ports Route::_writeRoute.
func (r *Route) compile() error {
	r.matchPatterns = map[string]*regexp.Regexp{}
	for name, pattern := range r.opts.Patterns {
		// Grouped, unlike Route::match's '#^' . $pattern . '$#': an
		// alternation (en|fr) must hold for the whole value, as it does
		// when parsing, or Match writes URLs that Parse refuses.
		mre, err := regexp.Compile("^(?:" + pattern + ")$")
		if err != nil {
			return fmt.Errorf("%w: pattern `%s` for `%s`: %w", ErrInvalidRoute, pattern, name, err)
		}
		r.matchPatterns[name] = mre
	}
	if r.template == "" || r.template == "/" {
		r.regex = regexp.MustCompile(`^/*$`)
		r.keys = nil
		return nil
	}
	parsed := pregQuote(r.template)
	routeParams := map[string]string{}
	var names []string
	for _, m := range placeholderRegex.FindAllStringSubmatchIndex(r.template, -1) {
		name := r.template[m[2]:m[3]]
		search := pregQuote(r.template[m[0]:m[1]])
		if pattern, ok := r.opts.Patterns[name]; ok {
			option := ""
			if _, hasDefault := r.defaults[name]; hasDefault && name != "plugin" {
				option = "?"
			}
			// CakePHP looks at the quoted template at the placeholder's
			// offset in the unquoted one (offset 0 reads the last byte).
			before := m[0] - 1
			if before < 0 {
				before = len(parsed) - 1
			}
			if before < len(parsed) && parsed[before] == '/' {
				routeParams["/"+search] = "(?:/(?P<" + name + ">" + pattern + ")" + option + ")" + option
			} else {
				routeParams[search] = "(?:(?P<" + name + ">" + pattern + ")" + option + ")" + option
			}
		} else {
			routeParams[search] = "(?:(?P<" + name + ">[^/]+))"
		}
		names = append(names, name)
	}
	switch {
	case strings.HasSuffix(r.template, "/**"):
		parsed = strings.TrimSuffix(parsed, `/\*\*`) + "(?:/(?P<_trailing_>.*))?"
		r.greedy = true
	case strings.HasSuffix(r.template, "/*"):
		parsed = strings.TrimSuffix(parsed, `/\*`) + "(?:/(?P<_args_>.*))?"
		r.greedy = true
	}
	// str_replace with arrays after krsort: longest keys of a common
	// prefix first, one replacement after the other.
	searches := slices.Sorted(maps.Keys(routeParams))
	slices.Reverse(searches)
	for _, s := range searches {
		parsed = strings.ReplaceAll(parsed, s, routeParams[s])
	}
	re, err := regexp.Compile("^" + parsed + "[/]*$")
	if err != nil {
		return fmt.Errorf("%w: template `%s`: %w", ErrInvalidRoute, r.template, err)
	}
	r.regex = re
	for _, k := range names {
		delete(r.defaults, k)
	}
	sort.Strings(names)
	slices.Reverse(names)
	r.keys = names
	return nil
}

// pregQuote quotes the characters PHP's preg_quote quotes.
func pregQuote(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 {
			b.WriteString(`\x00`)
			continue
		}
		if strings.IndexByte(`.\+*?[^]$(){}=!<>|:-#`, c) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

// StaticPath returns the template up to its first placeholder; for a
// template without one, up to a `*` (without the slash before it, "/" if
// nothing is left); else the whole template.
func (r *Route) StaticPath() string {
	if m := placeholderRegex.FindStringIndex(r.template); m != nil {
		return r.template[:m[0]]
	}
	if star := strings.IndexByte(r.template, '*'); star >= 0 {
		p := strings.TrimRight(r.template[:star], "/")
		if p == "" {
			return "/"
		}
		return p
	}
	return r.template
}

// Parse matches path against the route, Route::parse. path is the URL
// path still percent-encoded; it is decoded segment by segment first,
// unless the route keeps raw segments. An HTTP method other than the seven
// a route knows is a 405 error (CakePHP throws BadRequestException, a 400); "" skips the method check of routes
// without a method restriction.
func (r *Route) Parse(path, method string) (*Params, error) {
	if method != "" {
		m, err := normalizeMethods([]string{method})
		if err != nil {
			return nil, cakehttp.NewHTTPError(http.StatusMethodNotAllowed, "Invalid HTTP method received. `"+strings.ToUpper(method)+"` is invalid.")
		}
		method = m[0]
	}
	path, ext := r.parseExtension(path)
	if !r.opts.RawSegments && strings.Contains(path, "%") {
		path = urldecodeSegments(path)
	}
	loc := r.regex.FindStringSubmatchIndex(path)
	if loc == nil {
		return nil, nil
	}
	if len(r.methods) > 0 && !slices.Contains(r.methods, method) {
		return nil, nil
	}

	// PHP's preg_match leaves out the groups after the last one that
	// matched, and gives "" for an unmatched group before it.
	last := 0
	for g := 1; g*2 < len(loc); g++ {
		if loc[2*g] >= 0 {
			last = g
		}
	}
	p := &Params{Pass: []string{}}
	var args, trailing *string
	captured := map[string]bool{}
	for g, name := range r.regex.SubexpNames() {
		if name == "" || g > last {
			continue
		}
		v := ""
		if loc[2*g] >= 0 {
			v = path[loc[2*g]:loc[2*g+1]]
		}
		switch name {
		case "_args_":
			args = &v
		case "_trailing_":
			trailing = &v
		default:
			p.set(name, v)
			captured[name] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(r.defaults)) {
		if !captured[k] {
			p.set(k, r.defaults[k])
		}
	}
	p.Pass = append(p.Pass, r.opts.PassDefaults...)
	if args != nil {
		p.Pass = append(p.Pass, r.parseArgs(*args)...)
	}
	if trailing != nil {
		p.Pass = append(p.Pass, *trailing)
	}
	if ext != "" {
		p.Ext = ext
	}
	if r.opts.Name != "" {
		p.set("_name", r.opts.Name)
	}
	for j := len(r.opts.Pass) - 1; j >= 0; j-- {
		if v, ok := p.Get(r.opts.Pass[j]); ok {
			p.Pass = append([]string{v}, p.Pass...)
		}
	}
	p.Route = r
	p.MatchedRoute = r.template
	if len(r.opts.Middleware) > 0 {
		p.Middleware = slices.Clone(r.opts.Middleware)
	}
	return p, nil
}

// parseArgs splits the greedy part of the path into passed arguments,
// skipping empty segments (but not "0").
func (r *Route) parseArgs(args string) []string {
	var pass []string
	for _, a := range strings.Split(args, "/") {
		if a == "" {
			continue
		}
		if !r.opts.RawSegments {
			a = utility.RawURLDecode(a)
		}
		pass = append(pass, a)
	}
	return pass
}
