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
| `Session` / `Cookie` | `cakehttp.Session` / `cakehttp.Cookie` |
| `Cake\Http\Client` | `client.New(...)` (`github.com/gocake-dev/gocake/cakehttp/client`) |
| `Cake\Network\Socket` | `network.NewSocket(...)` (`github.com/gocake-dev/gocake/network`) |

## Middleware pipeline

Add middleware (`SecurityHeadersMiddleware`, `CsrfProtectionMiddleware`,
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
and test mocking:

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
