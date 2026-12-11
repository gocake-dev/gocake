package cakehttp

import (
	"regexp"
	"strconv"
	"strings"
)

// CorsBuilder builds Cross-Origin Resource Sharing (CORS) headers on a
// Response, porting CakePHP's Http\CorsBuilder.
type CorsBuilder struct {
	response *Response
	origin   string
	isSSL    bool
	headers  map[string]string
}

// NewCorsBuilder constructs a CorsBuilder for resp, origin, and isSSL.
func NewCorsBuilder(resp *Response, origin string, isSSL bool) *CorsBuilder {
	return &CorsBuilder{
		response: resp,
		origin:   origin,
		isSSL:    isSSL,
		headers:  map[string]string{},
	}
}

// Build applies the queued CORS headers to a copy of the response when Origin
// is non-empty and allowed, otherwise returning the response unchanged.
func (b *CorsBuilder) Build() *Response {
	resp := b.response
	if b.origin == "" {
		return resp
	}
	if _, ok := b.headers["Access-Control-Allow-Origin"]; !ok {
		return resp
	}
	for k, v := range b.headers {
		resp = resp.WithHeader(k, v)
	}
	return resp
}

// AllowOrigin configures allowed origins ("*", "*.example.com", "https://example.com").
func (b *CorsBuilder) AllowOrigin(domains ...string) *CorsBuilder {
	for _, domain := range domains {
		if domain == "*" {
			b.headers["Access-Control-Allow-Origin"] = "*"
			break
		}
		pattern := domain
		if !strings.Contains(domain, "://") {
			if b.isSSL {
				pattern = "https://" + domain
			} else {
				pattern = "http://" + domain
			}
		}
		reStr := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
		if re, err := regexp.Compile(reStr); err == nil && re.MatchString(b.origin) {
			b.headers["Access-Control-Allow-Origin"] = b.origin
			break
		}
	}
	return b
}

// AllowMethods sets Access-Control-Allow-Methods.
func (b *CorsBuilder) AllowMethods(methods ...string) *CorsBuilder {
	b.headers["Access-Control-Allow-Methods"] = strings.Join(methods, ", ")
	return b
}

// AllowCredentials sets Access-Control-Allow-Credentials: true.
func (b *CorsBuilder) AllowCredentials() *CorsBuilder {
	b.headers["Access-Control-Allow-Credentials"] = "true"
	return b
}

// AllowHeaders sets Access-Control-Allow-Headers.
func (b *CorsBuilder) AllowHeaders(headers ...string) *CorsBuilder {
	b.headers["Access-Control-Allow-Headers"] = strings.Join(headers, ", ")
	return b
}

// ExposeHeaders sets Access-Control-Expose-Headers.
func (b *CorsBuilder) ExposeHeaders(headers ...string) *CorsBuilder {
	b.headers["Access-Control-Expose-Headers"] = strings.Join(headers, ", ")
	return b
}

// MaxAge sets Access-Control-Max-Age.
func (b *CorsBuilder) MaxAge(seconds int) *CorsBuilder {
	b.headers["Access-Control-Max-Age"] = strconv.Itoa(seconds)
	return b
}
