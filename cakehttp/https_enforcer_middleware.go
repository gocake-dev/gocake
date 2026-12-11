package cakehttp

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/core"
)

// ErrInvalidHSTSConfig is returned when HttpsEnforcerConfig.HSTS is set to an
// unsupported non-nil value.
var ErrInvalidHSTSConfig = errors.New("the `hsts` config must be an array")

// HSTSConfig configures the Strict-Transport-Security header sent on HTTPS
// responses by HttpsEnforcerMiddleware.
type HSTSConfig struct {
	MaxAge            int
	IncludeSubDomains bool
	Preload           bool
}

// HttpsEnforcerConfig configures HttpsEnforcerMiddleware, porting CakePHP's
// Http\Middleware\HttpsEnforcerMiddleware.
type HttpsEnforcerConfig struct {
	// Redirect redirects plain HTTP GET requests to HTTPS when nil or true.
	Redirect *bool
	// StatusCode is the redirect status code (default 301).
	StatusCode int
	// Headers are extra headers added to redirect responses.
	Headers http.Header
	// DisableOnDebug skips HTTPS enforcement when core.AppConfig().Read("debug")
	// is true. Defaults to true when nil.
	DisableOnDebug *bool
	// TrustedProxies, when non-nil, is applied to each incoming request.
	TrustedProxies []string
	// HSTS configures Strict-Transport-Security on HTTPS responses. Accepts
	// HSTSConfig, *HSTSConfig, or map[string]any; any other non-nil value
	// causes Process to return ErrInvalidHSTSConfig.
	HSTS any
}

// HttpsEnforcerMiddleware enforces HTTPS for incoming requests, redirecting
// plain GET requests to https:// or returning 400 Bad Request for non-GET
// requests (or when redirects are disabled), and optionally adding HSTS headers.
type HttpsEnforcerMiddleware struct {
	redirect       bool
	statusCode     int
	headers        http.Header
	disableOnDebug bool
	trustedProxies []string
	hasProxies     bool
	hsts           any
}

// NewHttpsEnforcerMiddleware constructs an HttpsEnforcerMiddleware from cfg.
func NewHttpsEnforcerMiddleware(cfg HttpsEnforcerConfig) *HttpsEnforcerMiddleware {
	redirect := true
	if cfg.Redirect != nil {
		redirect = *cfg.Redirect
	}
	statusCode := cfg.StatusCode
	if statusCode == 0 {
		statusCode = http.StatusMovedPermanently
	}
	disableOnDebug := true
	if cfg.DisableOnDebug != nil {
		disableOnDebug = *cfg.DisableOnDebug
	}
	var hdrs http.Header
	if cfg.Headers != nil {
		hdrs = cfg.Headers.Clone()
	}
	return &HttpsEnforcerMiddleware{
		redirect:       redirect,
		statusCode:     statusCode,
		headers:        hdrs,
		disableOnDebug: disableOnDebug,
		trustedProxies: slices.Clone(cfg.TrustedProxies),
		hasProxies:     cfg.TrustedProxies != nil,
		hsts:           cfg.HSTS,
	}
}

// Process checks whether req uses HTTPS, redirecting or rejecting plain HTTP
// requests, and adds HSTS headers to HTTPS responses when configured.
func (m *HttpsEnforcerMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if m.hasProxies {
		req = req.WithTrustedProxies(m.trustedProxies)
	}

	debugOn, _ := core.AppConfig().Read("debug").(bool)
	if req.IsSecure() || (m.disableOnDebug && debugOn) {
		resp, err := next.Handle(req)
		if err != nil {
			return nil, err
		}
		if m.hsts != nil {
			if err := m.addHSTS(resp); err != nil {
				return nil, err
			}
		}
		return resp, nil
	}

	if m.redirect && req.Method() == http.MethodGet {
		target := buildHTTPSRedirectURL(req)
		resp := NewResponse().SetStatus(m.statusCode)
		resp.Header().Del("Content-Type")
		for k, vals := range m.headers {
			resp.Header()[k] = slices.Clone(vals)
		}
		resp.Header().Set("Location", target)
		return resp, nil
	}

	return nil, NewBadRequestError("Requests to this URL must be made with HTTPS.")
}

func buildHTTPSRedirectURL(req *ServerRequest) string {
	u := *req.HTTPRequest().URL
	u.Scheme = "https"
	if u.Host == "" {
		u.Host = req.Host()
	}
	if u.Host == "" {
		u.Host = "localhost"
	}
	if base, ok := req.Attribute("base"); ok {
		if baseStr, ok := base.(string); ok && baseStr != "" {
			if !strings.HasPrefix(u.Path, baseStr+"/") && u.Path != baseStr {
				u.Path = baseStr + u.Path
			}
		}
	}
	return (&url.URL{
		Scheme:   u.Scheme,
		User:     u.User,
		Host:     u.Host,
		Path:     u.Path,
		RawPath:  u.RawPath,
		RawQuery: u.RawQuery,
		Fragment: u.Fragment,
	}).String()
}

func (m *HttpsEnforcerMiddleware) addHSTS(resp *Response) error {
	var cfg HSTSConfig
	switch v := m.hsts.(type) {
	case HSTSConfig:
		cfg = v
	case *HSTSConfig:
		if v == nil {
			return nil
		}
		cfg = *v
	case map[string]any:
		if ma, ok := v["maxAge"].(int); ok {
			cfg.MaxAge = ma
		}
		if inc, ok := v["includeSubDomains"].(bool); ok {
			cfg.IncludeSubDomains = inc
		}
		if pre, ok := v["preload"].(bool); ok {
			cfg.Preload = pre
		}
	default:
		return ErrInvalidHSTSConfig
	}

	val := fmt.Sprintf("max-age=%d", cfg.MaxAge)
	if cfg.IncludeSubDomains {
		val += "; includeSubDomains"
	}
	if cfg.Preload {
		val += "; preload"
	}
	resp.Header().Set("Strict-Transport-Security", val)
	return nil
}
