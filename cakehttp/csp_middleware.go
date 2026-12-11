package cakehttp

import (
	"crypto/rand"
	"encoding/base64"
	"maps"
	"slices"
	"strings"
)

// CSPDirective configures a single Content-Security-Policy directive
// (matching paragonie/csp-builder directive arrays used by CakePHP's CspMiddleware).
type CSPDirective struct {
	Allow        []string
	Self         bool
	UnsafeInline bool
	UnsafeEval   bool
	None         bool
	Nonces       []string
}

// CSPBuilder constructs a Content-Security-Policy header and generates per-request nonces.
type CSPBuilder struct {
	directives map[string]CSPDirective
	reportOnly bool
}

// NewCSPBuilder creates a CSPBuilder from a directive map.
func NewCSPBuilder(directives map[string]CSPDirective) *CSPBuilder {
	cp := make(map[string]CSPDirective, len(directives))
	for k, d := range directives {
		cp[k] = CSPDirective{
			Allow:        slices.Clone(d.Allow),
			Self:         d.Self,
			UnsafeInline: d.UnsafeInline,
			UnsafeEval:   d.UnsafeEval,
			None:         d.None,
			Nonces:       slices.Clone(d.Nonces),
		}
	}
	return &CSPBuilder{directives: cp}
}

// Clone returns an independent copy of b so concurrent requests never share nonces.
func (b *CSPBuilder) Clone() *CSPBuilder {
	c := NewCSPBuilder(b.directives)
	c.reportOnly = b.reportOnly
	return c
}

// SetReportOnly switches between Content-Security-Policy and
// Content-Security-Policy-Report-Only headers.
func (b *CSPBuilder) SetReportOnly(reportOnly bool) *CSPBuilder {
	b.reportOnly = reportOnly
	return b
}

// Nonce generates a cryptographically random base64 nonce, appends it to
// directive (e.g. "script-src" or "style-src"), and returns the raw nonce value.
func (b *CSPBuilder) Nonce(directive string) string {
	raw := make([]byte, 18)
	_, _ = rand.Read(raw)
	nonce := base64.StdEncoding.EncodeToString(raw)
	d := b.directives[directive]
	d.Nonces = append(d.Nonces, nonce)
	b.directives[directive] = d
	return nonce
}

// Compile renders the Content-Security-Policy header value in deterministic directive order.
func (b *CSPBuilder) Compile() string {
	keys := slices.Sorted(maps.Keys(b.directives))
	parts := make([]string, 0, len(keys))
	for _, name := range keys {
		d := b.directives[name]
		tokens := make([]string, 0, 4+len(d.Allow)+len(d.Nonces))
		if d.None {
			tokens = append(tokens, "'none'")
		} else {
			if d.Self {
				tokens = append(tokens, "'self'")
			}
			if d.UnsafeInline {
				tokens = append(tokens, "'unsafe-inline'")
			}
			if d.UnsafeEval {
				tokens = append(tokens, "'unsafe-eval'")
			}
			tokens = append(tokens, d.Allow...)
			for _, n := range d.Nonces {
				tokens = append(tokens, "'nonce-"+n+"'")
			}
		}
		if len(tokens) == 0 {
			parts = append(parts, name)
		} else {
			parts = append(parts, name+" "+strings.Join(tokens, " "))
		}
	}
	return strings.Join(parts, "; ")
}

// InjectCSPHeader sets the compiled CSP header on resp.
func (b *CSPBuilder) InjectCSPHeader(resp *Response) *Response {
	header := "Content-Security-Policy"
	if b.reportOnly {
		header = "Content-Security-Policy-Report-Only"
	}
	resp.Header().Set(header, b.Compile())
	return resp
}

// CspConfig configures CspMiddleware options.
type CspConfig struct {
	// ScriptNonce attaches a per-request nonce as request attribute "cspScriptNonce"
	// and adds it to script-src.
	ScriptNonce bool
	// StyleNonce attaches a per-request nonce as request attribute "cspStyleNonce"
	// and adds it to style-src.
	StyleNonce bool
}

// CspMiddleware ports CakePHP's Http\Middleware\CspMiddleware, adding optional
// script/style nonces to the request and setting the Content-Security-Policy header.
type CspMiddleware struct {
	builder     *CSPBuilder
	scriptNonce bool
	styleNonce  bool
}

// NewCspMiddleware constructs a CspMiddleware using an existing CSPBuilder.
func NewCspMiddleware(builder *CSPBuilder, cfg CspConfig) *CspMiddleware {
	if builder == nil {
		builder = NewCSPBuilder(nil)
	}
	return &CspMiddleware{
		builder:     builder.Clone(),
		scriptNonce: cfg.ScriptNonce,
		styleNonce:  cfg.StyleNonce,
	}
}

// NewCspMiddlewareFromPolicy constructs a CspMiddleware directly from a directive map.
func NewCspMiddlewareFromPolicy(policy map[string]CSPDirective, cfg CspConfig) *CspMiddleware {
	return NewCspMiddleware(NewCSPBuilder(policy), cfg)
}

// Process clones the CSP builder per request, attaches any configured nonce
// attributes, invokes next, and injects the Content-Security-Policy header.
func (m *CspMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	b := m.builder.Clone()
	if m.scriptNonce {
		req = req.WithAttribute("cspScriptNonce", b.Nonce("script-src"))
	}
	if m.styleNonce {
		req = req.WithAttribute("cspStyleNonce", b.Nonce("style-src"))
	}
	resp, err := next.Handle(req)
	if err != nil {
		return nil, err
	}
	return b.InjectCSPHeader(resp), nil
}
