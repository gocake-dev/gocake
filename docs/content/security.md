---
title: "Security"
linkTitle: "Security"
group: "Security"
weight: 5
description: "CSRF protection, opt-in cross-origin request protection using net/http.CrossOriginProtection, and security response headers."
---

Applications in gocake combine CakePHP's token-based CSRF protection with
Go's standard library cross-origin protection and response security headers,
all provided by `github.com/gocake-dev/gocake/cakehttp`.

## CSRF protection and Cross-Origin protection

`cakehttp.CsrfProtectionMiddleware` implements CakePHP's double-submit cookie
protection: a `GET` request receives an HMAC-signed token cookie, and unsafe
requests (`POST`, `PUT`, `PATCH`, `DELETE`, or requests with a parsed body)
must return the salted token in the `_csrfToken` form field or the
`X-CSRF-Token` header. Setting `HostPrefix: true` names the cookie
`__Host-csrfToken`, forcing `Secure`, `Path=/`, and no `Domain` so subdomains
or plain-HTTP responses cannot plant a cookie.

As an opt-in second layer beside the CSRF token,
`cakehttp.CrossOriginProtectionMiddleware` wraps Go's standard library
`net/http.CrossOriginProtection`. It inspects the browser's `Sec-Fetch-Site`
and `Origin` headers and rejects cross-origin unsafe requests with `403
Forbidden` before the request reaches the application, while allowing safe
methods (`GET`, `HEAD`, `OPTIONS`), same-origin requests, non-browser clients
that omit those headers, and any explicitly trusted origins or bypass patterns.
`CrossOriginProtectionMiddleware` is an addition to CakePHP.

```go
// LayeredCSRF adds CrossOriginProtectionMiddleware ahead of
// CsrfProtectionMiddleware so browsers' Sec-Fetch-Site and Origin headers
// provide a second layer of protection beside the double-submit CSRF token.
func LayeredCSRF(queue *cakehttp.MiddlewareQueue) (*cakehttp.MiddlewareQueue, error) {
	crossOrigin, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{
		TrustedOrigins:         []string{"https://partner.example"},
		InsecureBypassPatterns: []string{"/webhooks/"},
	})
	if err != nil {
		return nil, err
	}
	csrf := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{
		HostPrefix: true,
	})
	return queue.Add(crossOrigin).Add(csrf), nil
}
```

| Option | Purpose |
|---|---|
| `TrustedOrigins` | Origins of the form `"scheme://host[:port]"` allowed to send cross-origin unsafe requests (`(*http.CrossOriginProtection).AddTrustedOrigin`). Invalid entries return an error from `NewCrossOriginProtectionMiddleware`. |
| `InsecureBypassPatterns` | `http.ServeMux` path patterns exempted from cross-origin checks, such as third-party webhooks (`(*http.CrossOriginProtection).AddInsecureBypassPattern`). |
| `SkipCheck` | Callback `func(*cakehttp.ServerRequest) bool` to skip the check dynamically for matching requests. |
| `Protection` | Optional pre-configured `*http.CrossOriginProtection` instance. |

Behind a reverse proxy, enable `ServerConfig.TrustProxy` (or configure
`WithTrustedProxies`) so `Origin` comparisons use the forwarded host when
`Sec-Fetch-Site` is absent.

## Security headers

`cakehttp.SecurityHeadersMiddleware` sets standard browser defence headers on
responses:

```go
// SecurityHeaders configures the standard response headers for an application.
func SecurityHeaders() *cakehttp.SecurityHeadersMiddleware {
	return cakehttp.NewSecurityHeadersMiddleware().
		SetReferrerPolicy(cakehttp.ReferrerSameOrigin).
		SetXFrameOptions(cakehttp.FrameSameOrigin, "").
		NoSniff().
		SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf)
}
```

For per-request CSP nonces and report-only policies, see `cakehttp.CspMiddleware`.
For rate limiting and authorization, see [Rate limiting](/rate-limiting/) and
[Authorization](/authorization/).
