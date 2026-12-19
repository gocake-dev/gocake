// Package httpguide holds tested samples for cakehttp, cakehttp/client, and network.
package httpguide

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakehttp/client"
	"github.com/gocake-dev/gocake/network"
)

// BuildMiddlewareStack wires security headers on a MiddlewareQueue.
func BuildMiddlewareStack() *cakehttp.MiddlewareQueue {
	headers := cakehttp.NewSecurityHeadersMiddleware().
		SetXFrameOptions("sameorigin", "").
		NoSniff()
	queue := cakehttp.NewMiddlewareQueue()
	queue.Add(headers)
	return queue
}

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

// HandlerOK is a minimal cakehttp.Handler responding with 200 OK.
func HandlerOK(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	resp, err := cakehttp.NewResponse().WithStatus(http.StatusOK)
	if err != nil {
		return nil, err
	}
	return resp.WithStringBody("ok"), nil
}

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

// AddHealthChecks registers /healthz liveness and /readyz readiness endpoints.
func AddHealthChecks(queue *cakehttp.MiddlewareQueue, pingDB func(context.Context) error) *cakehttp.MiddlewareQueue {
	return queue.Add(cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Timeout: 2 * time.Second,
		Checks: map[string]cakehttp.HealthCheck{
			"db": pingDB,
		},
	}))
}

// NewHTTPSOnlySDKClient builds an SSRF-guarded *http.Client for third-party
// SDKs: only public HTTPS endpoints on port 443 are permitted, proxies are
// disabled, and redirects are blocked.
func NewHTTPSOnlySDKClient() *http.Client {
	policy := client.DefaultEgressPolicy()
	policy.AllowedSchemes = []string{"https"}
	policy.AllowedPorts = []int{443}
	return client.NewSafeHTTPClient(policy, client.WithResponseHeaderTimeout(30*time.Second))
}
