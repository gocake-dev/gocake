package authentication

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// EnvironmentAuthenticatorConfig configures an EnvironmentAuthenticator.
type EnvironmentAuthenticatorConfig struct {
	// LoginURL lists the string URLs (or regex patterns when UseRegex is set)
	// the authenticator accepts; empty (together with LoginRoutes) accepts any URL.
	LoginURL []string
	// LoginRoutes lists routed URL arrays checked via RouterURLChecker when non-empty.
	LoginRoutes []routing.URLArray
	// Routes is the RouteCollection used to resolve LoginRoutes; when nil,
	// routing.RoutesAttribute on the request is consulted.
	Routes *routing.RouteCollection
	// URLChecker compares the request with LoginURL; DefaultURLChecker when nil.
	URLChecker URLChecker
	// URLCheckOptions are passed to the URL checker.
	URLCheckOptions URLCheckOptions
	// Fields are the required server parameter keys (from WithServerParams).
	// All must be present and non-empty strings.
	Fields []string
	// OptionalFields are optional server parameter keys forwarded when present.
	OptionalFields []string
}

// EnvironmentAuthenticator authenticates requests using server/environment
// variables (such as reverse-proxy / SSO / Apache auth headers stored in
// ServerParams), CakePHP's EnvironmentAuthenticator.
type EnvironmentAuthenticator struct {
	identifier Identifier
	config     EnvironmentAuthenticatorConfig
}

// NewEnvironmentAuthenticator returns an EnvironmentAuthenticator. A nil
// identifier panics, and so does an invalid LoginURL regex under UseRegex.
func NewEnvironmentAuthenticator(identifier Identifier, config EnvironmentAuthenticatorConfig) *EnvironmentAuthenticator {
	if identifier == nil {
		panic("authentication: an EnvironmentAuthenticator needs an identifier")
	}
	if config.URLChecker == nil {
		config.URLChecker = DefaultURLChecker{}
	}
	if config.URLCheckOptions.UseRegex {
		mustCompileLoginURLs(config.LoginURL)
	}
	config.Fields = slices.Clone(config.Fields)
	config.OptionalFields = slices.Clone(config.OptionalFields)
	config.LoginURL = slices.Clone(config.LoginURL)
	config.LoginRoutes = slices.Clone(config.LoginRoutes)
	return &EnvironmentAuthenticator{identifier: identifier, config: config}
}

// Identifier returns the identifier.
func (e *EnvironmentAuthenticator) Identifier() Identifier { return e.identifier }

// SetIdentifier replaces the identifier.
func (e *EnvironmentAuthenticator) SetIdentifier(id Identifier) { e.identifier = id }

// Authenticate checks the login URL, reads required and optional server
// parameters from req, and asks the identifier.
func (e *EnvironmentAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	ok, mismatchErr, err := e.checkLoginURL(req)
	if err != nil {
		return nil, err
	}
	if !ok {
		return NewResult(nil, StatusFailureOther, mismatchErr), nil
	}
	data, hasAll := e.requiredData(req)
	if !hasAll {
		return NewResult(nil, StatusFailureCredentialsMissing, "Environment credentials not found"), nil
	}
	merged := e.optionalData(req)
	for k, v := range data {
		merged[k] = v
	}
	user, err := e.identifier.Identify(req.Context(), merged)
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound, e.identifier.Errors()...), nil
	}
	return NewResult(user, StatusSuccess), nil
}

func (e *EnvironmentAuthenticator) checkLoginURL(req *cakehttp.ServerRequest) (bool, string, error) {
	if len(e.config.LoginRoutes) > 0 {
		checker := NewRouterURLChecker(e.config.Routes)
		matched, err := checker.CheckRoutes(req, e.config.LoginRoutes, e.config.URLCheckOptions)
		if err != nil {
			return false, "", err
		}
		if matched {
			return true, "", nil
		}
		routes := e.config.Routes
		if routes == nil {
			if v, ok := req.Attribute(routing.RoutesAttribute); ok {
				routes, _ = v.(*routing.RouteCollection)
			}
		}
		ctx := routing.RequestContext(req)
		resolved := make([]string, 0, len(e.config.LoginRoutes))
		for _, u := range e.config.LoginRoutes {
			if e.config.URLCheckOptions.CheckFullURL {
				u.Full = true
			}
			s, err := routes.URL(u, ctx)
			if err != nil {
				return false, "", err
			}
			resolved = append(resolved, s)
		}
		msg := fmt.Sprintf("Login URL `%s` did not match `%s`.",
			requestURL(req, e.config.URLCheckOptions.CheckFullURL), strings.Join(resolved, "` or `"))
		return false, msg, nil
	}
	if !e.config.URLChecker.Check(req, e.config.LoginURL, e.config.URLCheckOptions) {
		msg := fmt.Sprintf("Login URL `%s` did not match `%s`.",
			requestURL(req, e.config.URLCheckOptions.CheckFullURL), strings.Join(e.config.LoginURL, "` or `"))
		return false, msg, nil
	}
	return true, "", nil
}

func (e *EnvironmentAuthenticator) requiredData(req *cakehttp.ServerRequest) (map[string]string, bool) {
	if len(e.config.Fields) == 0 {
		return nil, false
	}
	params := ServerParams(req)
	data := make(map[string]string, len(e.config.Fields))
	for _, field := range e.config.Fields {
		v, ok := params[field]
		if !ok || v == "" {
			return nil, false
		}
		data[field] = v
	}
	return data, true
}

func (e *EnvironmentAuthenticator) optionalData(req *cakehttp.ServerRequest) map[string]string {
	params := ServerParams(req)
	data := make(map[string]string, len(e.config.OptionalFields))
	for _, field := range e.config.OptionalFields {
		if v, ok := params[field]; ok {
			data[field] = v
		}
	}
	return data
}
