package httpguide

import (
	"context"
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
}
