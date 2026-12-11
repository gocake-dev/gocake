package authorization

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// UnauthorizedHandler converts an authorization failure to a response, or returns the error.
type UnauthorizedHandler interface {
	Handle(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error)
}

// UnauthorizedHandlerFunc adapts a function to UnauthorizedHandler.
type UnauthorizedHandlerFunc func(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error)

// Handle implements UnauthorizedHandler.
func (f UnauthorizedHandlerFunc) Handle(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return f(err, req)
}

// ExceptionHandler propagates the original error to the application's error middleware.
type ExceptionHandler struct{}

// Handle implements UnauthorizedHandler.
func (ExceptionHandler) Handle(err error, _ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return nil, err
}

// RedirectOptions selects the errors and request formats for which a redirect is suitable.
type RedirectOptions struct {
	// Match defaults to accepting MissingIdentityError, including wrapped errors.
	Match func(error) bool
	// AllowedExtensions is unrestricted when nil. Requests without an extension pass any allowlist.
	AllowedExtensions []string
	// DisableRedirect disables redirection for all extensions (CakePHP's allowedRedirectExtensions => false).
	DisableRedirect bool
	// QueryParam defaults to "redirect". OmitQueryParam disables the return URL.
	QueryParam     string
	OmitQueryParam bool
	// StatusCode defaults to 302.
	StatusCode int
}

func (o RedirectOptions) allows(err error, req *cakehttp.ServerRequest) bool {
	if o.DisableRedirect {
		return false
	}
	if req != nil {
		if p, ok := routing.RequestParams(req); ok && p.Ext != "" && o.AllowedExtensions != nil && !slices.Contains(o.AllowedExtensions, p.Ext) {
			return false
		}
	}
	if o.Match != nil {
		return o.Match(err)
	}
	var missing *MissingIdentityError
	return errors.As(err, &missing)
}

func (o RedirectOptions) returnParam(req *cakehttp.ServerRequest) (string, string) {
	if req == nil || o.OmitQueryParam || req.Method() != http.MethodGet {
		return "", ""
	}
	key := o.QueryParam
	if key == "" {
		key = "redirect"
	}
	// PSR-7 getPath/getQuery omit the question mark on an empty query.
	target := req.Path()
	if target == "" {
		target = "/"
	}
	if raw := req.HTTPRequest().URL.RawQuery; raw != "" {
		target += "?" + raw
	}
	return key, target
}

func (o RedirectOptions) response(location string) (*cakehttp.Response, error) {
	status := o.StatusCode
	if status == 0 {
		status = http.StatusFound
	}
	if status < 100 || status > 599 {
		return nil, fmt.Errorf("authorization: invalid redirect status %d", status)
	}
	return cakehttp.NewResponse().SetLocation(location).SetStatus(status), nil
}

// RedirectHandler redirects to a literal URL, which defaults to /login.
type RedirectHandler struct {
	RedirectOptions
	URL string
}

// Handle implements UnauthorizedHandler.
func (h RedirectHandler) Handle(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if !h.allows(err, req) {
		return nil, err
	}
	target := h.URL
	if target == "" {
		target = "/login"
	}
	if key, value := h.returnParam(req); key != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		// PHP's urlencode encodes tilde as well as the delimiters in a query value.
		pair := url.QueryEscape(key) + "=" + url.QueryEscape(value)
		target += sep + strings.ReplaceAll(pair, "~", "%7E")
	}
	return h.response(target)
}

// CakeRedirectHandler generates a routed URL; its default target is Users.login.
type CakeRedirectHandler struct {
	RedirectOptions
	Routes *routing.RouteCollection
	URL    *routing.URLArray
}

// Handle implements UnauthorizedHandler.
func (h CakeRedirectHandler) Handle(err error, req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if !h.allows(err, req) {
		return nil, err
	}
	routes := h.Routes
	if routes == nil && req != nil {
		if attr, ok := req.Attribute(routing.RoutesAttribute); ok {
			routes, _ = attr.(*routing.RouteCollection)
		}
	}
	if routes == nil {
		return nil, errors.New("authorization: CakeRedirectHandler needs a route collection")
	}
	target := routing.URLArray{Controller: "Users", Action: "login"}
	if h.URL != nil {
		target = *h.URL
	}
	if key, value := h.returnParam(req); key != "" {
		target.Query = slices.Clone(target.Query)
		i := slices.IndexFunc(target.Query, func(p routing.QueryParam) bool { return p.Key == key })
		param := routing.QueryParam{Key: key, Value: value}
		if i < 0 {
			target.Query = append(target.Query, param)
		} else {
			target.Query[i] = param
		}
	}
	location, routeErr := routes.URL(target, routing.RequestContext(req))
	if routeErr != nil {
		return nil, routeErr
	}
	return h.response(location)
}
