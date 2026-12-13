package realtime_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/realtime"
	"github.com/gocake-dev/gocake/routing"
)

func startWSServer(t *testing.T, app cakehttp.Application, cfg cakehttp.ServerConfig, logger *slog.Logger) (string, context.CancelFunc, <-chan struct{}, *atomic.Pointer[error]) {
	t.Helper()
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = 2 * time.Second
	}
	srv := cakehttp.NewServer(app, cfg, logger)
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	done := make(chan struct{})
	var srvErr atomic.Pointer[error]
	go func() {
		err := srv.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) { addrs <- a })
		if err != nil {
			srvErr.Store(&err)
		}
		close(done)
	}()
	addr := (<-addrs).String()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
			if p := srvErr.Load(); p != nil && *p != nil {
				t.Errorf("ListenAndServe shutdown error: %v", *p)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("ListenAndServe did not stop within 3s")
		}
	})
	return addr, cancel, done, &srvErr
}

func TestServeWebSocketArgumentValidation(t *testing.T) {
	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil))
	resp := cakehttp.NewResponse()
	noop := func(context.Context, *realtime.Conn) error { return nil }

	if err := hub.ServeWebSocket(nil, resp, realtime.WebSocketOptions{}, noop); !errors.Is(err, realtime.ErrNilRequest) {
		t.Fatalf("nil req err = %v, want ErrNilRequest", err)
	}
	if err := hub.ServeWebSocket(req, nil, realtime.WebSocketOptions{}, noop); !errors.Is(err, realtime.ErrNilResponse) {
		t.Fatalf("nil resp err = %v, want ErrNilResponse", err)
	}
	if err := hub.ServeWebSocket(req, resp, realtime.WebSocketOptions{}, nil); !errors.Is(err, realtime.ErrNilHandler) {
		t.Fatalf("nil handler err = %v, want ErrNilHandler", err)
	}

	_ = hub.Close()
	if err := hub.ServeWebSocket(req, resp, realtime.WebSocketOptions{}, noop); !errors.Is(err, realtime.ErrHubClosed) {
		t.Fatalf("closed hub err = %v, want ErrHubClosed", err)
	}
	if _, err := (*realtime.Hub)(nil).ServeWebSocketHandler(req, realtime.WebSocketOptions{}, noop); !errors.Is(err, realtime.ErrHubClosed) {
		t.Fatalf("nil hub err = %v, want ErrHubClosed", err)
	}
}

func TestWebSocketOriginValidation(t *testing.T) {
	prevCfg := core.AppConfig().Read("App.fullBaseUrl")
	prevRouter := routing.FullBaseURL()
	t.Cleanup(func() {
		_ = core.AppConfig().Write("App.fullBaseUrl", prevCfg)
		_ = routing.SetFullBaseURL(prevRouter)
	})

	_ = core.AppConfig().Write("App.fullBaseUrl", nil)
	_ = routing.SetFullBaseURL("")

	t.Run("explicit AllowedOrigins rejects mismatched Origin and scheme before upgrade", func(t *testing.T) {
		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		var upgraded atomic.Int32
		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{
				AllowedOrigins: []string{"https://app.example.com", "http://localhost:3000/"},
				PingInterval:   -1,
			}, func(_ context.Context, _ *realtime.Conn) error {
				upgraded.Add(1)
				return nil
			}),
		}
		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		cases := []struct {
			name       string
			origin     string
			wantStatus int
		}{
			{name: "exact match", origin: "https://app.example.com", wantStatus: http.StatusSwitchingProtocols},
			{name: "case insensitive and default port 443", origin: "HTTPS://APP.EXAMPLE.COM:443", wantStatus: http.StatusSwitchingProtocols},
			{name: "explicit port match", origin: "http://localhost:3000", wantStatus: http.StatusSwitchingProtocols},
			{name: "scheme mismatch http vs https", origin: "http://app.example.com", wantStatus: http.StatusForbidden},
			{name: "port mismatch", origin: "https://app.example.com:8443", wantStatus: http.StatusForbidden},
			{name: "evil domain", origin: "https://evil.example.com", wantStatus: http.StatusForbidden},
			{name: "prefix attack", origin: "https://app.example.com.evil.com", wantStatus: http.StatusForbidden},
			{name: "null origin", origin: "null", wantStatus: http.StatusForbidden},
			{name: "origin with path", origin: "https://app.example.com/ws", wantStatus: http.StatusForbidden},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()

				ws, resp, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
					HTTPHeader: http.Header{"Origin": {tc.origin}},
				})
				if tc.wantStatus == http.StatusSwitchingProtocols {
					if err != nil {
						t.Fatalf("expected dial success for origin %q, got err=%v", tc.origin, err)
					}
					_ = ws.Close(websocket.StatusNormalClosure, "ok")
					return
				}
				if err == nil {
					_ = ws.Close(websocket.StatusNormalClosure, "")
					t.Fatalf("expected 403 rejection for origin %q, but dial succeeded", tc.origin)
				}
				if resp == nil || resp.StatusCode != http.StatusForbidden {
					status := 0
					if resp != nil {
						status = resp.StatusCode
					}
					t.Fatalf("status = %d, want 403 (err=%v)", status, err)
				}
			})
		}

		if got := upgraded.Load(); got != 3 {
			t.Fatalf("upgraded handler invocations = %d, want 3 (rejected origins must never upgrade)", got)
		}
	})

	t.Run("App.fullBaseUrl allowlist enforces origin and rejects mismatched Origin and scheme", func(t *testing.T) {
		_ = core.AppConfig().Write("App.fullBaseUrl", "https://portal.example.com/subpath")
		_ = routing.SetFullBaseURL("")
		t.Cleanup(func() {
			_ = core.AppConfig().Write("App.fullBaseUrl", nil)
		})

		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		var upgraded atomic.Int32
		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{PingInterval: -1}, func(_ context.Context, _ *realtime.Conn) error {
				upgraded.Add(1)
				return nil
			}),
		}
		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		// Matching App.fullBaseUrl origin succeeds.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {"https://portal.example.com"}},
		})
		if err != nil {
			t.Fatalf("dial with matching App.fullBaseUrl origin: %v", err)
		}
		_ = ws.Close(websocket.StatusNormalClosure, "")

		// Request Host header origin ("http://127.0.0.1:...") must be rejected when App.fullBaseUrl is configured.
		for _, badOrigin := range []string{"http://" + addr, "http://portal.example.com", "https://evil.com"} {
			wsBad, respBad, errBad := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
				HTTPHeader: http.Header{"Origin": {badOrigin}},
			})
			if errBad == nil {
				_ = wsBad.Close(websocket.StatusNormalClosure, "")
				t.Fatalf("expected 403 for origin %q when App.fullBaseUrl is set", badOrigin)
			}
			if respBad == nil || respBad.StatusCode != http.StatusForbidden {
				t.Fatalf("origin %q status = %v, want 403", badOrigin, respBad)
			}
		}

		if got := upgraded.Load(); got != 1 {
			t.Fatalf("upgraded count = %d, want 1", got)
		}

		// WebSocketOptions.FullBaseURL and IPv6 normalized ports work as expected.
		ipv6Req := httptest.NewRequest(http.MethodGet, "https://[::1]/ws", nil)
		ipv6Req.Header.Set("Origin", "https://[::1]:443")
		if err := hub.ServeWebSocket(cakehttp.NewServerRequest(ipv6Req), cakehttp.NewResponse(), realtime.WebSocketOptions{
			FullBaseURL: "https://[::1]",
		}, func(context.Context, *realtime.Conn) error { return nil }); err != nil {
			t.Fatalf("matching IPv6 FullBaseURL origin err = %v, want nil", err)
		}
	})

	t.Run("same-origin fallback rejects scheme mismatch http vs https and cross-host", func(t *testing.T) {
		_ = core.AppConfig().Write("App.fullBaseUrl", nil)
		_ = routing.SetFullBaseURL("")

		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		// HTTP request with HTTPS Origin -> 403 Forbidden.
		httpReq := httptest.NewRequest(http.MethodGet, "http://app.local/ws", nil)
		httpReq.Header.Set("Origin", "https://app.local")
		err := hub.ServeWebSocket(cakehttp.NewServerRequest(httpReq), cakehttp.NewResponse(), realtime.WebSocketOptions{}, func(context.Context, *realtime.Conn) error {
			return nil
		})
		if !errors.Is(err, realtime.ErrOriginNotAllowed) || cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("scheme mismatch err = %v (status %d), want ErrOriginNotAllowed (403)", err, cakehttp.ErrorStatus(err))
		}

		// HTTPS request with HTTP Origin -> 403 Forbidden.
		httpsReq := httptest.NewRequest(http.MethodGet, "https://app.local/ws", nil)
		httpsReq.Header.Set("Origin", "http://app.local")
		err = hub.ServeWebSocket(cakehttp.NewServerRequest(httpsReq), cakehttp.NewResponse(), realtime.WebSocketOptions{}, func(context.Context, *realtime.Conn) error {
			return nil
		})
		if !errors.Is(err, realtime.ErrOriginNotAllowed) || cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("https vs http scheme mismatch err = %v (status %d), want ErrOriginNotAllowed (403)", err, cakehttp.ErrorStatus(err))
		}

		// Matching HTTPS request + HTTPS Origin -> allowed.
		httpsOK := httptest.NewRequest(http.MethodGet, "https://app.local/ws", nil)
		httpsOK.Header.Set("Origin", "https://app.local:443")
		if err := hub.ServeWebSocket(cakehttp.NewServerRequest(httpsOK), cakehttp.NewResponse(), realtime.WebSocketOptions{}, func(context.Context, *realtime.Conn) error {
			return nil
		}); err != nil {
			t.Fatalf("matching https origin err = %v, want nil", err)
		}

		// Sec-Fetch-Site: cross-site without Origin -> 403 Forbidden.
		crossSiteNoOrigin := httptest.NewRequest(http.MethodGet, "https://app.local/ws", nil)
		crossSiteNoOrigin.Header.Set("Sec-Fetch-Site", "cross-site")
		err = hub.ServeWebSocket(cakehttp.NewServerRequest(crossSiteNoOrigin), cakehttp.NewResponse(), realtime.WebSocketOptions{}, func(context.Context, *realtime.Conn) error {
			return nil
		})
		if !errors.Is(err, realtime.ErrOriginNotAllowed) || cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("cross-site missing Origin err = %v, want 403", err)
		}

		// Real TCP server same-origin test (matching http://addr passes, mismatched fails).
		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{PingInterval: -1}, func(ctx context.Context, conn *realtime.Conn) error {
				<-ctx.Done()
				return nil
			}),
		}
		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		wsSame, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {"http://" + addr}},
		})
		if err != nil {
			t.Fatalf("same-origin dial failed: %v", err)
		}
		_ = wsSame.Close(websocket.StatusNormalClosure, "")

		// Scheme mismatch on live server (https://addr against http://addr).
		wsWrongScheme, respWrong, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {"https://" + addr}},
		})
		if err == nil {
			_ = wsWrongScheme.Close(websocket.StatusNormalClosure, "")
			t.Fatal("expected 403 on https Origin against http server")
		}
		if respWrong == nil || respWrong.StatusCode != http.StatusForbidden {
			t.Fatalf("scheme mismatch status = %v, want 403", respWrong)
		}
	})

	t.Run("InsecureSkipOriginVerify opts out explicitly and invalid AllowedOrigins fails closed", func(t *testing.T) {
		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		badOptReq := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
		err := hub.ServeWebSocket(cakehttp.NewServerRequest(badOptReq), cakehttp.NewResponse(), realtime.WebSocketOptions{
			AllowedOrigins: []string{"*"},
		}, func(context.Context, *realtime.Conn) error { return nil })
		if !errors.Is(err, realtime.ErrInvalidWebSocketOption) {
			t.Fatalf("wildcard AllowedOrigins err = %v, want ErrInvalidWebSocketOption", err)
		}

		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{
				InsecureSkipOriginVerify: true,
				PingInterval:             -1,
			}, func(ctx context.Context, _ *realtime.Conn) error {
				<-ctx.Done()
				return nil
			}),
		}
		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {"https://any-origin.example"}},
		})
		if err != nil {
			t.Fatalf("expected InsecureSkipOriginVerify to allow cross-origin dial: %v", err)
		}
		_ = ws.Close(websocket.StatusNormalClosure, "")
	})
}

func TestWebSocketMaxMessageBytesLimit(t *testing.T) {
	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	serverErrCh := make(chan error, 1)
	app := &testApp{
		handler: hub.WebSocketHandler(realtime.WebSocketOptions{
			MaxMessageBytes: 128,
			PingInterval:    -1,
		}, func(ctx context.Context, conn *realtime.Conn) error {
			for {
				typ, data, err := conn.Read(ctx)
				if err != nil {
					serverErrCh <- err
					return err
				}
				if err := conn.Write(ctx, typ, data); err != nil {
					return err
				}
			}
		}),
	}
	addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = ws.CloseNow() }()

	// Exactly MaxMessageBytes (128 bytes) succeeds.
	okPayload := bytes.Repeat([]byte("a"), 128)
	if err := ws.Write(ctx, websocket.MessageText, okPayload); err != nil {
		t.Fatalf("write 128B: %v", err)
	}
	typ, echoed, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageText || !bytes.Equal(echoed, okPayload) {
		t.Fatalf("echo 128B got (%v, len=%d, err=%v)", typ, len(echoed), err)
	}

	// Oversized message (129 bytes) closes with StatusMessageTooBig (1009) and errors on server Read.
	tooBig := bytes.Repeat([]byte("b"), 129)
	_ = ws.Write(ctx, websocket.MessageText, tooBig)

	_, _, clientReadErr := ws.Read(ctx)
	if clientReadErr == nil {
		t.Fatal("expected client Read error after oversized message")
	}
	if gotStatus := websocket.CloseStatus(clientReadErr); gotStatus != websocket.StatusMessageTooBig {
		t.Fatalf("client CloseStatus = %v, want %v (err=%v)", gotStatus, websocket.StatusMessageTooBig, clientReadErr)
	}

	select {
	case srvErr := <-serverErrCh:
		if !errors.Is(srvErr, realtime.ErrMessageTooBig) {
			t.Fatalf("server Read err = %v, want ErrMessageTooBig", srvErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server Read error on oversized message")
	}

	// Default MaxMessageBytes (64 KiB) accepts 64 KiB and rejects 64 KiB + 1 byte.
	defaultHub := realtime.NewHub()
	t.Cleanup(func() { _ = defaultHub.Close() })
	defaultApp := &testApp{
		handler: defaultHub.WebSocketHandler(realtime.WebSocketOptions{PingInterval: -1}, func(ctx context.Context, conn *realtime.Conn) error {
			for {
				typ, data, err := conn.Read(ctx)
				if err != nil {
					return err
				}
				if err := conn.Write(ctx, typ, data); err != nil {
					return err
				}
			}
		}),
	}
	defaultAddr, _, _, _ := startWSServer(t, defaultApp, cakehttp.ServerConfig{}, nil)
	wsDef, _, err := websocket.Dial(ctx, "ws://"+defaultAddr+"/ws", nil)
	if err != nil {
		t.Fatalf("dial default limit: %v", err)
	}
	defer func() { _ = wsDef.CloseNow() }()
	wsDef.SetReadLimit(128 * 1024)

	exact64K := bytes.Repeat([]byte("z"), int(realtime.DefaultWebSocketMaxMessageBytes))
	if err := wsDef.Write(ctx, websocket.MessageBinary, exact64K); err != nil {
		t.Fatalf("write 64KiB: %v", err)
	}
	if _, gotDef, err := wsDef.Read(ctx); err != nil || len(gotDef) != len(exact64K) {
		t.Fatalf("read 64KiB got len=%d err=%v", len(gotDef), err)
	}
	_ = wsDef.Write(ctx, websocket.MessageBinary, append(exact64K, 'x'))
	if _, _, overErr := wsDef.Read(ctx); websocket.CloseStatus(overErr) != websocket.StatusMessageTooBig {
		t.Fatalf("64KiB+1 CloseStatus = %v, want StatusMessageTooBig (err=%v)", websocket.CloseStatus(overErr), overErr)
	}
}

func TestWebSocketAuthMiddlewareAndSubprotocol(t *testing.T) {
	resolver := &staticTokenResolver{
		users: map[string]map[string]any{
			"ws-secret": {"id": 7, "username": "grace"},
		},
	}

	authMW := authentication.NewMiddleware(func(*cakehttp.ServerRequest) *authentication.Service {
		id := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
			TokenField: "token",
			DataField:  authentication.CredentialToken,
			Resolver:   resolver,
		})
		svc := authentication.NewService(authentication.ServiceConfig{})
		svc.AddAuthenticator(authentication.NewTokenAuthenticator(id, authentication.TokenAuthenticatorConfig{
			Header:      "Authorization",
			TokenPrefix: "Bearer",
		}))
		return svc
	})

	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	var upgradedCount atomic.Int32
	app := &testApp{
		middlewares: []cakehttp.Middleware{authMW},
		handler: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			identity, _ := req.Attribute("identity")
			if identity == nil {
				return nil, authentication.ErrUnauthenticated
			}
			return hub.ServeWebSocketHandler(req, realtime.WebSocketOptions{
				Subprotocols: []string{"gocake.v1", "json"},
				PingInterval: -1,
			}, func(ctx context.Context, conn *realtime.Conn) error {
				upgradedCount.Add(1)
				idAttr, _ := conn.Request().Attribute("identity")
				identity, _ := idAttr.(authentication.Identity)
				var username any
				if identity != nil {
					username = identity.Get("username")
				}
				return conn.WriteJSON(ctx, map[string]any{
					"user":        username,
					"subprotocol": conn.Subprotocol(),
				})
			})
		},
	}

	// Short WriteTimeout ensures SetUpgrade disables WriteTimeout cleanly.
	addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{WriteTimeout: 40 * time.Millisecond}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 1. Unauthenticated WebSocket upgrade must fail with 401 and never upgrade.
	wsUnauth, respUnauth, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
	if err == nil {
		_ = wsUnauth.CloseNow()
		t.Fatal("expected unauthenticated dial to fail with 401")
	}
	if respUnauth == nil || respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %v, want 401 (err=%v)", respUnauth, err)
	}
	if upgradedCount.Load() != 0 {
		t.Fatalf("upgradedCount = %d after 401, want 0", upgradedCount.Load())
	}

	// 2. Authenticated WebSocket upgrade succeeds and reads identity + subprotocol.
	wsAuth, respAuth, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
		HTTPHeader:   http.Header{"Authorization": {"Bearer ws-secret"}},
		Subprotocols: []string{"json", "gocake.v1"},
	})
	if err != nil {
		t.Fatalf("authenticated dial: %v (resp=%v)", err, respAuth)
	}
	defer func() { _ = wsAuth.Close(websocket.StatusNormalClosure, "done") }()

	if wsAuth.Subprotocol() != "gocake.v1" {
		t.Fatalf("negotiated subprotocol = %q, want gocake.v1", wsAuth.Subprotocol())
	}

	var hello struct {
		User        string `json:"user"`
		Subprotocol string `json:"subprotocol"`
	}
	if err := wsjson.Read(ctx, wsAuth, &hello); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}
	if hello.User != "grace" || hello.Subprotocol != "gocake.v1" {
		t.Fatalf("unexpected hello payload: %+v", hello)
	}
}

func TestWebSocketBidirectionalJSONHubTopicBroadcastAndCleanup(t *testing.T) {
	mem := realtime.NewMemoryBroker()
	hub := realtime.NewHub(realtime.WithBroker(mem))
	t.Cleanup(func() { _ = hub.Close() })

	type chatMessage struct {
		From string `json:"from"`
		Body string `json:"body"`
	}

	app := &testApp{
		handler: hub.WebSocketHandler(realtime.WebSocketOptions{
			PingInterval: -1,
			BufferSize:   32,
		}, func(ctx context.Context, conn *realtime.Conn) error {
			topic := "chat:" + conn.Request().Query().Get("room")

			// Forward Hub topic broadcasts in a separate goroutine concurrently with reads
			// and extra direct writes to verify write mutex serialization under -race.
			var fwdWG sync.WaitGroup
			fwdWG.Add(1)
			var fwdErr error
			go func() {
				defer fwdWG.Done()
				fwdErr = conn.ForwardTopic(ctx, topic)
			}()

			// Also send an initial welcome frame concurrently from handler goroutine.
			if err := conn.WriteJSON(ctx, realtime.Event{
				Name: "system.joined",
				Data: map[string]any{"room": topic},
			}); err != nil {
				return err
			}

			for {
				var msg chatMessage
				if err := conn.ReadJSON(ctx, &msg); err != nil {
					_ = conn.Close(realtime.StatusNormalClosure, "")
					fwdWG.Wait()
					if fwdErr != nil && !errors.Is(fwdErr, net.ErrClosed) {
						return fwdErr
					}
					return err
				}
				if err := conn.Publish(ctx, topic, realtime.Event{
					Name: "chat.message",
					Data: msg,
				}); err != nil {
					return err
				}
			}
		}),
	}

	addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{WriteTimeout: 50 * time.Millisecond}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Connect two clients to room "lobby".
	c1, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws?room=lobby", nil)
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	c2, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws?room=lobby", nil)
	if err != nil {
		_ = c1.CloseNow()
		t.Fatalf("dial c2: %v", err)
	}

	// Wait until both clients receive the system.joined frame so both subscriptions are active.
	for i, c := range []*websocket.Conn{c1, c2} {
		var joined realtime.Event
		if err := wsjson.Read(ctx, c, &joined); err != nil {
			t.Fatalf("c%d read joined: %v", i+1, err)
		}
		if joined.Name != "system.joined" {
			t.Fatalf("c%d first event = %+v, want system.joined", i+1, joined)
		}
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && mem.SubscriberCount("chat:lobby") < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := mem.SubscriberCount("chat:lobby"); got != 2 {
		t.Fatalf("SubscriberCount(chat:lobby) = %d, want 2", got)
	}

	// 1. Server-side Hub.Publish broadcasts to both clients.
	if err := hub.Publish(ctx, "chat:lobby", realtime.Event{
		ID:   "srv-1",
		Name: "announcement",
		Data: map[string]any{"text": "welcome"},
	}); err != nil {
		t.Fatalf("Hub.Publish: %v", err)
	}

	// 2. Client 1 sends a JSON chat message -> server reads & publishes -> both clients receive it.
	if err := wsjson.Write(ctx, c1, chatMessage{From: "ada", Body: "hello team"}); err != nil {
		t.Fatalf("c1 wsjson.Write: %v", err)
	}

	// Verify both clients receive both events.
	for i, c := range []*websocket.Conn{c1, c2} {
		var gotAnnouncement, gotChat bool
		for !gotAnnouncement || !gotChat {
			var ev realtime.Event
			if err := wsjson.Read(ctx, c, &ev); err != nil {
				t.Fatalf("c%d read broadcast: %v", i+1, err)
			}
			switch ev.Name {
			case "announcement":
				gotAnnouncement = true
			case "chat.message":
				dataMap, _ := ev.Data.(map[string]any)
				if dataMap["from"] != "ada" || dataMap["body"] != "hello team" {
					t.Fatalf("c%d unexpected chat payload: %+v", i+1, ev.Data)
				}
				gotChat = true
			}
		}
	}

	// Close both clients and verify Hub subscriptions are automatically cleaned up.
	_ = c1.Close(websocket.StatusNormalClosure, "bye")
	_ = c2.Close(websocket.StatusNormalClosure, "bye")

	cleanDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(cleanDeadline) && mem.SubscriberCount("chat:lobby") > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := mem.SubscriberCount("chat:lobby"); got != 0 {
		t.Fatalf("SubscriberCount after clients closed = %d, want 0", got)
	}
}

func TestWebSocketPingPongDeadPeerEvictionAndGracefulShutdown(t *testing.T) {
	t.Run("short PingInterval keeps healthy push-only client alive and evicts unresponsive client", func(t *testing.T) {
		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		var (
			mu          sync.Mutex
			handlerErrs []error
		)
		evicted := make(chan struct{}, 2)

		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{
				PingInterval: 25 * time.Millisecond,
				PongTimeout:  35 * time.Millisecond,
			}, func(ctx context.Context, conn *realtime.Conn) error {
				// Subscribe without manually calling conn.Read to confirm readPump still processes pongs.
				err := conn.ForwardTopic(ctx, "pings")
				mu.Lock()
				handlerErrs = append(handlerErrs, err)
				mu.Unlock()
				select {
				case evicted <- struct{}{}:
				default:
				}
				return err
			}),
		}

		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{WriteTimeout: 40 * time.Millisecond}, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()

		// 1. Healthy client replies to pings and survives well past multiple PingInterval & WriteTimeout ticks.
		var pongs atomic.Int32
		healthyWS, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			OnPingReceived: func(context.Context, []byte) bool {
				pongs.Add(1)
				return true
			},
		})
		if err != nil {
			t.Fatalf("dial healthy: %v", err)
		}

		// Pump reads on healthy client in background (required by coder/websocket to read pings).
		healthyClosed := make(chan error, 1)
		go func() {
			for {
				var ev realtime.Event
				if err := wsjson.Read(ctx, healthyWS, &ev); err != nil {
					healthyClosed <- err
					return
				}
			}
		}()

		time.Sleep(130 * time.Millisecond)
		if pongs.Load() < 2 {
			_ = healthyWS.CloseNow()
			t.Fatalf("expected >= 2 pings answered on healthy client, got %d", pongs.Load())
		}
		// Confirm healthy connection still receives Hub broadcasts after WriteTimeout and multiple pings.
		if err := hub.Publish(ctx, "pings", realtime.Event{ID: "alive", Data: "still-here"}); err != nil {
			_ = healthyWS.CloseNow()
			t.Fatalf("Publish: %v", err)
		}
		select {
		case err := <-healthyClosed:
			t.Fatalf("healthy client disconnected unexpectedly: %v", err)
		case <-time.After(40 * time.Millisecond):
		}
		_ = healthyWS.Close(websocket.StatusNormalClosure, "done")
		if cerr := <-healthyClosed; cerr != nil && websocket.CloseStatus(cerr) != websocket.StatusNormalClosure {
			t.Fatalf("unexpected healthy client close err: %v", cerr)
		}
		<-evicted

		// 2. Unresponsive client suppresses pongs -> server evicts it with StatusGoingAway.
		deadWS, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
			OnPingReceived: func(context.Context, []byte) bool {
				return false // refuse to answer ping
			},
		})
		if err != nil {
			t.Fatalf("dial dead: %v", err)
		}
		defer func() { _ = deadWS.CloseNow() }()

		_, _, deadReadErr := deadWS.Read(ctx)
		if deadReadErr == nil {
			t.Fatal("expected unresponsive client to be evicted by ping timeout")
		}
		if code := websocket.CloseStatus(deadReadErr); code != websocket.StatusGoingAway {
			t.Fatalf("evicted client CloseStatus = %v, want %v (err=%v)", code, websocket.StatusGoingAway, deadReadErr)
		}

		select {
		case <-evicted:
		case <-time.After(time.Second):
			t.Fatal("server handler did not exit after ping eviction")
		}

		// 3. Half-open raw TCP client that completes upgrade handshake and never reads or writes anything
		// is also evicted cleanly without hanging.
		rawConn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			t.Fatalf("dial raw tcp: %v", err)
		}
		defer func() { _ = rawConn.Close() }()
		secKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
		rawReq := fmt.Sprintf("GET /ws HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n", addr, secKey)
		if _, err := io.WriteString(rawConn, rawReq); err != nil {
			t.Fatalf("write raw upgrade: %v", err)
		}
		br := bufio.NewReader(rawConn)
		parsedReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/ws", nil)
		rawResp, err := http.ReadResponse(br, parsedReq)
		if err != nil {
			t.Fatalf("read raw upgrade resp: %v", err)
		}
		_ = rawResp.Body.Close()
		h := sha1.New()
		h.Write([]byte(secKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		if rawResp.StatusCode != http.StatusSwitchingProtocols || rawResp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(h.Sum(nil)) {
			t.Fatalf("unexpected raw upgrade resp: %d %v", rawResp.StatusCode, rawResp.Header)
		}

		select {
		case <-evicted:
		case <-time.After(time.Second):
			t.Fatal("server handler did not evict silent raw TCP peer")
		}
	})

	t.Run("cakehttp.Server.Shutdown sends StatusGoingAway without error logs", func(t *testing.T) {
		hub := realtime.NewHub()
		t.Cleanup(func() { _ = hub.Close() })

		started := make(chan struct{})
		handlerDone := make(chan error, 1)

		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{PingInterval: -1}, func(ctx context.Context, conn *realtime.Conn) error {
				close(started)
				<-ctx.Done()
				err := ctx.Err()
				handlerDone <- err
				return err
			}),
		}

		var logs bytes.Buffer
		var logMu sync.Mutex
		logger := slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, &slog.HandlerOptions{Level: slog.LevelDebug}))

		addr, cancelSrv, srvDone, srvErr := startWSServer(t, app, cakehttp.ServerConfig{ShutdownTimeout: 2 * time.Second}, logger)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer func() { _ = ws.CloseNow() }()

		<-started

		// Read concurrently so client sends close ack immediately when StatusGoingAway arrives.
		clientErrCh := make(chan error, 1)
		go func() {
			_, _, readErr := ws.Read(ctx)
			clientErrCh <- readErr
		}()

		cancelSrv()

		select {
		case <-srvDone:
			if p := srvErr.Load(); p != nil && *p != nil {
				t.Fatalf("server shutdown err = %v", *p)
			}
		case <-time.After(1500 * time.Millisecond):
			t.Fatal("server shutdown hung waiting on WebSocket")
		}

		select {
		case hErr := <-handlerDone:
			if !errors.Is(hErr, context.Canceled) {
				t.Fatalf("handler ctx.Err() = %v, want context.Canceled", hErr)
			}
		case <-time.After(time.Second):
			t.Fatal("handler goroutine did not exit")
		}

		select {
		case cErr := <-clientErrCh:
			if code := websocket.CloseStatus(cErr); code != websocket.StatusGoingAway {
				t.Fatalf("client CloseStatus = %v, want %v (err=%v)", code, websocket.StatusGoingAway, cErr)
			}
		case <-time.After(time.Second):
			t.Fatal("client did not receive StatusGoingAway close frame")
		}

		logMu.Lock()
		logText := logs.String()
		logMu.Unlock()
		if strings.Contains(logText, "level=ERROR") {
			t.Fatalf("graceful shutdown logged ERROR:\n%s", logText)
		}
	})

	t.Run("Hub.Close sends StatusGoingAway and drains active WebSocket handlers", func(t *testing.T) {
		hub := realtime.NewHub()

		started := make(chan struct{})
		handlerDone := make(chan error, 1)
		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{PingInterval: -1}, func(ctx context.Context, conn *realtime.Conn) error {
				close(started)
				<-ctx.Done()
				handlerDone <- ctx.Err()
				return nil
			}),
		}

		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer func() { _ = ws.CloseNow() }()

		<-started
		if err := hub.Close(); err != nil {
			t.Fatalf("Hub.Close: %v", err)
		}

		// Even if the client reads AFTER Hub.Close returns, StatusGoingAway (1001) must be received cleanly.
		_, _, readErr := ws.Read(ctx)
		if code := websocket.CloseStatus(readErr); code != websocket.StatusGoingAway {
			t.Fatalf("client CloseStatus after Hub.Close = %v, want %v (err=%v)", code, websocket.StatusGoingAway, readErr)
		}

		select {
		case hErr := <-handlerDone:
			if !errors.Is(hErr, context.Canceled) {
				t.Fatalf("handler ctx.Err() = %v, want context.Canceled", hErr)
			}
		case <-time.After(time.Second):
			t.Fatal("handler did not exit after Hub.Close")
		}
	})
}

func TestWebSocketReadTimeoutAndConcurrentWritesAndController(t *testing.T) {
	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	t.Run("ReadTimeout expires without corrupting connection", func(t *testing.T) {
		timedOutOnce := make(chan struct{})
		app := &testApp{
			handler: hub.WebSocketHandler(realtime.WebSocketOptions{
				ReadTimeout:  30 * time.Millisecond,
				PingInterval: -1,
			}, func(ctx context.Context, conn *realtime.Conn) error {
				var msg map[string]string
				err := conn.ReadJSON(ctx, &msg)
				if !errors.Is(err, context.DeadlineExceeded) {
					return fmt.Errorf("first ReadJSON err = %w, want DeadlineExceeded", err)
				}
				close(timedOutOnce)

				// Subsequent read still works once client sends a message.
				if err := conn.ReadJSON(ctx, &msg); err != nil {
					return err
				}
				return conn.WriteJSON(ctx, msg)
			}),
		}
		addr, _, _, _ := startWSServer(t, app, cakehttp.ServerConfig{}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer func() { _ = ws.Close(websocket.StatusNormalClosure, "") }()

		<-timedOutOnce
		if err := wsjson.Write(ctx, ws, map[string]string{"hello": "after-timeout"}); err != nil {
			t.Fatalf("write after timeout: %v", err)
		}
		var echoed map[string]string
		if err := wsjson.Read(ctx, ws, &echoed); err != nil {
			t.Fatalf("read echo: %v", err)
		}
		if echoed["hello"] != "after-timeout" {
			t.Fatalf("unexpected echo: %+v", echoed)
		}
	})

	t.Run("concurrent WriteJSON calls are race-free and Controller ServeWebSocket works", func(t *testing.T) {
		ctrlApp := &testApp{
			handler: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
				ctrl := &wsEchoController{hub: hub}
				if err := controller.InitController(ctrl, req, "WSEcho"); err != nil {
					return nil, err
				}
				return ctrl.Stream()
			},
		}
		addr, _, _, _ := startWSServer(t, ctrlApp, cakehttp.ServerConfig{}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
		if err != nil {
			t.Fatalf("dial controller ws: %v", err)
		}
		defer func() { _ = ws.Close(websocket.StatusNormalClosure, "") }()

		seen := make(map[int]bool)
		for range 12 {
			var item struct {
				Seq int `json:"seq"`
			}
			if err := wsjson.Read(ctx, ws, &item); err != nil {
				t.Fatalf("read concurrent item: %v", err)
			}
			seen[item.Seq] = true
		}
		if len(seen) != 12 {
			t.Fatalf("received %d distinct items, want 12", len(seen))
		}
	})
}

type wsEchoController struct {
	controller.BaseController
	hub *realtime.Hub
}

func (c *wsEchoController) Stream() (*cakehttp.Response, error) {
	if err := c.hub.ServeWebSocket(c.Request(), c.Response(), realtime.WebSocketOptions{
		PingInterval: -1,
	}, func(ctx context.Context, conn *realtime.Conn) error {
		var wg sync.WaitGroup
		errCh := make(chan error, 12)
		for i := range 12 {
			wg.Add(1)
			go func(seq int) {
				defer wg.Done()
				if err := conn.WriteJSON(ctx, map[string]int{"seq": seq}); err != nil {
					errCh <- err
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				return err
			}
		}
		return conn.Close(realtime.StatusNormalClosure, "sent")
	}); err != nil {
		return nil, err
	}
	return c.Response(), nil
}

func TestServeWebSocketWithResponseEmitter(t *testing.T) {
	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	// 1. ResponseEmitter.Emit (nil *http.Request) returns ErrNilRequest cleanly without panicking.
	rawReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/ws", nil)
	resp, err := hub.ServeWebSocketHandler(cakehttp.NewServerRequest(rawReq), realtime.WebSocketOptions{
		InsecureSkipOriginVerify: true,
		PingInterval:             -1,
	}, func(_ context.Context, _ *realtime.Conn) error {
		return nil
	})
	if err != nil {
		t.Fatalf("ServeWebSocketHandler: %v", err)
	}
	rec := httptest.NewRecorder()
	if err := cakehttp.NewResponseEmitter().Emit(resp, rec); !errors.Is(err, realtime.ErrNilRequest) {
		t.Fatalf("Emit with nil *http.Request = %v, want ErrNilRequest", err)
	}

	// 2. ResponseEmitter.EmitRequest passes *http.Request and upgrades WebSocket cleanly.
	emitter := cakehttp.NewResponseEmitter()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sreq := cakehttp.NewServerRequest(r)
		wsResp, err := hub.ServeWebSocketHandler(sreq, realtime.WebSocketOptions{
			InsecureSkipOriginVerify: true,
			PingInterval:             -1,
		}, func(ctx context.Context, conn *realtime.Conn) error {
			var msg map[string]string
			if err := conn.ReadJSON(ctx, &msg); err != nil {
				return err
			}
			return conn.WriteJSON(ctx, map[string]string{"echo": msg["ping"]})
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		_ = emitter.EmitRequest(wsResp, w, r)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial via EmitRequest: %v", err)
	}
	defer func() { _ = ws.Close(websocket.StatusNormalClosure, "") }()

	if err := wsjson.Write(ctx, ws, map[string]string{"ping": "pong"}); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}
	var out map[string]string
	if err := wsjson.Read(ctx, ws, &out); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}
	if out["echo"] != "pong" {
		t.Fatalf("got %+v, want echo=pong", out)
	}
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
