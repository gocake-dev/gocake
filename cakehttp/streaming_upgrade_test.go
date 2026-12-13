package cakehttp_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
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

	"github.com/gocake-dev/gocake/cakehttp"
)

type spyResponseWriter struct {
	header        http.Header
	buf           bytes.Buffer
	statusCode    int
	writeHeaders  int
	flushes       int
	deadlines     []time.Time
	writeDeadline error
}

func newSpyResponseWriter() *spyResponseWriter {
	return &spyResponseWriter{header: make(http.Header)}
}

func (s *spyResponseWriter) Header() http.Header { return s.header }

func (s *spyResponseWriter) Write(p []byte) (int, error) {
	if s.statusCode == 0 {
		s.WriteHeader(http.StatusOK)
	}
	return s.buf.Write(p)
}

func (s *spyResponseWriter) WriteHeader(code int) {
	s.writeHeaders++
	if s.statusCode == 0 {
		s.statusCode = code
	}
}

func (s *spyResponseWriter) Flush() {
	s.flushes++
}

func (s *spyResponseWriter) SetWriteDeadline(t time.Time) error {
	s.deadlines = append(s.deadlines, t)
	return s.writeDeadline
}

type trackingCloser struct {
	*strings.Reader
	closed atomic.Int32
}

func (c *trackingCloser) Close() error {
	c.closed.Add(1)
	return nil
}

func startTestServer(t *testing.T, app cakehttp.Application, cfg cakehttp.ServerConfig, logger *slog.Logger) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	srv := cakehttp.NewServer(app, cfg, logger)
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) {
			addrs <- a
		})
	}()
	addr := <-addrs
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ListenAndServe shutdown error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("ListenAndServe did not stop within 5s")
		}
	})
	return addr.String(), cancel, done
}

func TestResponseStreamingAndUpgradeAccessors(t *testing.T) {
	base := cakehttp.NewResponse()
	if base.DisableWriteTimeout() {
		t.Fatal("default DisableWriteTimeout() = true, want false")
	}
	if base.Upgrade() != nil || base.StreamHandler() != nil {
		t.Fatal("default Upgrade/StreamHandler must be nil")
	}

	// Set* mutates in place and DisableWriteTimeout reflects active handoffs.
	upgradeFn := func(context.Context, http.ResponseWriter, *http.Request) error { return nil }
	streamFn := func(context.Context, http.ResponseWriter) error { return nil }

	r1 := cakehttp.NewResponse().SetUpgrade(upgradeFn)
	if r1.Upgrade() == nil || !r1.DisableWriteTimeout() {
		t.Fatal("SetUpgrade should attach Upgrade and enable DisableWriteTimeout")
	}
	r1.SetUpgrade(nil)
	if r1.Upgrade() != nil || r1.DisableWriteTimeout() {
		t.Fatal("SetUpgrade(nil) should clear Upgrade and DisableWriteTimeout")
	}

	r2 := cakehttp.NewResponse().SetStreamHandler(streamFn)
	if r2.StreamHandler() == nil || !r2.DisableWriteTimeout() {
		t.Fatal("SetStreamHandler should attach StreamHandler and enable DisableWriteTimeout")
	}
	r2.SetStreamHandler(nil)
	if r2.StreamHandler() != nil || r2.DisableWriteTimeout() {
		t.Fatal("SetStreamHandler(nil) should clear StreamHandler and DisableWriteTimeout")
	}

	r3 := cakehttp.NewResponse().SetDisableWriteTimeout(true)
	if !r3.DisableWriteTimeout() {
		t.Fatal("SetDisableWriteTimeout(true) did not enable DisableWriteTimeout")
	}
	r3.SetDisableWriteTimeout(false)
	if r3.DisableWriteTimeout() {
		t.Fatal("SetDisableWriteTimeout(false) did not clear DisableWriteTimeout")
	}

	// With* clones without mutating original, and WithHeader/WithStatus/WithNotModified preserve/clear properly.
	withUp := base.WithUpgrade(upgradeFn)
	if base.Upgrade() != nil || withUp.Upgrade() == nil || !withUp.DisableWriteTimeout() {
		t.Fatal("WithUpgrade immutability failed")
	}
	clonedUp := withUp.WithHeader("X-Test", "1")
	if clonedUp.Upgrade() == nil || !clonedUp.DisableWriteTimeout() {
		t.Fatal("WithHeader lost Upgrade / DisableWriteTimeout")
	}

	withStream := base.WithStreamHandler(streamFn)
	if base.StreamHandler() != nil || withStream.StreamHandler() == nil || !withStream.DisableWriteTimeout() {
		t.Fatal("WithStreamHandler immutability failed")
	}
	clonedStream, err := withStream.WithStatus(http.StatusAccepted)
	if err != nil || clonedStream.StreamHandler() == nil || !clonedStream.DisableWriteTimeout() {
		t.Fatalf("WithStatus lost StreamHandler / DisableWriteTimeout: %v", err)
	}

	withDWT := base.WithDisableWriteTimeout(true)
	if base.DisableWriteTimeout() || !withDWT.DisableWriteTimeout() {
		t.Fatal("WithDisableWriteTimeout immutability failed")
	}
	if !withDWT.WithHeader("X-A", "b").DisableWriteTimeout() {
		t.Fatal("WithHeader lost DisableWriteTimeout")
	}

	nm := withUp.WithStreamHandler(streamFn).WithNotModified()
	if nm.Upgrade() != nil || nm.StreamHandler() != nil || nm.DisableWriteTimeout() {
		t.Fatal("WithNotModified should clear upgrade, streamHandler, and disableWriteTimeout")
	}
}

func TestServerStreamingOutlivesWriteTimeout(t *testing.T) {
	const writeTimeout = 50 * time.Millisecond

	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		switch req.Path() {
		case "/slow-normal":
			time.Sleep(160 * time.Millisecond)
			return cakehttp.NewResponse().SetBody("too-late"), nil

		case "/slow-callback-default":
			return cakehttp.NewResponse().
				WithHeader("Content-Type", "text/plain").
				WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
					time.Sleep(160 * time.Millisecond)
					_, err := io.WriteString(w, "too-late")
					return err
				})), nil

		case "/sse":
			return cakehttp.NewResponse().
				WithHeader("Content-Type", "text/event-stream").
				SetStreamHandler(func(ctx context.Context, w http.ResponseWriter) error {
					rc := http.NewResponseController(w)
					for _, msg := range []string{"one", "two", "three", "four"} {
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-time.After(35 * time.Millisecond):
						}
						if _, err := io.WriteString(w, "data: "+msg+"\n\n"); err != nil {
							return err
						}
						if err := rc.Flush(); err != nil {
							return err
						}
					}
					return nil
				}), nil

		case "/callback-stream":
			return cakehttp.NewResponse().
				SetDisableWriteTimeout(true).
				WithHeader("Content-Type", "text/event-stream").
				WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
					fl, hasFlusher := w.(http.Flusher)
					if !hasFlusher {
						return errors.New("callback writer does not implement http.Flusher")
					}
					for _, msg := range []string{"a", "b", "c", "d"} {
						time.Sleep(35 * time.Millisecond)
						if _, err := io.WriteString(w, "chunk:"+msg+"\n"); err != nil {
							return err
						}
						fl.Flush()
					}
					return nil
				})), nil

		case "/stream-response":
			sr, err := cakehttp.NewStreamResponse(
				"TestStream",
				func(cakehttp.StreamOptions) string { return "text/plain" },
				func(s *cakehttp.StreamResponse, w io.Writer) error {
					for _, part := range []string{"p1|", "p2|", "p3|", "p4|"} {
						time.Sleep(35 * time.Millisecond)
						if err := s.OutputAndFlush(w, part, true); err != nil {
							return err
						}
					}
					return nil
				},
				cakehttp.StreamOptions{},
			)
			if err != nil {
				return nil, err
			}
			return sr.Response, nil

		case "/json-stream":
			seq := func(yield func(any) bool) {
				for i := 1; i <= 4; i++ {
					time.Sleep(35 * time.Millisecond)
					if !yield(map[string]any{"n": i}) {
						return
					}
				}
			}
			js, err := cakehttp.NewJsonStreamResponseSeq(seq, cakehttp.JsonStreamOptions{
				Format: cakehttp.JsonStreamFormatNDJSON,
			})
			if err != nil {
				return nil, err
			}
			return js.Response, nil

		default:
			return cakehttp.NewResponse().SetBody("ok"), nil
		}
	})

	addr, _, _ := startTestServer(t, app, cakehttp.ServerConfig{
		WriteTimeout: writeTimeout,
	}, nil)
	baseURL := "http://" + addr

	client := &http.Client{Timeout: 3 * time.Second}

	// 1. Slow non-streaming response must fail under WriteTimeout.
	reqSlow, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/slow-normal", nil)
	if resp, err := client.Do(reqSlow); err == nil {
		b, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr == nil && string(b) == "too-late" {
			t.Fatalf("slow non-streaming response succeeded unexpectedly under WriteTimeout=%v", writeTimeout)
		}
	}

	// 2. CallbackStream without DisableWriteTimeout must also keep WriteTimeout protection.
	reqSlowCB, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/slow-callback-default", nil)
	if resp, err := client.Do(reqSlowCB); err == nil {
		b, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr == nil && string(b) == "too-late" {
			t.Fatalf("slow default CallbackStream succeeded unexpectedly under WriteTimeout=%v", writeTimeout)
		}
	}

	// 3. SetStreamHandler outlives WriteTimeout (4 * 35ms = 140ms > 50ms).
	reqSSE, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/sse", nil)
	respSSE, err := client.Do(reqSSE)
	if err != nil {
		t.Fatalf("GET /sse: %v", err)
	}
	sseBody, err := io.ReadAll(respSSE.Body)
	_ = respSSE.Body.Close()
	if err != nil || respSSE.StatusCode != http.StatusOK {
		t.Fatalf("/sse status=%d err=%v body=%q", respSSE.StatusCode, err, sseBody)
	}
	wantSSE := "data: one\n\ndata: two\n\ndata: three\n\ndata: four\n\n"
	if string(sseBody) != wantSSE {
		t.Fatalf("/sse body = %q, want %q", sseBody, wantSSE)
	}

	// 4. CallbackStream + SetDisableWriteTimeout(true) outlives WriteTimeout.
	reqCB, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/callback-stream", nil)
	respCB, err := client.Do(reqCB)
	if err != nil {
		t.Fatalf("GET /callback-stream: %v", err)
	}
	cbBody, err := io.ReadAll(respCB.Body)
	_ = respCB.Body.Close()
	if err != nil || respCB.StatusCode != http.StatusOK {
		t.Fatalf("/callback-stream status=%d err=%v body=%q", respCB.StatusCode, err, cbBody)
	}
	wantCB := "chunk:a\nchunk:b\nchunk:c\nchunk:d\n"
	if string(cbBody) != wantCB {
		t.Fatalf("/callback-stream body = %q, want %q", cbBody, wantCB)
	}

	// 5. StreamResponse outlives WriteTimeout automatically.
	reqSR, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/stream-response", nil)
	respSR, err := client.Do(reqSR)
	if err != nil {
		t.Fatalf("GET /stream-response: %v", err)
	}
	srBody, err := io.ReadAll(respSR.Body)
	_ = respSR.Body.Close()
	if err != nil || respSR.StatusCode != http.StatusOK || string(srBody) != "p1|p2|p3|p4|" {
		t.Fatalf("/stream-response status=%d err=%v body=%q", respSR.StatusCode, err, srBody)
	}

	// 6. JsonStreamResponse outlives WriteTimeout automatically.
	reqJS, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/json-stream", nil)
	respJS, err := client.Do(reqJS)
	if err != nil {
		t.Fatalf("GET /json-stream: %v", err)
	}
	jsBody, err := io.ReadAll(respJS.Body)
	_ = respJS.Body.Close()
	if err != nil || respJS.StatusCode != http.StatusOK {
		t.Fatalf("/json-stream status=%d err=%v body=%q", respJS.StatusCode, err, jsBody)
	}
	wantJS := "{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n{\"n\":4}\n"
	if string(jsBody) != wantJS {
		t.Fatalf("/json-stream body = %q, want %q", jsBody, wantJS)
	}
}

func TestServerCallbackStreamDoesNotBuffer(t *testing.T) {
	releaseSecond := make(chan struct{})
	app := appFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().
			SetDisableWriteTimeout(true).
			WithHeader("Content-Type", "text/event-stream").
			WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
				if _, err := io.WriteString(w, "first\n"); err != nil {
					return err
				}
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-releaseSecond
				_, err := io.WriteString(w, "second\n")
				return err
			})), nil
	})

	addr, _, _ := startTestServer(t, app, cakehttp.ServerConfig{WriteTimeout: 50 * time.Millisecond}, nil)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/", nil)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	reader := bufio.NewReader(resp.Body)
	line1, err := reader.ReadString('\n')
	if err != nil || line1 != "first\n" {
		close(releaseSecond)
		t.Fatalf("first chunk = %q, err=%v (stream was buffered!)", line1, err)
	}

	close(releaseSecond)
	line2, err := reader.ReadString('\n')
	if err != nil || line2 != "second\n" {
		t.Fatalf("second chunk = %q, err=%v", line2, err)
	}
}

func TestServerUpgradeRunsAfterMiddlewareWithoutPrematureWriteHeader(t *testing.T) {
	// Part 1: Direct ServeHTTP spy proving raw w, zero WriteHeader calls before UpgradeFunc,
	// SetWriteDeadline(time.Time{}) cleared, and middleware attributes/headers/cookies preserved.
	var (
		gotUser        any
		gotRawWriter   bool
		gotWriteHeader int
		gotDeadlines   []time.Time
		gotAuthHeader  string
		gotCorsHeader  string
		gotSetCookies  []string
		gotReqPath     string
	)

	authMiddleware := cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		if req.HTTPRequest().Header.Get("Authorization") != "Bearer tok-123" {
			return nil, cakehttp.NewHTTPError(http.StatusUnauthorized, "missing token")
		}
		req = req.WithAttribute("identity", "alice")
		resp, err := next.Handle(req)
		if err != nil {
			return nil, err
		}
		resp = resp.WithHeader("X-Auth-User", "alice")
		resp = resp.Cors(req).AllowOrigin("https://ws.example.com").AllowCredentials().Build()
		return resp, nil
	})

	spy := newSpyResponseWriter()
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		identity, _ := req.Attribute("identity")
		req.Session().Write("uid", "u-1")
		resp := cakehttp.NewResponse().
			WithHeader("X-Handler", "upgraded").
			SetUpgrade(func(_ context.Context, w http.ResponseWriter, r *http.Request) error {
				gotUser = identity
				gotRawWriter = (w == spy)
				gotWriteHeader = spy.writeHeaders
				gotDeadlines = append([]time.Time(nil), spy.deadlines...)
				gotAuthHeader = w.Header().Get("X-Auth-User")
				gotCorsHeader = w.Header().Get("Access-Control-Allow-Origin")
				gotSetCookies = append([]string(nil), w.Header().Values("Set-Cookie")...)
				gotReqPath = r.URL.Path
				w.Header().Set("Upgrade", "websocket")
				w.WriteHeader(http.StatusSwitchingProtocols)
				return nil
			})
		if err := resp.SetCookie(&http.Cookie{Name: "ws_mode", Value: "fast"}); err != nil {
			return nil, err
		}
		return resp, nil
	}, authMiddleware)

	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{BasePath: "/api"}, nil)

	// Unauthenticated request is rejected by middleware before reaching UpgradeFunc.
	unauthSpy := newSpyResponseWriter()
	srv.ServeHTTP(unauthSpy, httptest.NewRequest(http.MethodGet, "http://example.com/api/ws", nil))
	if unauthSpy.statusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upgrade status = %d, want 401", unauthSpy.statusCode)
	}

	httpReq := httptest.NewRequest(http.MethodGet, "http://example.com/api/ws", nil)
	httpReq.Header.Set("Authorization", "Bearer tok-123")
	httpReq.Header.Set("Origin", "https://ws.example.com")
	srv.ServeHTTP(spy, httpReq)

	if gotUser != "alice" {
		t.Fatalf("identity attribute = %v, want alice", gotUser)
	}
	if !gotRawWriter {
		t.Fatal("UpgradeFunc did not receive the raw http.ResponseWriter")
	}
	if gotWriteHeader != 0 {
		t.Fatalf("WriteHeader called %d times before UpgradeFunc, want 0", gotWriteHeader)
	}
	if len(gotDeadlines) != 1 || !gotDeadlines[0].IsZero() {
		t.Fatalf("SetWriteDeadline calls = %v, want [zero time]", gotDeadlines)
	}
	if gotAuthHeader != "alice" || gotCorsHeader != "https://ws.example.com" || spy.header.Get("X-Handler") != "upgraded" {
		t.Fatalf("headers missing: auth=%q cors=%q handler=%q", gotAuthHeader, gotCorsHeader, spy.header.Get("X-Handler"))
	}
	if len(gotSetCookies) != 2 {
		t.Fatalf("Set-Cookie values = %v, want 2 (ws_mode + session)", gotSetCookies)
	}
	if gotReqPath != "/ws" {
		t.Fatalf("upgraded request path = %q, want /ws", gotReqPath)
	}
	if spy.statusCode != http.StatusSwitchingProtocols {
		t.Fatalf("final status = %d, want 101", spy.statusCode)
	}

	// Part 2: Real TCP server with short WriteTimeout + hijack + bidirectional echo.
	tcpApp := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		identity, _ := req.Attribute("identity")
		return cakehttp.NewResponse().
			WithHeader("X-Handler", "hijacked").
			SetUpgrade(func(_ context.Context, w http.ResponseWriter, _ *http.Request) error {
				// Sleep past WriteTimeout before responding and hijacking.
				time.Sleep(80 * time.Millisecond)
				w.Header().Set("Connection", "Upgrade")
				w.Header().Set("Upgrade", "echo")
				w.WriteHeader(http.StatusSwitchingProtocols)
				conn, rw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					return err
				}
				defer func() { _ = conn.Close() }()

				time.Sleep(80 * time.Millisecond)
				line, err := rw.ReadString('\n')
				if err != nil {
					return err
				}
				if _, err := rw.WriteString("echo:" + identity.(string) + ":" + line); err != nil {
					return err
				}
				return rw.Flush()
			}), nil
	}, authMiddleware)

	addr, _, _ := startTestServer(t, tcpApp, cakehttp.ServerConfig{WriteTimeout: 40 * time.Millisecond}, nil)
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	rawReq := "GET /ws HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer tok-123\r\nOrigin: https://ws.example.com\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n"
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatalf("write upgrade request: %v", err)
	}
	br := bufio.NewReader(conn)
	parsedReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://localhost/ws", nil)
	httpResp, err := http.ReadResponse(br, parsedReq)
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	defer func() { _ = httpResp.Body.Close() }()
	if httpResp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade status = %d, want 101", httpResp.StatusCode)
	}
	if httpResp.Header.Get("X-Auth-User") != "alice" || httpResp.Header.Get("Access-Control-Allow-Origin") != "https://ws.example.com" {
		t.Fatalf("upgrade response headers = %v", httpResp.Header)
	}
	if _, err := io.WriteString(conn, "hello\n"); err != nil {
		t.Fatalf("write message on hijacked conn: %v", err)
	}
	echoLine, err := br.ReadString('\n')
	if err != nil || echoLine != "echo:alice:hello\n" {
		t.Fatalf("echo = %q, err=%v", echoLine, err)
	}
}

func TestServerShutdownCancelsStreamAndUpgradeContexts(t *testing.T) {
	sseStarted := make(chan struct{})
	sseCanceled := make(chan struct{})
	upgradeStarted := make(chan struct{})
	upgradeCanceled := make(chan struct{})
	normalStarted := make(chan struct{})
	normalRelease := make(chan struct{})
	var normalCtxErrAtShutdown atomic.Pointer[error]

	closerSSE := &trackingCloser{Reader: strings.NewReader("unused")}
	closerUpgrade := &trackingCloser{Reader: strings.NewReader("unused")}

	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		switch req.Path() {
		case "/sse":
			return cakehttp.NewResponse().
				WithHeader("Content-Type", "text/event-stream").
				SetBodyStream(closerSSE).
				SetStreamHandler(func(ctx context.Context, w http.ResponseWriter) error {
					if _, err := io.WriteString(w, "data: ready\n\n"); err != nil {
						return err
					}
					_ = http.NewResponseController(w).Flush()
					close(sseStarted)
					<-ctx.Done()
					close(sseCanceled)
					return ctx.Err()
				}), nil

		case "/ws":
			return cakehttp.NewResponse().
				SetBodyStream(closerUpgrade).
				SetUpgrade(func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
					w.WriteHeader(http.StatusSwitchingProtocols)
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						return err
					}
					defer func() { _ = conn.Close() }()
					close(upgradeStarted)
					select {
					case <-ctx.Done():
					case <-r.Context().Done():
					}
					close(upgradeCanceled)
					return ctx.Err()
				}), nil

		default:
			close(normalStarted)
			<-normalRelease
			err := req.Context().Err()
			normalCtxErrAtShutdown.Store(&err)
			return cakehttp.NewResponse().SetBody("ok"), nil
		}
	})

	var logs bytes.Buffer
	var logMu sync.Mutex
	logger := slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{ShutdownTimeout: 5 * time.Second}, logger)
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) { addrs <- a })
	}()
	addr := (<-addrs).String()

	// Start SSE client.
	sseReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/sse", nil)
	sseResp, err := (&http.Client{Timeout: 5 * time.Second}).Do(sseReq)
	if err != nil {
		cancel()
		t.Fatalf("GET /sse: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	<-sseStarted

	// Start Upgrade client.
	wsConn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		cancel()
		t.Fatalf("dial /ws: %v", err)
	}
	defer func() { _ = wsConn.Close() }()
	_, _ = io.WriteString(wsConn, "GET /ws HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	wsReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/ws", nil)
	wsResp, err := http.ReadResponse(bufio.NewReader(wsConn), wsReq)
	if err != nil {
		cancel()
		t.Fatalf("ReadResponse /ws: %v", err)
	}
	_ = wsResp.Body.Close()
	<-upgradeStarted

	// Start normal in-flight request to verify BaseContext stays uncanceled.
	normalDone := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/normal", nil)
		r, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			normalDone <- "err:" + err.Error()
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		normalDone <- string(b)
	}()
	<-normalStarted

	// Trigger graceful server shutdown.
	cancel()

	// Both streaming and upgrade contexts must cancel immediately without waiting for ShutdownTimeout.
	for name, ch := range map[string]<-chan struct{}{"sse": sseCanceled, "upgrade": upgradeCanceled} {
		select {
		case <-ch:
		case <-time.After(1 * time.Second):
			t.Fatalf("%s streamCtx was not canceled on server shutdown", name)
		}
	}

	// Normal in-flight request still has uncanceled req.Context() and finishes cleanly.
	close(normalRelease)
	if got := <-normalDone; got != "ok" {
		t.Fatalf("normal in-flight response = %q, want ok", got)
	}
	if p := normalCtxErrAtShutdown.Load(); p == nil || *p != nil {
		t.Fatalf("normal request Context().Err() during shutdown = %v, want nil", p)
	}

	// Server shuts down cleanly and quickly.
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServe = %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("ListenAndServe waited too long to shut down")
	}

	if closerSSE.closed.Load() != 1 || closerUpgrade.closed.Load() != 1 {
		t.Fatalf("closers not released: sse=%d upgrade=%d", closerSSE.closed.Load(), closerUpgrade.closed.Load())
	}

	logMu.Lock()
	logOutput := logs.String()
	logMu.Unlock()
	if strings.Contains(logOutput, "level=ERROR") {
		t.Fatalf("clean shutdown cancellation logged ERROR: %s", logOutput)
	}
}

func TestServerClientDisconnectCancelsStreamContext(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})

	app := appFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().
			WithHeader("Content-Type", "text/event-stream").
			SetStreamHandler(func(ctx context.Context, w http.ResponseWriter) error {
				_, _ = io.WriteString(w, "data: hi\n\n")
				_ = http.NewResponseController(w).Flush()
				close(started)
				<-ctx.Done()
				close(canceled)
				return ctx.Err()
			}), nil
	})

	addr, _, _ := startTestServer(t, app, cakehttp.ServerConfig{}, nil)
	reqCtx, reqCancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+addr+"/", nil)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		reqCancel()
		t.Fatalf("GET: %v", err)
	}
	<-started
	reqCancel()
	_ = resp.Body.Close()

	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("client disconnect did not cancel stream context")
	}
}

func TestResponseEmitterDeadlineAndHandoffs(t *testing.T) {
	emitter := cakehttp.NewResponseEmitter()

	// 1. Normal response does not clear write deadline.
	normalSpy := newSpyResponseWriter()
	if err := emitter.Emit(cakehttp.NewResponse().SetBody("ok"), normalSpy); err != nil {
		t.Fatalf("Emit normal: %v", err)
	}
	if len(normalSpy.deadlines) != 0 || normalSpy.statusCode != http.StatusOK || normalSpy.buf.String() != "ok" {
		t.Fatalf("normal emit: deadlines=%v status=%d body=%q", normalSpy.deadlines, normalSpy.statusCode, normalSpy.buf.String())
	}

	// 2. CallbackStream with SetDisableWriteTimeout(true) clears deadline and receives unwrapped ResponseWriter.
	cbSpy := newSpyResponseWriter()
	cbResp := cakehttp.NewResponse().
		SetDisableWriteTimeout(true).
		WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
			fl, ok := w.(http.Flusher)
			if !ok {
				return errors.New("expected http.Flusher")
			}
			_, _ = io.WriteString(w, "part")
			fl.Flush()
			return nil
		}))
	if err := emitter.Emit(cbResp, cbSpy); err != nil {
		t.Fatalf("Emit callback: %v", err)
	}
	if len(cbSpy.deadlines) != 1 || !cbSpy.deadlines[0].IsZero() || cbSpy.flushes < 2 || cbSpy.buf.String() != "part" {
		t.Fatalf("callback emit: deadlines=%v flushes=%d body=%q", cbSpy.deadlines, cbSpy.flushes, cbSpy.buf.String())
	}

	// 3. StreamHandler clears deadline, calls WriteHeader, flushes, and closes Response on error.
	streamSpy := newSpyResponseWriter()
	streamCloser := &trackingCloser{Reader: strings.NewReader("unused")}
	errStream := errors.New("stream broke")
	streamResp := cakehttp.NewResponse().
		SetBodyStream(streamCloser).
		SetStreamHandler(func(_ context.Context, w http.ResponseWriter) error {
			if w != streamSpy || streamSpy.writeHeaders != 1 || streamSpy.flushes != 1 {
				t.Fatalf("unexpected writer state: same=%v headers=%d flushes=%d", w == streamSpy, streamSpy.writeHeaders, streamSpy.flushes)
			}
			return errStream
		})
	if err := emitter.Emit(streamResp, streamSpy); !errors.Is(err, errStream) {
		t.Fatalf("Emit stream error = %v, want %v", err, errStream)
	}
	if len(streamSpy.deadlines) != 1 || !streamSpy.deadlines[0].IsZero() || streamCloser.closed.Load() != 1 {
		t.Fatalf("stream emit cleanup failed: deadlines=%v closed=%d", streamSpy.deadlines, streamCloser.closed.Load())
	}

	// 4. Upgrade clears deadline, skips WriteHeader, copies headers/cookies/links, and closes Response on error.
	upSpy := newSpyResponseWriter()
	upCloser := &trackingCloser{Reader: strings.NewReader("unused")}
	errUpgrade := errors.New("upgrade rejected")
	upResp := cakehttp.NewResponse().
		WithHeader("X-Custom", "v").
		WithLink(cakehttp.NewRelLink("/ws", "self", nil)).
		SetBodyStream(upCloser).
		SetUpgrade(func(_ context.Context, w http.ResponseWriter, _ *http.Request) error {
			if w != upSpy || upSpy.writeHeaders != 0 || upSpy.header.Get("X-Custom") != "v" || len(upSpy.header.Values("Link")) != 1 {
				t.Fatalf("unexpected upgrade state: same=%v headers=%d hdr=%v", w == upSpy, upSpy.writeHeaders, upSpy.header)
			}
			return errUpgrade
		})
	if err := upResp.SetCookie(&http.Cookie{Name: "tok", Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := emitter.Emit(upResp, upSpy); !errors.Is(err, errUpgrade) {
		t.Fatalf("Emit upgrade error = %v, want %v", err, errUpgrade)
	}
	if len(upSpy.deadlines) != 1 || !upSpy.deadlines[0].IsZero() || upCloser.closed.Load() != 1 || len(upSpy.header.Values("Set-Cookie")) != 1 {
		t.Fatalf("upgrade emit cleanup failed: deadlines=%v closed=%d cookies=%v", upSpy.deadlines, upCloser.closed.Load(), upSpy.header.Values("Set-Cookie"))
	}

	// 5. EmitRequest passes non-nil *http.Request and r.Context() to UpgradeFunc and StreamHandler.
	type ctxKey struct{}
	reqWithVal := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
	reqWithVal = reqWithVal.WithContext(context.WithValue(reqWithVal.Context(), ctxKey{}, "req-ctx-val"))

	var gotUpgradeReq *http.Request
	var gotUpgradeCtxVal any
	emitReqUpSpy := newSpyResponseWriter()
	emitReqUpResp := cakehttp.NewResponse().SetUpgrade(func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		gotUpgradeReq = r
		gotUpgradeCtxVal = ctx.Value(ctxKey{})
		w.WriteHeader(http.StatusSwitchingProtocols)
		return nil
	})
	if err := emitter.EmitRequest(emitReqUpResp, emitReqUpSpy, reqWithVal); err != nil {
		t.Fatalf("EmitRequest upgrade: %v", err)
	}
	if gotUpgradeReq != reqWithVal || gotUpgradeCtxVal != "req-ctx-val" {
		t.Fatalf("EmitRequest upgrade got req=%v ctxVal=%v, want %v / req-ctx-val", gotUpgradeReq, gotUpgradeCtxVal, reqWithVal)
	}

	var gotStreamCtxVal any
	emitReqStreamSpy := newSpyResponseWriter()
	emitReqStreamResp := cakehttp.NewResponse().SetStreamHandler(func(ctx context.Context, _ http.ResponseWriter) error {
		gotStreamCtxVal = ctx.Value(ctxKey{})
		return nil
	})
	if err := emitter.EmitRequest(emitReqStreamResp, emitReqStreamSpy, reqWithVal); err != nil {
		t.Fatalf("EmitRequest stream: %v", err)
	}
	if gotStreamCtxVal != "req-ctx-val" {
		t.Fatalf("EmitRequest stream ctxVal = %v, want req-ctx-val", gotStreamCtxVal)
	}
}

func TestServerClosesResponseOnUpgradeAndStreamErrors(t *testing.T) {
	upCloser := &trackingCloser{Reader: strings.NewReader("unused")}
	streamCloser := &trackingCloser{Reader: strings.NewReader("unused")}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if req.Path() == "/up" {
			return cakehttp.NewResponse().
				SetBodyStream(upCloser).
				SetUpgrade(func(context.Context, http.ResponseWriter, *http.Request) error {
					return errors.New("handshake failed")
				}), nil
		}
		return cakehttp.NewResponse().
			SetBodyStream(streamCloser).
			SetStreamHandler(func(context.Context, http.ResponseWriter) error {
				return errors.New("stream write failed")
			}), nil
	})

	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, logger)

	upSpy := newSpyResponseWriter()
	srv.ServeHTTP(upSpy, httptest.NewRequest(http.MethodGet, "/up", nil))
	if upSpy.writeHeaders != 0 || upCloser.closed.Load() != 1 {
		t.Fatalf("upgrade error: writeHeaders=%d closed=%d", upSpy.writeHeaders, upCloser.closed.Load())
	}

	streamSpy := newSpyResponseWriter()
	srv.ServeHTTP(streamSpy, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if streamSpy.writeHeaders != 1 || streamCloser.closed.Load() != 1 {
		t.Fatalf("stream error: writeHeaders=%d closed=%d", streamSpy.writeHeaders, streamCloser.closed.Load())
	}

	if !strings.Contains(logs.String(), "handshake failed") || !strings.Contains(logs.String(), "stream write failed") {
		t.Fatalf("expected errors logged, got: %s", logs.String())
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
