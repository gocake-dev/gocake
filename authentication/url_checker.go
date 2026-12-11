package authentication

import (
	"errors"
	"regexp"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// URLCheckOptions are the options of a URL checker, CakePHP's
// `urlChecker` config.
type URLCheckOptions struct {
	// UseRegex treats each login URL as a Go regular expression (RE2
	// syntax, without PHP's delimiters) matched against the request URL.
	UseRegex bool
	// CheckFullURL compares the full URL (scheme, host, path and query)
	// instead of the path.
	CheckFullURL bool
}

// URLChecker decides whether a request is for one of the login URLs,
// CakePHP's UrlCheckerInterface.
type URLChecker interface {
	Check(req *cakehttp.ServerRequest, loginURLs []string, opts URLCheckOptions) bool
}

// DefaultURLChecker compares the request URL with the login URLs as
// strings or regular expressions, CakePHP's DefaultUrlChecker.
type DefaultURLChecker struct{}

// Check reports whether the request's URL is one of loginURLs. Without
// login URLs every URL is a login URL. The URL is compared as the client
// sent it, percent-encoded (PSR-7's getPath). A regular expression is
// compiled the first time it is seen and kept; NewFormAuthenticator
// compiles its login URLs, so an invalid one panics there. One that
// reaches Check otherwise invalid matches nothing.
func (DefaultURLChecker) Check(req *cakehttp.ServerRequest, loginURLs []string, opts URLCheckOptions) bool {
	if len(loginURLs) == 0 {
		return true
	}
	url := requestURL(req, opts.CheckFullURL)
	for _, valid := range loginURLs {
		if !opts.UseRegex {
			if valid == url {
				return true
			}
			continue
		}
		re, err := loginPattern(valid)
		if err == nil && re.MatchString(url) {
			return true
		}
	}
	return false
}

// requestURL returns the request's path (with any request `base` attribute
// prepended) or, with full, its whole URL as the client asked for it.
func requestURL(req *cakehttp.ServerRequest, full bool) string {
	r := req.HTTPRequest()
	base, _ := req.Attribute(routing.BaseAttribute)
	baseStr, _ := base.(string)
	if !full {
		return baseStr + r.URL.EscapedPath()
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if r.URL.Scheme != "" {
		scheme = r.URL.Scheme
	}
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	return scheme + "://" + host + baseStr + r.URL.RequestURI()
}

// ErrEmptyLoginURLs is returned by RouterURLChecker.CheckRoutes when no login
// routes are provided.
var ErrEmptyLoginURLs = errors.New("the loginURLs parameter is empty")

// RouterURLChecker checks whether a request matches one or more CakePHP-style
// routed URL arrays (including named routes and host-bound routes), CakePHP's
// CakeRouterUrlChecker.
type RouterURLChecker struct {
	// Routes is the RouteCollection used to generate URLs. When nil, the
	// checker looks up routing.RoutesAttribute on the request.
	Routes *routing.RouteCollection
}

// NewRouterURLChecker returns a RouterURLChecker backed by routes.
func NewRouterURLChecker(routes *routing.RouteCollection) *RouterURLChecker {
	return &RouterURLChecker{Routes: routes}
}

// CheckRoutes reports whether req matches any of loginURLs generated through
// the route collection. An empty loginURLs returns ErrEmptyLoginURLs; an
// unknown named route returns *routing.MissingRouteError.
func (c *RouterURLChecker) CheckRoutes(req *cakehttp.ServerRequest, loginURLs []routing.URLArray, opts URLCheckOptions) (bool, error) {
	if len(loginURLs) == 0 {
		return false, ErrEmptyLoginURLs
	}
	routes := c.Routes
	if routes == nil {
		if v, ok := req.Attribute(routing.RoutesAttribute); ok {
			routes, _ = v.(*routing.RouteCollection)
		}
	}
	if routes == nil {
		return false, routing.ErrNoRoutes
	}
	current := requestURL(req, opts.CheckFullURL)
	ctx := routing.RequestContext(req)
	for _, u := range loginURLs {
		if opts.CheckFullURL {
			u.Full = true
		}
		generated, err := routes.URL(u, ctx)
		if err != nil {
			return false, err
		}
		if generated == current {
			return true, nil
		}
	}
	return false, nil
}

// Check implements URLChecker for string URLs resolved via routing.URL.
func (c *RouterURLChecker) Check(req *cakehttp.ServerRequest, loginURLs []string, opts URLCheckOptions) bool {
	if len(loginURLs) == 0 {
		return false
	}
	current := requestURL(req, opts.CheckFullURL)
	for _, u := range loginURLs {
		if routing.URL(u, opts.CheckFullURL) == current {
			return true
		}
	}
	return false
}

// loginPatterns caches compiled login URL patterns. Its keys come from
// configuration, never from requests, so it stays small.
var loginPatterns sync.Map

// loginPattern returns the compiled pattern, compiling it once.
func loginPattern(pattern string) (*regexp.Regexp, error) {
	if re, ok := loginPatterns.Load(pattern); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	loginPatterns.Store(pattern, re)
	return re, nil
}

// mustCompileLoginURLs compiles login URL patterns at construction and
// panics on an invalid one, a configuration error.
func mustCompileLoginURLs(patterns []string) {
	for _, p := range patterns {
		if _, err := loginPattern(p); err != nil {
			panic("authentication: invalid login URL pattern " + p + ": " + err.Error())
		}
	}
}
