package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp/client"
)

// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsGet
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsExplicitCafileWins
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsGetWithBody
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsPost
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsPut
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsHead
func TestHTTPAdapterBuildOptionsBasic(t *testing.T) {
	adapter := client.NewHTTPAdapter()
	adapter.DefaultCAFile = "/default/ca-bundle.pem"

	t.Run("GET with timeout and Cookie", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodGet, map[string]string{
			"Cookie": "testing=value",
		}, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{"timeout": 5})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.URL != "http://localhost/things" || cfg.Method != client.MethodGet || cfg.ProtocolVersion != "1.1" {
			t.Fatalf("unexpected basic cfg: %+v", cfg)
		}
		if cfg.Timeout != 5*time.Second || cfg.SSLCAFile != "/default/ca-bundle.pem" {
			t.Fatalf("timeout=%v cafile=%q", cfg.Timeout, cfg.SSLCAFile)
		}
		wantHeaders := []string{"Cookie: testing=value", "Connection: close", "User-Agent: CakePHP"}
		if !slices.Equal(cfg.Headers, wantHeaders) {
			t.Fatalf("headers=%v want=%v", cfg.Headers, wantHeaders)
		}
	})

	t.Run("explicit ssl_cafile wins over default", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodGet, nil, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{
			"ssl_cafile": "/custom/ca-bundle.pem",
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SSLCAFile != "/custom/ca-bundle.pem" {
			t.Fatalf("got cafile %q, want /custom/ca-bundle.pem", cfg.SSLCAFile)
		}
	})

	t.Run("GET with body", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodGet, map[string]string{
			"Cookie": "testing=value",
		}, `{"some":"body"}`)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{"timeout": 5})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Method != client.MethodGet || cfg.Body != `{"some":"body"}` || cfg.Timeout != 5*time.Second {
			t.Fatalf("unexpected cfg: method=%s body=%q timeout=%v", cfg.Method, cfg.Body, cfg.Timeout)
		}
	})

	t.Run("POST with form data", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodPost, map[string]string{
			"Cookie": "testing=value",
		}, []client.Field{
			{Name: "name", Value: "cakephp"},
			{Name: "yes", Value: 1},
		})
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Method != client.MethodPost || cfg.Body != "name=cakephp&yes=1" {
			t.Fatalf("method=%s body=%q", cfg.Method, cfg.Body)
		}
		if !slices.Contains(cfg.Headers, "Content-Type: application/x-www-form-urlencoded") {
			t.Fatalf("missing form content-type in %v", cfg.Headers)
		}
	})

	t.Run("PUT", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodPut, map[string]string{
			"Cookie": "testing=value",
		}, nil)
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Method != client.MethodPut || cfg.Body != "" {
			t.Fatalf("method=%s body=%q", cfg.Method, cfg.Body)
		}
	})

	t.Run("HEAD", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodHead, map[string]string{
			"Cookie": "testing=value",
		}, nil)
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Method != client.MethodHead || cfg.Body != "" {
			t.Fatalf("method=%s body=%q", cfg.Method, cfg.Body)
		}
	})
}

// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsJsonPost
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsSsl
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsProxy
// Ports: Http/Client/Adapter/CurlTest::testBuildOptionsProtocolVersion
func TestHTTPAdapterBuildOptionsAdvanced(t *testing.T) {
	adapter := client.NewHTTPAdapter()

	t.Run("JSON POST", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]int{"a": 1, "b": 2})
		req := client.MustRequest("http://localhost/things", client.MethodPost, map[string]string{
			"Content-type": "application/json",
		}, string(raw))
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Body != string(raw) || !slices.Contains(cfg.Headers, "Content-type: application/json") {
			t.Fatalf("body=%q headers=%v", cfg.Body, cfg.Headers)
		}
	})

	t.Run("SSL options", func(t *testing.T) {
		req := client.MustRequest("https://localhost/things", client.MethodGet, nil, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{
			"ssl_verify_host":       true,
			"ssl_verify_peer":       true,
			"ssl_verify_peer_name":  true,
			"ssl_verify_depth":      9000,
			"ssl_allow_self_signed": false,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.SSLVerifyPeer || !cfg.SSLVerifyHost || !cfg.SSLVerifyPeerName || cfg.TLSConfig.InsecureSkipVerify {
			t.Fatalf("unexpected SSL cfg: %+v", cfg)
		}
	})

	t.Run("proxy options", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodGet, nil, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{
			"proxy": map[string]any{
				"proxy":    "127.0.0.1:8080",
				"username": "frodo",
				"password": "one_ring",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ProxyURL != "127.0.0.1:8080" || cfg.ProxyUser != "frodo" || cfg.ProxyPass != "one_ring" {
			t.Fatalf("unexpected proxy cfg: %+v", cfg)
		}
	})

	t.Run("HTTP/2 protocol version", func(t *testing.T) {
		req := client.MustRequest("http://localhost/things", client.MethodGet, nil, nil).WithProtocolVersion("2")
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.ForceHTTP2 || cfg.ProtocolVersion != "2" {
			t.Fatalf("expected HTTP/2 enabled, got %+v", cfg)
		}
	})
}

// Ports: Http/Client/Adapter/CurlTest::testSendLive
// Ports: Http/Client/Adapter/CurlTest::testSendLiveResponseCheck
// Ports: Http/Client/Adapter/CurlTest::testNetworkException
func TestHTTPAdapterLiveAndNetworkErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("send live via httptest", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("User-Agent") != "CakePHP TestSuite" {
				t.Errorf("got UA %q", r.Header.Get("User-Agent"))
			}
			if r.Header.Get("Cookie") != "testing=value" {
				t.Errorf("got Cookie %q", r.Header.Get("Cookie"))
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("hello"))
		}))
		defer srv.Close()

		adapter := client.NewHTTPAdapter()
		req := client.MustRequest(srv.URL, client.MethodGet, map[string]string{
			"User-Agent": "CakePHP TestSuite",
			"Cookie":     "testing=value",
		}, nil)
		responses, err := adapter.Send(ctx, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(responses) != 1 || len(responses[0].Headers()) == 0 {
			t.Fatalf("unexpected responses: %+v", responses)
		}
	})

	t.Run("send live TLS response check", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte("<html><body>CakePHP API</body></html>"))
		}))
		defer srv.Close()

		adapter := client.NewHTTPAdapter()
		adapter.Transport = srv.Client().Transport
		req := client.MustRequest(srv.URL+"/3.0/", client.MethodGet, map[string]string{
			"User-Agent": "CakePHP TestSuite",
		}, nil)
		responses, err := adapter.Send(ctx, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(responses) != 1 {
			t.Fatalf("got %d responses, want 1", len(responses))
		}
		resp := responses[0]
		if !resp.HasHeader("Date") || !resp.HasHeader("Content-type") {
			t.Fatalf("missing headers: %v", resp.Headers())
		}
		if !strings.Contains(resp.Body().Contents(), "<html") {
			t.Fatalf("expected html body")
		}
	})

	t.Run("network error on unreachable local server", func(t *testing.T) {
		// Start and immediately close a local server so the port refuses connections without any external network access.
		srv := httptest.NewServer(http.NotFoundHandler())
		closedURL := srv.URL
		srv.Close()

		adapter := client.NewHTTPAdapter()
		req := client.MustRequest(closedURL, client.MethodGet, nil, nil)
		_, err := adapter.Send(ctx, req, map[string]any{"timeout": 2})
		var netErr *client.NetworkError
		if !errors.As(err, &netErr) || !errors.Is(err, client.ErrNetwork) {
			t.Fatalf("expected NetworkError, got %T: %v", err, err)
		}
	})
}

// Ports: Http/Client/Adapter/StreamTest::testBuildingContextHeader
// Ports: Http/Client/Adapter/StreamTest::testSendContextContentString
// Ports: Http/Client/Adapter/StreamTest::testSendContextContentArray
// Ports: Http/Client/Adapter/StreamTest::testSendContextContentArrayFiles
// Ports: Http/Client/Adapter/StreamTest::testSendContextSsl
// Ports: Http/Client/Adapter/StreamTest::testSendContextSslNoVerifyPeerName
func TestHTTPAdapterStreamContext(t *testing.T) {
	adapter := client.NewHTTPAdapter()

	t.Run("building context header", func(t *testing.T) {
		req := client.MustRequest("http://localhost", client.MethodGet, []client.HeaderEntry{
			{Name: "User-Agent", Values: []string{"CakePHP TestSuite"}},
			{Name: "Content-Type", Values: []string{"application/json"}},
			{Name: "Cookie", Values: []string{"a=b; c=do%20it"}},
		}, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{"redirect": 20})
		if err != nil {
			t.Fatal(err)
		}
		wantHeader := strings.Join([]string{
			"User-Agent: CakePHP TestSuite",
			"Content-Type: application/json",
			"Cookie: a=b; c=do%20it",
			"Connection: close",
		}, "\r\n")
		if cfg.HeaderString != wantHeader {
			t.Fatalf("got:\n%s\nwant:\n%s", cfg.HeaderString, wantHeader)
		}
		if cfg.MaxRedirects != 0 || !cfg.IgnoreErrors {
			t.Fatalf("max_redirects=%d ignore_errors=%v", cfg.MaxRedirects, cfg.IgnoreErrors)
		}
	})

	t.Run("context content string", func(t *testing.T) {
		content := `{"a":"b"}`
		req := client.MustRequest("http://localhost", client.MethodGet, []client.HeaderEntry{
			{Name: "Content-Type", Values: []string{"application/json"}},
		}, content)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{"redirect": 20})
		if err != nil {
			t.Fatal(err)
		}
		wantHeader := strings.Join([]string{
			"Content-Type: application/json",
			"Connection: close",
			"User-Agent: CakePHP",
		}, "\r\n")
		if cfg.HeaderString != wantHeader || cfg.Body != content {
			t.Fatalf("header=%q body=%q", cfg.HeaderString, cfg.Body)
		}
	})

	t.Run("context content array", func(t *testing.T) {
		req := client.MustRequest("http://localhost", client.MethodGet, nil, map[string]any{"a": "my value"})
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantPrefix := strings.Join([]string{
			"Connection: close",
			"User-Agent: CakePHP",
			"Content-Type: application/x-www-form-urlencoded",
		}, "\r\n")
		if !strings.HasPrefix(cfg.HeaderString, wantPrefix) || !strings.Contains(cfg.Body, "a=my+value") {
			t.Fatalf("header=%q body=%q", cfg.HeaderString, cfg.Body)
		}
	})

	t.Run("context content array files", func(t *testing.T) {
		tmp := filepath.Join(t.TempDir(), "VERSION.txt")
		if err := os.WriteFile(tmp, []byte("5.0.0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := os.Open(tmp)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = fh.Close() }()

		req := client.MustRequest("http://localhost", client.MethodGet, nil, map[string]any{"upload": fh})
		cfg, err := adapter.BuildTransportConfig(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(cfg.HeaderString, "Content-Type: multipart/form-data") ||
			!strings.Contains(cfg.HeaderString, "Connection: close\r\n") ||
			!strings.Contains(cfg.HeaderString, "User-Agent: CakePHP") ||
			!strings.Contains(cfg.Body, `name="upload"`) ||
			!strings.Contains(cfg.Body, `filename="VERSION.txt"`) {
			t.Fatalf("unexpected multipart cfg: header=%q body=%q", cfg.HeaderString, cfg.Body)
		}
	})

	t.Run("context SSL verify peer name true", func(t *testing.T) {
		req := client.MustRequest("https://localhost.com/test.html", client.MethodGet, nil, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{
			"ssl_verify_host":       true,
			"ssl_verify_peer":       true,
			"ssl_verify_peer_name":  true,
			"ssl_verify_depth":      9000,
			"ssl_allow_self_signed": false,
			"proxy":                 map[string]any{"proxy": "127.0.0.1:8080"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SSLPeerName != "localhost.com" || !cfg.SSLVerifyPeer || !cfg.SSLVerifyPeerName ||
			cfg.SSLVerifyDepth != 9000 || cfg.SSLAllowSelfSigned || cfg.ProxyURL != "127.0.0.1:8080" {
			t.Fatalf("unexpected SSL cfg: %+v", cfg)
		}
		if cfg.TLSConfig.VerifyConnection != nil || cfg.TLSConfig.InsecureSkipVerify {
			t.Fatalf("expected standard TLS verification")
		}
	})

	t.Run("context SSL verify peer name false", func(t *testing.T) {
		req := client.MustRequest("https://localhost.com/test.html", client.MethodGet, nil, nil)
		cfg, err := adapter.BuildTransportConfig(req, map[string]any{
			"ssl_verify_host":       true,
			"ssl_verify_peer":       true,
			"ssl_verify_peer_name":  false,
			"ssl_verify_depth":      9000,
			"ssl_allow_self_signed": false,
			"proxy":                 map[string]any{"proxy": "127.0.0.1:8080"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SSLPeerName != "localhost.com" || !cfg.SSLVerifyPeer || cfg.SSLVerifyPeerName {
			t.Fatalf("unexpected SSL cfg: %+v", cfg)
		}
		if cfg.TLSConfig.VerifyConnection == nil {
			t.Fatalf("expected custom VerifyConnection when ssl_verify_peer=true and ssl_verify_peer_name=false")
		}
	})
}

// Ports: Http/Client/Adapter/StreamTest::testSend
// Ports: Http/Client/Adapter/StreamTest::testSendByUsingCakephpProtocol
// Ports: Http/Client/Adapter/StreamTest::testCreateResponseWithRedirects
// Ports: Http/Client/Adapter/StreamTest::testKeepDeadline
// Ports: Http/Client/Adapter/StreamTest::testMissDeadline
func TestHTTPAdapterStreamLiveAndDeadlines(t *testing.T) {
	ctx := context.Background()
	adapter := client.NewHTTPAdapter()

	t.Run("send", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}))
		defer srv.Close()

		req := client.MustRequest(srv.URL, client.MethodGet, map[string]string{
			"User-Agent": "CakePHP TestSuite",
			"Cookie":     "testing=value",
		}, nil)
		responses, err := adapter.Send(ctx, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(responses) != 1 || responses[0].StringBody() != "ok" {
			t.Fatalf("unexpected responses: %+v", responses)
		}
	})

	t.Run("send streaming large 20000-byte payload", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("a", 20000)))
		}))
		defer srv.Close()

		req := client.MustRequest(srv.URL, client.MethodGet, nil, nil)
		responses, err := adapter.Send(ctx, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(responses[0].StringBody()) != 20000 {
			t.Fatalf("got body length %d, want 20000", len(responses[0].StringBody()))
		}
	})

	t.Run("createResponses splits redirect header blocks", func(t *testing.T) {
		headers := []string{
			"HTTP/1.1 302 Found",
			"Location: http://localhost/cake3/tasks/second",
			"Connection: close",
			"Set-Cookie: first=value",
			"HTTP/1.1 302 Found",
			"Location: http://localhost/cake3/tasks/third",
			"Connection: close",
			"Set-Cookie: second=val",
			"HTTP/1.1 200 OK",
			"Connection: close",
			"Set-Cookie: third=works",
		}
		content := "This is the third page"
		responses, err := client.ParseRawResponses(headers, content)
		if err != nil {
			t.Fatal(err)
		}
		if len(responses) != 3 {
			t.Fatalf("got %d responses, want 3", len(responses))
		}
		if responses[0].HeaderLine("Connection") != "close" ||
			responses[0].StringBody() != "" ||
			responses[1].StringBody() != "" ||
			responses[2].StringBody() != content {
			t.Fatalf("unexpected bodies: %q, %q, %q", responses[0].StringBody(), responses[1].StringBody(), responses[2].StringBody())
		}
		if responses[0].StatusCode() != 302 || responses[1].StatusCode() != 302 || responses[2].StatusCode() != 200 {
			t.Fatalf("unexpected statuses: %d, %d, %d", responses[0].StatusCode(), responses[1].StatusCode(), responses[2].StatusCode())
		}
		if v, ok := responses[0].Cookie("first"); !ok || v != "value" {
			t.Fatalf("resp[0] cookie first=%q %v", v, ok)
		}
		if _, ok := responses[0].Cookie("second"); ok {
			t.Fatal("resp[0] should not have second")
		}
		if v, ok := responses[1].Cookie("second"); !ok || v != "val" {
			t.Fatalf("resp[1] cookie second=%q %v", v, ok)
		}
		if v, ok := responses[2].Cookie("third"); !ok || v != "works" {
			t.Fatalf("resp[2] cookie third=%q %v", v, ok)
		}
	})

	t.Run("keep deadline", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(25 * time.Millisecond)
			_, _ = w.Write([]byte("fast enough"))
		}))
		defer srv.Close()

		req := client.MustRequest(srv.URL+"/?sleep", client.MethodGet, nil, nil)
		start := time.Now()
		responses, err := adapter.Send(ctx, req, map[string]any{"timeout": 500 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		if time.Since(start) >= 500*time.Millisecond || responses[0].StringBody() != "fast enough" {
			t.Fatalf("unexpected response or timing")
		}
	})

	t.Run("miss deadline", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			_, _ = w.Write([]byte("too late"))
		}))
		defer func() {
			close(release)
			srv.Close()
		}()

		req := client.MustRequest(srv.URL+"/?sleep", client.MethodGet, nil, nil)
		_, err := adapter.Send(ctx, req, map[string]any{"timeout": 40 * time.Millisecond})
		var netErr *client.NetworkError
		if !errors.As(err, &netErr) || !strings.Contains(err.Error(), "Connection timed out "+srv.URL+"/?sleep") {
			t.Fatalf("expected timeout NetworkError, got %T: %v", err, err)
		}
	})
}
