package cakehttp

import (
	"fmt"
	"net/http"
)

// CrossOriginProtectionConfig configures CrossOriginProtectionMiddleware, an
// opt-in middleware wrapping Go's standard library net/http.CrossOriginProtection.
// It inspects browser Sec-Fetch-Site and Origin headers to reject cross-origin
// unsafe requests as a second layer alongside CsrfProtectionMiddleware.
type CrossOriginProtectionConfig struct {
	// TrustedOrigins are origins of the form "scheme://host[:port]" allowed to
	// send cross-origin unsafe requests. Each entry is passed to
	// (*http.CrossOriginProtection).AddTrustedOrigin.
	TrustedOrigins []string
	// InsecureBypassPatterns are http.ServeMux patterns exempted from
	// cross-origin checks (for example, webhook endpoints). Each entry is
	// passed to (*http.CrossOriginProtection).AddInsecureBypassPattern.
	InsecureBypassPatterns []string
	// SkipCheck, when non-nil and returning true for a request, bypasses the
	// cross-origin check.
	SkipCheck func(req *ServerRequest) bool
	// Protection, when non-nil, is used instead of creating a new
	// http.CrossOriginProtection. TrustedOrigins and InsecureBypassPatterns
	// are still applied to it when present.
	Protection *http.CrossOriginProtection
}

// CrossOriginProtectionMiddleware wraps net/http.CrossOriginProtection as a
// cakehttp.Middleware. Safe methods (GET, HEAD, OPTIONS) and same-origin or
// non-browser requests pass through; cross-origin unsafe requests are rejected
// with 403 Forbidden. It is safe for concurrent use and is meant to layer
// alongside CsrfProtectionMiddleware.
type CrossOriginProtectionMiddleware struct {
	protection *http.CrossOriginProtection
	skipCheck  func(req *ServerRequest) bool
}

// NewCrossOriginProtectionMiddleware returns a CrossOriginProtectionMiddleware
// configured from config. It returns an error if any entry in TrustedOrigins
// is rejected by (*http.CrossOriginProtection).AddTrustedOrigin.
func NewCrossOriginProtectionMiddleware(config CrossOriginProtectionConfig) (*CrossOriginProtectionMiddleware, error) {
	p := config.Protection
	if p == nil {
		p = http.NewCrossOriginProtection()
	}
	for _, origin := range config.TrustedOrigins {
		if err := p.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("cakehttp: invalid trusted origin %q: %w", origin, err)
		}
	}
	for _, pattern := range config.InsecureBypassPatterns {
		p.AddInsecureBypassPattern(pattern)
	}
	return &CrossOriginProtectionMiddleware{
		protection: p,
		skipCheck:  config.SkipCheck,
	}, nil
}

// Protection returns the underlying *http.CrossOriginProtection instance.
func (m *CrossOriginProtectionMiddleware) Protection() *http.CrossOriginProtection {
	return m.protection
}

// Process implements Middleware.
func (m *CrossOriginProtectionMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if m.skipCheck != nil && m.skipCheck(req) {
		return next.Handle(req)
	}
	httpReq := req.HTTPRequest()
	if httpReq != nil {
		method := req.Method()
		host := req.Host()
		if httpReq.Method != method || httpReq.Host != host {
			cp := *httpReq
			cp.Method = method
			cp.Host = host
			httpReq = &cp
		}
		if err := m.protection.Check(httpReq); err != nil {
			return nil, NewForbiddenError(err.Error())
		}
	}
	return next.Handle(req)
}
