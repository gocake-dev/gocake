package cakehttp

import (
	"fmt"
	"slices"
	"strings"
)

// The values SecurityHeadersMiddleware accepts, CakePHP's class constants.
const (
	ContentTypeNoSniff = "nosniff"
	DownloadNoOpen     = "noopen"

	ReferrerNoReferrer                  = "no-referrer"
	ReferrerNoReferrerWhenDowngrade     = "no-referrer-when-downgrade"
	ReferrerOrigin                      = "origin"
	ReferrerOriginWhenCrossOrigin       = "origin-when-cross-origin"
	ReferrerSameOrigin                  = "same-origin"
	ReferrerStrictOrigin                = "strict-origin"
	ReferrerStrictOriginWhenCrossOrigin = "strict-origin-when-cross-origin"
	ReferrerUnsafeURL                   = "unsafe-url"

	FrameDeny       = "deny"
	FrameSameOrigin = "sameorigin"
	FrameAllowFrom  = "allow-from"

	XSSBlock        = "block"
	XSSEnabledBlock = "1; mode=block"
	XSSEnabled      = "1"
	XSSDisabled     = "0"

	CrossDomainAll           = "all"
	CrossDomainNone          = "none"
	CrossDomainMasterOnly    = "master-only"
	CrossDomainByContentType = "by-content-type"
	CrossDomainByFTPFilename = "by-ftp-filename"
)

// SecurityHeadersMiddleware adds security headers to every response that
// passes through it (CakePHP's SecurityHeadersMiddleware). It starts with
// no headers; the methods add them and return the middleware, so they
// chain. They are meant for start-up: a value that is not one of the
// allowed ones is a programming error and panics with the message CakePHP's
// InvalidArgumentException carries. Once in a queue the middleware is only
// read, so it is safe for concurrent use.
//
// The headers are set on responses the next handler returns. A request
// that ends with an error has its page rendered further out, by the error
// handling, without them.
type SecurityHeadersMiddleware struct {
	names   []string
	headers map[string]string
}

// NewSecurityHeadersMiddleware returns a middleware that adds no headers
// yet.
func NewSecurityHeadersMiddleware() *SecurityHeadersMiddleware {
	return &SecurityHeadersMiddleware{headers: map[string]string{}}
}

func (m *SecurityHeadersMiddleware) set(name, value string) *SecurityHeadersMiddleware {
	if _, ok := m.headers[name]; !ok {
		m.names = append(m.names, name)
	}
	m.headers[name] = value
	return m
}

// NoSniff sets X-Content-Type-Options: nosniff.
func (m *SecurityHeadersMiddleware) NoSniff() *SecurityHeadersMiddleware {
	return m.set("X-Content-Type-Options", ContentTypeNoSniff)
}

// NoOpen sets X-Download-Options: noopen.
func (m *SecurityHeadersMiddleware) NoOpen() *SecurityHeadersMiddleware {
	return m.set("X-Download-Options", DownloadNoOpen)
}

// SetReferrerPolicy sets Referrer-Policy; "" is ReferrerSameOrigin, CakePHP's
// default argument.
func (m *SecurityHeadersMiddleware) SetReferrerPolicy(policy string) *SecurityHeadersMiddleware {
	if policy == "" {
		policy = ReferrerSameOrigin
	}
	checkValues(policy, []string{
		ReferrerNoReferrer, ReferrerNoReferrerWhenDowngrade, ReferrerOrigin, ReferrerOriginWhenCrossOrigin,
		ReferrerSameOrigin, ReferrerStrictOrigin, ReferrerStrictOriginWhenCrossOrigin, ReferrerUnsafeURL,
	})
	return m.set("Referrer-Policy", policy)
}

// SetXFrameOptions sets X-Frame-Options; "" is FrameSameOrigin. With
// FrameAllowFrom, url names the page allowed to frame and must not be
// empty.
func (m *SecurityHeadersMiddleware) SetXFrameOptions(option, url string) *SecurityHeadersMiddleware {
	if option == "" {
		option = FrameSameOrigin
	}
	checkValues(option, []string{FrameDeny, FrameSameOrigin, FrameAllowFrom})
	if option == FrameAllowFrom {
		if url == "" {
			panic(fmt.Errorf("cakehttp: the 2nd arg $url can not be empty when `allow-from` is used"))
		}
		option += " " + url
	}
	return m.set("X-Frame-Options", option)
}

// SetXSSProtection sets X-XSS-Protection; "" and XSSBlock both mean
// XSSEnabledBlock.
func (m *SecurityHeadersMiddleware) SetXSSProtection(mode string) *SecurityHeadersMiddleware {
	if mode == "" || mode == XSSBlock {
		mode = XSSEnabledBlock
	}
	checkValues(mode, []string{XSSEnabled, XSSDisabled, XSSEnabledBlock})
	return m.set("X-XSS-Protection", mode)
}

// SetCrossDomainPolicy sets X-Permitted-Cross-Domain-Policies; "" is
// CrossDomainAll.
func (m *SecurityHeadersMiddleware) SetCrossDomainPolicy(policy string) *SecurityHeadersMiddleware {
	if policy == "" {
		policy = CrossDomainAll
	}
	checkValues(policy, []string{
		CrossDomainAll, CrossDomainNone, CrossDomainMasterOnly,
		CrossDomainByContentType, CrossDomainByFTPFilename,
	})
	return m.set("X-Permitted-Cross-Domain-Policies", policy)
}

// SetPermissionsPolicy sets Permissions-Policy to policy as given.
func (m *SecurityHeadersMiddleware) SetPermissionsPolicy(policy string) *SecurityHeadersMiddleware {
	return m.set("Permissions-Policy", policy)
}

// ContentSecurityPolicySelf lets a page load scripts, styles, fonts,
// frames and connections from its own origin only, so an injected inline
// script, inline style or event handler does not run. Images may also be
// data: URLs, which Bootstrap's stylesheet uses for the icons of selects,
// checkboxes and the navbar toggler. The default layout, the template sets
// and the embedded assets work under it.
const ContentSecurityPolicySelf = "default-src 'self'; img-src 'self' data:"

// SetContentSecurityPolicy sets Content-Security-Policy to policy as
// given, for example ContentSecurityPolicySelf. CakePHP builds this
// header in a separate CspMiddleware on a third-party builder; gocake
// takes the policy string. A policy with a line break is a programming
// error and panics.
func (m *SecurityHeadersMiddleware) SetContentSecurityPolicy(policy string) *SecurityHeadersMiddleware {
	if strings.ContainsAny(policy, "\r\n") {
		panic(fmt.Errorf("cakehttp: a Content-Security-Policy cannot contain a line break: %q", policy))
	}
	return m.set("Content-Security-Policy", policy)
}

// checkValues panics unless value is one of allowed.
func checkValues(value string, allowed []string) {
	if slices.Contains(allowed, value) {
		return
	}
	quoted := make([]string, len(allowed))
	for i, a := range allowed {
		quoted[i] = "`" + a + "`"
	}
	panic(fmt.Errorf("cakehttp: invalid arg `%s`, use one of these: %s", value, strings.Join(quoted, ", ")))
}

// Process sets the headers on the response next returns.
func (m *SecurityHeadersMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	resp, err := next.Handle(req)
	if err != nil || resp == nil {
		return resp, err
	}
	h := resp.Header()
	for _, name := range m.names {
		h.Set(name, m.headers[name])
	}
	return resp, nil
}
