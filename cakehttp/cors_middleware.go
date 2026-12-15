package cakehttp

import (
	"net/http"
	"slices"
	"strings"
)

// CORSConfig configures CORSMiddleware.
type CORSConfig struct {
	// AllowedOrigins lists permitted origins (exact match like
	// "https://app.example.com", wildcard subdomain "*.example.com", or "*").
	AllowedOrigins []string
	// AllowedMethods lists methods emitted in Access-Control-Allow-Methods.
	// Defaults to GET, POST, PUT, PATCH, DELETE, OPTIONS when empty.
	AllowedMethods []string
	// AllowedHeaders lists headers emitted in Access-Control-Allow-Headers.
	// Defaults to Accept, Authorization, Content-Type, X-CSRF-Token,
	// X-Requested-With, X-Request-ID when empty.
	AllowedHeaders []string
	// ExposedHeaders lists response headers exposed via Access-Control-Expose-Headers.
	ExposedHeaders []string
	// AllowCredentials sets Access-Control-Allow-Credentials: true for matched
	// explicit origins (never combined with wildcard "*").
	AllowCredentials bool
	// MaxAge sets Access-Control-Max-Age in seconds on preflight responses.
	MaxAge int
	// RejectDisallowedOrigin returns 403 Forbidden when an incoming request
	// carries an Origin header that does not match AllowedOrigins (or
	// PublicPrefixes). When false (default), disallowed origins proceed without
	// Access-Control-Allow-Origin headers.
	RejectDisallowedOrigin bool
	// PublicPrefixes lists URL path prefixes (for example "/public/",
	// "/embed/") where any Origin is allowed ("*") without credentials,
	// overriding the strict AllowedOrigins allowlist.
	PublicPrefixes []string
}

// CORSMiddleware handles CORS headers and OPTIONS preflight short-circuiting
// using CorsBuilder. It is safe for concurrent use.
type CORSMiddleware struct {
	allowedOrigins         []string
	allowedMethods         []string
	allowedHeaders         []string
	exposedHeaders         []string
	allowCredentials       bool
	maxAge                 int
	rejectDisallowedOrigin bool
	publicPrefixes         []string
}

// NewCORSMiddleware constructs a CORSMiddleware from cfg.
func NewCORSMiddleware(cfg CORSConfig) *CORSMiddleware {
	methods := slices.Clone(cfg.AllowedMethods)
	if len(methods) == 0 {
		methods = []string{
			http.MethodGet, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions,
		}
	}
	headers := slices.Clone(cfg.AllowedHeaders)
	if len(headers) == 0 {
		headers = []string{
			"Accept", "Authorization", "Content-Type",
			"X-CSRF-Token", "X-Requested-With", "X-Request-ID",
		}
	}
	return &CORSMiddleware{
		allowedOrigins:         slices.Clone(cfg.AllowedOrigins),
		allowedMethods:         methods,
		allowedHeaders:         headers,
		exposedHeaders:         slices.Clone(cfg.ExposedHeaders),
		allowCredentials:       cfg.AllowCredentials,
		maxAge:                 cfg.MaxAge,
		rejectDisallowedOrigin: cfg.RejectDisallowedOrigin,
		publicPrefixes:         slices.Clone(cfg.PublicPrefixes),
	}
}

// Process applies CORS headers, short-circuits OPTIONS preflight requests with
// 204 No Content, and sets Vary: Origin whenever origin-dependent headers are
// emitted.
func (m *CORSMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	origin := strings.TrimSpace(req.HeaderLine("Origin"))
	if origin == "" {
		return next.Handle(req)
	}

	isPublic := m.matchesPublicPrefix(req.Path())
	isPreflight := req.Method() == http.MethodOptions
	isSSL, _ := req.Is("ssl")

	probe := NewResponse()
	var built *Response
	if isPublic {
		builder := NewCorsBuilder(probe, origin, isSSL).
			AllowOrigin("*").
			AllowMethods(m.allowedMethods...).
			AllowHeaders(m.allowedHeaders...)
		if len(m.exposedHeaders) > 0 {
			builder.ExposeHeaders(m.exposedHeaders...)
		}
		if m.maxAge > 0 {
			builder.MaxAge(m.maxAge)
		}
		built = builder.Build()
	} else {
		origins := m.allowedOrigins
		if m.allowCredentials {
			// Browsers reject Access-Control-Allow-Origin: * with credentials.
			filtered := make([]string, 0, len(origins))
			for _, o := range origins {
				if o != "*" {
					filtered = append(filtered, o)
				}
			}
			origins = filtered
		}
		builder := NewCorsBuilder(probe, origin, isSSL).
			AllowOrigin(origins...).
			AllowMethods(m.allowedMethods...).
			AllowHeaders(m.allowedHeaders...)
		if len(m.exposedHeaders) > 0 {
			builder.ExposeHeaders(m.exposedHeaders...)
		}
		if m.allowCredentials {
			builder.AllowCredentials()
		}
		if m.maxAge > 0 {
			builder.MaxAge(m.maxAge)
		}
		built = builder.Build()
	}

	allowedOrigin := built.Header().Get("Access-Control-Allow-Origin")
	if allowedOrigin == "" {
		if m.rejectDisallowedOrigin {
			resp := NewResponse().SetStatus(http.StatusForbidden).SetBody("Origin not allowed")
			appendVary(resp, "Origin")
			return resp, nil
		}
		if isPreflight && req.HeaderLine("Access-Control-Request-Method") != "" {
			resp := NewResponse().SetStatus(http.StatusNoContent)
			appendVary(resp, "Origin")
			return resp, nil
		}
		resp, err := next.Handle(req)
		if err != nil || resp == nil {
			return resp, err
		}
		appendVary(resp, "Origin")
		return resp, nil
	}

	if isPreflight {
		resp := built.SetStatus(http.StatusNoContent)
		if allowedOrigin != "*" {
			appendVary(resp, "Origin")
		}
		appendVary(resp, "Access-Control-Request-Method")
		appendVary(resp, "Access-Control-Request-Headers")
		return resp, nil
	}

	resp, err := next.Handle(req)
	if err != nil || resp == nil {
		return resp, err
	}
	for _, name := range []string{
		"Access-Control-Allow-Origin",
		"Access-Control-Allow-Credentials",
		"Access-Control-Expose-Headers",
	} {
		if val := built.Header().Get(name); val != "" {
			resp.Header().Set(name, val)
		}
	}
	if allowedOrigin != "*" {
		appendVary(resp, "Origin")
	}
	return resp, nil
}

func (m *CORSMiddleware) matchesPublicPrefix(path string) bool {
	for _, prefix := range m.publicPrefixes {
		if prefix == "" {
			continue
		}
		if strings.HasSuffix(prefix, "/") {
			if strings.HasPrefix(path, prefix) || path == strings.TrimSuffix(prefix, "/") {
				return true
			}
			continue
		}
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func appendVary(resp *Response, token string) {
	if resp == nil || token == "" {
		return
	}
	existing := resp.Header().Values("Vary")
	var parts []string
	for _, line := range existing {
		for item := range strings.SplitSeq(line, ",") {
			t := strings.TrimSpace(item)
			if t == "" {
				continue
			}
			if strings.EqualFold(t, token) {
				return
			}
			parts = append(parts, t)
		}
	}
	parts = append(parts, token)
	resp.Header().Set("Vary", strings.Join(parts, ", "))
}
