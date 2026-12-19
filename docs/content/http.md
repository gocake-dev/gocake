---
title: "HTTP, Middleware, Client & Network"
linkTitle: "HTTP & Client"
group: "The Basics"
weight: 12
description: "Request and response handling, middleware queues, sessions, cookies, CSRF, the HTTP client, and TCP/TLS sockets."
---

The packages `github.com/gocake-dev/gocake/cakehttp`,
`github.com/gocake-dev/gocake/cakehttp/client`, and
`github.com/gocake-dev/gocake/network` port CakePHP 5's `Cake\Http` and
`Cake\Network` layers.

| CakePHP | gocake |
|---|---|
| `ServerRequest` / `Response` | `cakehttp.ServerRequest` / `cakehttp.Response` |
| `MiddlewareQueue` / `Runner` | `cakehttp.NewMiddlewareQueue()` / `cakehttp.NewRunner()` |
| `CsrfProtectionMiddleware` | `cakehttp.NewCsrfProtectionMiddleware(...)` |
| `SecurityHeadersMiddleware` | `cakehttp.NewSecurityHeadersMiddleware()` |
| `CORSMiddleware` | `cakehttp.NewCORSMiddleware(cakehttp.CORSConfig{...})` |
| `RequestIDMiddleware` | `cakehttp.NewRequestIDMiddleware(cakehttp.RequestIDConfig{...})` |
| `HealthMiddleware` | `cakehttp.NewHealthMiddleware(...)` (`/healthz`, `/readyz`) |
| `ServerConfig.TrustedProxies` | `cakehttp.ParseTrustedProxies(...)` / `TRUSTED_PROXIES` |
| `Session` / `Cookie` | `cakehttp.Session` / `cakehttp.Cookie` |
| `Cake\Http\Client` | `client.New(...)` (`github.com/gocake-dev/gocake/cakehttp/client`) |
| `Cake\Network\Socket` | `network.NewSocket(...)` (`github.com/gocake-dev/gocake/network`) |

## Middleware pipeline

Add middleware (`SecurityHeadersMiddleware`, `CORSMiddleware`,
`RequestIDMiddleware`, `CsrfProtectionMiddleware`,
`BodyParserMiddleware`, `EncryptedCookieMiddleware`, `HttpsEnforcerMiddleware`,
`RoutingMiddleware`, `ErrorHandlerMiddleware`, and `CspMiddleware`) to a
`MiddlewareQueue`:

```go
// BuildMiddlewareStack wires security headers on a MiddlewareQueue.
func BuildMiddlewareStack() *cakehttp.MiddlewareQueue {
	headers := cakehttp.NewSecurityHeadersMiddleware().
		SetXFrameOptions("sameorigin", "").
		NoSniff()
	queue := cakehttp.NewMiddlewareQueue()
	queue.Add(headers)
	return queue
}
```

## Health checks (`/healthz` and `/readyz`)

`cakehttp.NewHealthMiddleware` answers `GET` and `HEAD` requests on `LivePath`
(default `/healthz`) and `ReadyPath` (default `/readyz`) with
`Cache-Control: no-store` JSON payloads, passing all other paths and methods
through to `next`:

- `/healthz` returns `200 OK` with `{"status":"ok"}`.
- `/readyz` runs every named `cakehttp.HealthCheck` concurrently under
  `Timeout` (default `5s`), returning `200 OK` with
  `{"status":"ok","checks":{"db":"ok"}}` when all checks pass, or
  `503 Service Unavailable` with
  `{"status":"unhealthy","checks":{"db":"unhealthy"}}` when any check fails
  (set `ExposeDetails: true` to include `"error: ..."` messages).

```go
// AddHealthChecks registers /healthz liveness and /readyz readiness endpoints.
func AddHealthChecks(queue *cakehttp.MiddlewareQueue, pingDB func(context.Context) error) *cakehttp.MiddlewareQueue {
	return queue.Add(cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Timeout: 2 * time.Second,
		Checks: map[string]cakehttp.HealthCheck{
			"db": pingDB,
		},
	}))
}
```

## Trusted proxies (CIDR allowlist)

In production behind a reverse proxy or load balancer, configure
`ServerConfig.TrustedProxies` (or the `TRUSTED_PROXIES` environment variable
with comma-separated IPs or CIDRs, parsed via `cakehttp.ParseTrustedProxies`).
When `TrustedProxies` is non-empty, `cakehttp.Server` trusts `X-Forwarded-*`
headers only when the peer IP (`r.RemoteAddr`) matches the allowlist (tested
with `cakehttp.IsTrustedProxy`), ignoring spoofed headers from untrusted peers:

```go
// NewServerWithTrustedProxies configures a cakehttp.Server whose
// X-Forwarded-* headers are honored only when the peer IP matches rawCIDRs.
func NewServerWithTrustedProxies(app cakehttp.Application, rawCIDRs string) (*cakehttp.Server, error) {
	prefixes, err := cakehttp.ParseTrustedProxies(rawCIDRs)
	if err != nil {
		return nil, err
	}
	cfg := cakehttp.ServerConfig{
		TrustedProxies: prefixes,
	}
	return cakehttp.NewServer(app, cfg, nil), nil
}
```

## Typed Request Input Helpers

`*cakehttp.ServerRequest` provides typed readers (`DataString`, `DataInt`,
`DataBool`, `DataIntSlice`, and `ParamInt`) that work uniformly across
`application/x-www-form-urlencoded` and `application/json` bodies:

```go
// ReadTicketInput reads form-urlencoded or JSON request fields uniformly.
func ReadTicketInput(req *cakehttp.ServerRequest) (ticketID int, subject string, internal bool, tagIDs []int, err error) {
	ticketID, err = req.ParamInt("ticket_id")
	if err != nil {
		return 0, "", false, nil, err
	}
	subject = req.DataString("subject")
	internal = req.DataBool("is_internal")
	tagIDs = req.DataIntSlice("tag_ids")
	return ticketID, subject, internal, tagIDs, nil
}
```

## Outgoing HTTP requests (`cakehttp/client`)

`github.com/gocake-dev/gocake/cakehttp/client` provides CakePHP's HTTP
client with cookie jars, redirects, authentication adapters, multipart uploads,
test mocking, and built-in SSRF protection via `client.EgressPolicy` /
`client.NewSafeDialContext`:

- Set `HTTPAdapter.EgressPolicy` or pass `"egress_policy": &client.EgressPolicy{...}`
  in `client.New(...)` to resolve DNS at dial time, block private, loopback,
  link-local, CGNAT, multicast, unspecified, cloud-metadata (`169.254.0.0/16`),
  and IPv4-mapped IPv6 (`::ffff:127.0.0.1`) addresses with `client.ErrEgressBlocked`,
  and dial the validated IP literal directly (preventing DNS rebinding TOCTOU).
- Supports `AllowedSchemes` (default `["http", "https"]`; set `[]string{"https"}`
  to require HTTPS), `AllowedHosts`, `AllowedCIDRs`, `AllowedPorts` (default
  `[80, 443]`), `BlockRedirects` (blocked by default when a policy is active
  unless `AllowRedirects: true`), `ValidateURL`, and a custom `Resolver` for
  deterministic tests.
- Use `client.NewSafeHTTPClient(policy, opts...)` when passing a standard-library
  `*http.Client` to third-party SDKs (such as LLM or webhook SDKs); it disables
  proxies, dials through `NewSafeDialContext`, validates URLs against
  `AllowedSchemes`/`AllowedHosts`, and blocks redirects with
  `client.ErrEgressRedirectBlocked` (wrapped with `client.ErrEgressBlocked`):

```go
// NewHTTPSOnlySDKClient builds an SSRF-guarded *http.Client for third-party
// SDKs: only public HTTPS endpoints on port 443 are permitted, proxies are
// disabled, and redirects are blocked.
func NewHTTPSOnlySDKClient() *http.Client {
	policy := client.DefaultEgressPolicy()
	policy.AllowedSchemes = []string{"https"}
	policy.AllowedPorts = []int{443}
	return client.NewSafeHTTPClient(policy, client.WithResponseHeaderTimeout(30*time.Second))
}
```

### CORS and Request-ID middleware (`cakehttp`)

- `cakehttp.NewCORSMiddleware(cakehttp.CORSConfig{...})` wraps `CorsBuilder`
  into full middleware with `204 No Content` `OPTIONS` preflight short-circuit,
  strict `AllowedOrigins` allowlists (optional `RejectDisallowedOrigin` `403`,
  per-path `PublicPrefixes` for embeddable routes), and proper `Vary: Origin`.
- `cakehttp.NewRequestIDMiddleware(cakehttp.RequestIDConfig{...})` assigns a
  cryptographically random UUID (or sanitized incoming header when
  `TrustIncoming: true`), stores it in `req.Context()` (`cakehttp.RequestID(ctx)`)
  and `req.Attribute("requestId")`, emits the `X-Request-ID` response header,
  and exposes `cakehttp.RequestIDLogAttr(ctx)` for `slog` integration.

```go
// FetchJSON calls an HTTP endpoint using cakehttp/client.Client and decodes JSON.
func FetchJSON(baseURL string) (map[string]any, error) {
	c := client.New(map[string]any{"timeout": 5})
	resp, err := c.Get(baseURL+"/status", nil)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Body().Bytes(), &out); err != nil {
		return nil, err
	}
	return out, nil
}
```

## Low-level TCP and TLS sockets (`network`)

`github.com/gocake-dev/gocake/network` ports `Cake\Network\Socket` with
context-aware connect, read, write, and TLS upgrade support:

```go
// ReadBanner connects to a TCP server using network.Socket and reads its greeting.
func ReadBanner(ctx context.Context, host string, port int) (string, error) {
	sock := network.NewSocket(map[string]any{
		"host":    host,
		"port":    port,
		"timeout": 2,
	})
	if err := sock.Connect(ctx); err != nil {
		return "", err
	}
	defer func() { _ = sock.Disconnect() }()
	b, err := sock.Read(ctx, 256)
	return string(b), err
}
```
