package httpguide

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestHTTPGuideSamples(t *testing.T) {
	q := BuildMiddlewareStack()
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	resp, err := cakehttp.NewRunner().Run(q, req, cakehttp.HandlerFunc(HandlerOK))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header: %v", resp.Header())
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	body, err := FetchJSON(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if body["ok"] != true {
		t.Fatalf("FetchJSON = %v", body)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = conn.Write([]byte("HELLO\r\n"))
		_ = conn.Close()
	}()
	addr := ln.Addr().(*net.TCPAddr)
	banner, err := ReadBanner(context.Background(), "127.0.0.1", addr.Port)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(banner, "HELLO") {
		t.Fatalf("banner = %q", banner)
	}

	// Health check middleware sample
	hq := AddHealthChecks(cakehttp.NewMiddlewareQueue(), func(context.Context) error { return nil })
	liveResp, err := cakehttp.NewRunner().Run(hq, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/healthz", nil)), cakehttp.HandlerFunc(HandlerOK))
	if err != nil || liveResp.StatusCode() != http.StatusOK {
		t.Fatalf("/healthz = (%v, %v)", liveResp, err)
	}
	readyResp, err := cakehttp.NewRunner().Run(hq, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), cakehttp.HandlerFunc(HandlerOK))
	if err != nil || readyResp.StatusCode() != http.StatusOK {
		t.Fatalf("/readyz = (%v, %v)", readyResp, err)
	}
	failQ := AddHealthChecks(cakehttp.NewMiddlewareQueue(), func(context.Context) error { return errors.New("down") })
	failResp, err := cakehttp.NewRunner().Run(failQ, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), cakehttp.HandlerFunc(HandlerOK))
	if err != nil || failResp.StatusCode() != http.StatusServiceUnavailable {
		t.Fatalf("unhealthy /readyz = (%v, %v)", failResp, err)
	}

	// TrustedProxies sample
	var gotClientIP string
	var gotSecure bool
	app := cakehttp.NewBaseApplication("", nil, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		gotClientIP = req.ClientIP()
		gotSecure = req.IsSecure()
		return HandlerOK(req)
	}))
	proxySrv, err := NewServerWithTrustedProxies(app, "10.0.0.0/8,127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	untrustedReq := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	untrustedReq.RemoteAddr = "198.51.100.20:1234"
	untrustedReq.Header.Set("X-Forwarded-Proto", "https")
	untrustedReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	w := httptest.NewRecorder()
	proxySrv.ServeHTTP(w, untrustedReq)
	if gotSecure || gotClientIP != "198.51.100.20" {
		t.Fatalf("untrusted peer: secure=%v clientIP=%q", gotSecure, gotClientIP)
	}

	trustedReq := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	trustedReq.RemoteAddr = "10.1.2.3:1234"
	trustedReq.Header.Set("X-Forwarded-Proto", "https")
	trustedReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	w = httptest.NewRecorder()
	proxySrv.ServeHTTP(w, trustedReq)
	if !gotSecure || gotClientIP != "1.2.3.4" {
		t.Fatalf("trusted peer: secure=%v clientIP=%q", gotSecure, gotClientIP)
	}
}
