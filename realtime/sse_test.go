package realtime_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/realtime"
)

type spyResponseWriter struct {
	mu      sync.Mutex
	header  http.Header
	buf     bytes.Buffer
	status  int
	flushes int
}

func newSpyResponseWriter() *spyResponseWriter {
	return &spyResponseWriter{header: make(http.Header)}
}

func (s *spyResponseWriter) Header() http.Header { return s.header }

func (s *spyResponseWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.buf.Write(p)
}

func (s *spyResponseWriter) WriteHeader(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == 0 {
		s.status = code
	}
}

func (s *spyResponseWriter) Flush() {
	s.mu.Lock()
	s.flushes++
	s.mu.Unlock()
}

func (s *spyResponseWriter) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *spyResponseWriter) Flushes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushes
}

type testApp struct {
	middlewares []cakehttp.Middleware
	handler     cakehttp.HandlerFunc
}

func (a *testApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	for _, mw := range a.middlewares {
		q.Add(mw)
	}
	return q
}

func (a *testApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.handler(req)
}

type staticTokenResolver struct {
	users map[string]map[string]any
}

func (r *staticTokenResolver) Find(_ context.Context, conditions map[string]any, _ string) (any, error) {
	tok, _ := conditions["token"].(string)
	if u, ok := r.users[tok]; ok {
		return u, nil
	}
	return nil, nil
}

func TestFormatEventAndSanitization(t *testing.T) {
	frame, err := realtime.FormatEvent(realtime.Event{
		ID:    "42\nevent: spoofed",
		Name:  "article.updated\r\nid: 99",
		Retry: 1500 * time.Millisecond,
		Data:  "first line\r\nsecond line\rthird line",
	})
	if err != nil {
		t.Fatalf("FormatEvent string: %v", err)
	}
	want := "id: 42event: spoofed\nevent: article.updatedid: 99\nretry: 1500\ndata: first line\ndata: second line\ndata: third line\n\n"
	if string(frame) != want {
		t.Fatalf("got frame:\n%q\nwant:\n%q", string(frame), want)
	}

	jsonFrame, err := realtime.FormatEvent(realtime.Event{
		Name: "json",
		Data: struct {
			Msg string `json:"msg"`
		}{Msg: "hello"},
	})
	if err != nil {
		t.Fatalf("FormatEvent json: %v", err)
	}
	if string(jsonFrame) != "event: json\ndata: {\"msg\":\"hello\"}\n\n" {
		t.Fatalf("got jsonFrame %q", string(jsonFrame))
	}

	nilFrame, err := realtime.FormatEvent(realtime.Event{ID: "n1", Data: nil})
	if err != nil {
		t.Fatalf("FormatEvent nil: %v", err)
	}
	if string(nilFrame) != "id: n1\ndata: \n\n" {
		t.Fatalf("got nilFrame %q", string(nilFrame))
	}
}

func TestServeSSEValidationHeadersReplayAndHeartbeat(t *testing.T) {
	hub := realtime.NewHub(realtime.WithHeartbeat(25 * time.Millisecond))
	t.Cleanup(func() { _ = hub.Close() })

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/events", nil))
	resp := cakehttp.NewResponse()

	if err := hub.ServeSSE(nil, resp, "topic"); !errors.Is(err, realtime.ErrNilRequest) {
		t.Fatalf("nil req err = %v, want ErrNilRequest", err)
	}
	if err := hub.ServeSSE(req, nil, "topic"); !errors.Is(err, realtime.ErrNilResponse) {
		t.Fatalf("nil resp err = %v, want ErrNilResponse", err)
	}
	if err := hub.ServeSSE(req, resp, ""); !errors.Is(err, realtime.ErrEmptyTopic) {
		t.Fatalf("empty topic err = %v, want ErrEmptyTopic", err)
	}

	httpReq := httptest.NewRequest(http.MethodGet, "http://example.com/events", nil)
	httpReq.Header.Set("Last-Event-ID", "1")
	sreq := cakehttp.NewServerRequest(httpReq)

	replayed := make(chan struct{})
	sseResp, err := hub.ServeSSEHandler(sreq, "news", realtime.SSEOptions{
		Retry: 2 * time.Second,
		Replay: func(_ context.Context, lastID string) ([]realtime.Event, error) {
			if lastID != "1" {
				return nil, fmt.Errorf("unexpected lastID %q", lastID)
			}
			// Simulate event "3" also arriving live while replay executes.
			_ = hub.Publish(context.Background(), "news", realtime.Event{ID: "3", Name: "item", Data: "three"})
			close(replayed)
			return []realtime.Event{
				{ID: "2", Name: "item", Data: "two"},
				{ID: "3", Name: "item", Data: "three"},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("ServeSSEHandler: %v", err)
	}
	if got := sseResp.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := sseResp.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := sseResp.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if !sseResp.DisableWriteTimeout() {
		t.Fatal("expected DisableWriteTimeout() to be true")
	}

	spy := newSpyResponseWriter()
	streamCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- sseResp.StreamHandler()(streamCtx, spy)
	}()

	<-replayed
	_ = hub.Publish(context.Background(), "news", realtime.Event{ID: "4", Name: "item", Data: "four"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		out := spy.String()
		if strings.Contains(out, "id: 4") && strings.Contains(out, ": keepalive\n\n") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stream handler error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stream handler did not exit after cancel")
	}

	out := spy.String()
	if !strings.HasPrefix(out, "retry: 2000\n\n") {
		t.Fatalf("missing initial retry frame in:\n%s", out)
	}
	if strings.Count(out, "id: 3\n") != 1 {
		t.Fatalf("expected replayed event 3 to be deduplicated (count=%d) in:\n%s", strings.Count(out, "id: 3\n"), out)
	}
	if !strings.Contains(out, "id: 2\nevent: item\ndata: two\n\n") || !strings.Contains(out, "id: 4\nevent: item\ndata: four\n\n") {
		t.Fatalf("missing expected SSE frames in:\n%s", out)
	}
	if !strings.Contains(out, ": keepalive\n\n") {
		t.Fatalf("missing keepalive heartbeat in:\n%s", out)
	}
	if spy.Flushes() < 4 {
		t.Fatalf("expected flushes after every frame/heartbeat, got %d", spy.Flushes())
	}
}

func TestServeSSEWithCakeHTTPServerAuthShortWriteTimeoutAndShutdown(t *testing.T) {
	const shortWriteTimeout = 50 * time.Millisecond

	resolver := &staticTokenResolver{
		users: map[string]map[string]any{
			"secret-token": {"id": 1, "username": "ada"},
		},
	}

	newAuthMiddleware := func(redirectURL string) *authentication.Middleware {
		return authentication.NewMiddleware(func(*cakehttp.ServerRequest) *authentication.Service {
			id := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
				TokenField: "token",
				DataField:  authentication.CredentialToken,
				Resolver:   resolver,
			})
			svc := authentication.NewService(authentication.ServiceConfig{
				UnauthenticatedRedirect: redirectURL,
			})
			svc.AddAuthenticator(authentication.NewTokenAuthenticator(id, authentication.TokenAuthenticatorConfig{
				Header:      "Authorization",
				TokenPrefix: "Bearer",
			}))
			return svc
		})
	}

	hub := realtime.NewHub(realtime.WithHeartbeat(35 * time.Millisecond))
	t.Cleanup(func() { _ = hub.Close() })

	var (
		historyMu sync.Mutex
		history   = []realtime.Event{
			{ID: "e1", Name: "msg", Data: "first"},
			{ID: "e2", Name: "msg", Data: "missed-while-away"},
		}
	)

	makeSSEApp := func(redirectURL string) *testApp {
		return &testApp{
			middlewares: []cakehttp.Middleware{newAuthMiddleware(redirectURL)},
			handler: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
				identity, _ := req.Attribute("identity")
				if identity == nil {
					return nil, authentication.ErrUnauthenticated
				}
				return hub.ServeSSEHandler(req, "room:1", realtime.SSEOptions{
					Replay: func(_ context.Context, lastEventID string) ([]realtime.Event, error) {
						historyMu.Lock()
						defer historyMu.Unlock()
						var out []realtime.Event
						found := false
						for _, ev := range history {
							if found {
								out = append(out, ev)
							}
							if ev.ID == lastEventID {
								found = true
							}
						}
						return out, nil
					},
				})
			},
		}
	}

	startServer := func(t *testing.T, app cakehttp.Application) (string, context.CancelFunc, <-chan error) {
		t.Helper()
		srv := cakehttp.NewServer(app, cakehttp.ServerConfig{
			WriteTimeout:    shortWriteTimeout,
			ShutdownTimeout: 2 * time.Second,
		}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		addrs := make(chan net.Addr, 1)
		done := make(chan error, 1)
		go func() {
			done <- srv.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) { addrs <- a })
		}()
		addr := <-addrs
		return addr.String(), cancel, done
	}

	// Part 1: Unauthenticated request receives 302 redirect when configured.
	redirectAddr, cancelRedirect, doneRedirect := startServer(t, makeSSEApp("/login"))
	noFollowClient := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	reqRedir, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+redirectAddr+"/sse", nil)
	respRedir, err := noFollowClient.Do(reqRedir)
	if err != nil {
		cancelRedirect()
		t.Fatalf("GET redirect unauth: %v", err)
	}
	_ = respRedir.Body.Close()
	if respRedir.StatusCode != http.StatusFound || respRedir.Header.Get("Location") != "/login" {
		cancelRedirect()
		t.Fatalf("unauthenticated redirect = %d %q, want 302 /login", respRedir.StatusCode, respRedir.Header.Get("Location"))
	}
	cancelRedirect()
	if err := <-doneRedirect; err != nil {
		t.Fatalf("redirect server shutdown: %v", err)
	}

	// Part 2: 401 rejection, WriteTimeout outliving, heartbeat, live events, Last-Event-ID replay, graceful shutdown.
	addr, cancelServer, serverDone := startServer(t, makeSSEApp(""))
	baseURL := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated request blocked with 401.
	reqUnauth, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/sse", nil)
	respUnauth, err := client.Do(reqUnauth)
	if err != nil {
		cancelServer()
		t.Fatalf("GET unauth: %v", err)
	}
	_ = respUnauth.Body.Close()
	if respUnauth.StatusCode != http.StatusUnauthorized {
		cancelServer()
		t.Fatalf("unauthenticated status = %d, want 401", respUnauth.StatusCode)
	}

	// Authenticated SSE stream outlives 50ms WriteTimeout (>140ms), receives heartbeats + live events.
	reqSSE1, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/sse", nil)
	reqSSE1.Header.Set("Authorization", "Bearer secret-token")
	respSSE1, err := client.Do(reqSSE1)
	if err != nil {
		cancelServer()
		t.Fatalf("GET authenticated SSE: %v", err)
	}
	if respSSE1.StatusCode != http.StatusOK || respSSE1.Header.Get("Content-Type") != "text/event-stream" {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("SSE response status=%d headers=%v", respSSE1.StatusCode, respSSE1.Header)
	}

	reader1 := bufio.NewReader(respSSE1.Body)
	// Wait past WriteTimeout (50ms) for at least two keepalives (~70ms+ total).
	time.Sleep(85 * time.Millisecond)
	keepaliveLine, err := reader1.ReadString('\n')
	if err != nil || keepaliveLine != ": keepalive\n" {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("expected keepalive after WriteTimeout, got %q err=%v", keepaliveLine, err)
	}
	blank, _ := reader1.ReadString('\n')
	if blank != "\n" {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("expected blank line after keepalive, got %q", blank)
	}

	// Sleep past WriteTimeout again, then publish live event.
	time.Sleep(70 * time.Millisecond)
	liveEv := realtime.Event{ID: "e3", Name: "msg", Data: map[string]any{"body": "hello\nworld"}}
	historyMu.Lock()
	history = append(history, liveEv)
	historyMu.Unlock()
	if err := hub.Publish(context.Background(), "room:1", liveEv); err != nil {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("Publish live: %v", err)
	}

	frame1, err := readSSEFrame(reader1)
	if err != nil {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("read live SSE frame: %v", err)
	}
	if !strings.Contains(frame1, "id: e3\n") || !strings.Contains(frame1, "event: msg\n") || !strings.Contains(frame1, `"body":"hello\nworld"`) {
		_ = respSSE1.Body.Close()
		cancelServer()
		t.Fatalf("unexpected live SSE frame:\n%s", frame1)
	}
	_ = respSSE1.Body.Close()

	// Reconnect with Last-Event-ID: e1 -> receives replayed e2 and e3, then live e4, then drains on server shutdown!
	reqSSE2, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/sse", nil)
	reqSSE2.Header.Set("Authorization", "Bearer secret-token")
	reqSSE2.Header.Set("Last-Event-ID", "e1")
	respSSE2, err := client.Do(reqSSE2)
	if err != nil {
		cancelServer()
		t.Fatalf("GET reconnect SSE: %v", err)
	}
	defer func() { _ = respSSE2.Body.Close() }()

	reader2 := bufio.NewReader(respSSE2.Body)
	replayed1, err := readSSEFrame(reader2)
	if err != nil || !strings.Contains(replayed1, "id: e2\n") || !strings.Contains(replayed1, "data: missed-while-away\n") {
		cancelServer()
		t.Fatalf("first replayed frame = %q err=%v", replayed1, err)
	}
	replayed2, err := readSSEFrame(reader2)
	if err != nil || !strings.Contains(replayed2, "id: e3\n") {
		cancelServer()
		t.Fatalf("second replayed frame = %q err=%v", replayed2, err)
	}

	if err := hub.Publish(context.Background(), "room:1", realtime.Event{ID: "e4", Name: "msg", Data: "after-replay"}); err != nil {
		cancelServer()
		t.Fatalf("Publish e4: %v", err)
	}
	live2, err := readSSEFrame(reader2)
	if err != nil || !strings.Contains(live2, "id: e4\n") || !strings.Contains(live2, "data: after-replay\n") {
		cancelServer()
		t.Fatalf("live frame after replay = %q err=%v", live2, err)
	}

	// Graceful shutdown drains active SSE stream promptly and cleanly.
	cancelServer()
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("server shutdown error: %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("server shutdown hung waiting for active SSE stream")
	}

	// Client sees EOF after server closes stream.
	_, eofErr := io.ReadAll(reader2)
	if eofErr != nil && !errors.Is(eofErr, io.EOF) {
		// Note: chunked stream closes cleanly on server drain.
		t.Fatalf("expected clean EOF after shutdown, got %v", eofErr)
	}
}

func readSSEFrame(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return b.String(), err
		}
		if strings.HasPrefix(line, ":") {
			// Skip keepalive comment line and its trailing blank line.
			_, _ = r.ReadString('\n')
			continue
		}
		b.WriteString(line)
		if line == "\n" && b.Len() > 1 {
			return b.String(), nil
		}
	}
}

type articlesStreamController struct {
	controller.BaseController
	hub *realtime.Hub
}

func (c *articlesStreamController) Events(topic string) (*cakehttp.Response, error) {
	if err := c.hub.ServeSSE(c.Request(), c.Response(), topic, realtime.SSEOptions{
		Heartbeat: -1, // disable heartbeat for deterministic test
	}); err != nil {
		return nil, err
	}
	return c.Response(), nil
}

func TestServeSSEControllerClientDisconnectHubCloseAndMiddlewareError(t *testing.T) {
	mem := realtime.NewMemoryBroker()
	hub := realtime.NewHub(realtime.WithBroker(mem), realtime.WithHeartbeat(15*time.Millisecond))
	t.Cleanup(func() { _ = hub.Close() })

	// 1. Controller usage + SSEOptions{Heartbeat: -1} + Hub.Close exits stream cleanly.
	ctrlReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/articles/events", nil))
	ctrl := &articlesStreamController{hub: hub}
	if err := controller.InitController(ctrl, ctrlReq, "Articles"); err != nil {
		t.Fatalf("InitController: %v", err)
	}
	resp, err := ctrl.Events("articles:comments:42")
	if err != nil {
		t.Fatalf("ctrl.Events: %v", err)
	}
	if mem.SubscriberCount("articles:comments:42") != 1 {
		t.Fatalf("expected 1 subscriber before stream starts, got %d", mem.SubscriberCount("articles:comments:42"))
	}

	spy := newSpyResponseWriter()
	done := make(chan error, 1)
	go func() {
		done <- resp.StreamHandler()(context.Background(), spy)
	}()

	time.Sleep(40 * time.Millisecond)
	if strings.Contains(spy.String(), ": keepalive") {
		t.Fatalf("expected Heartbeat: -1 to suppress keepalive, got %q", spy.String())
	}
	_ = hub.Publish(context.Background(), "articles:comments:42", realtime.Event{ID: "c1", Data: "comment"})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !strings.Contains(spy.String(), "data: comment\n\n") {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(spy.String(), "data: comment\n\n") {
		t.Fatalf("did not receive controller SSE event: %q", spy.String())
	}

	_ = hub.Close()
	select {
	case streamErr := <-done:
		if streamErr != nil {
			t.Fatalf("expected clean exit on Hub.Close, got %v", streamErr)
		}
	case <-time.After(time.Second):
		t.Fatal("SSE stream did not exit after Hub.Close")
	}

	// 2. Post-middleware error releases subscription via resp.Close(), and Replay error cleans up.
	mem2 := realtime.NewMemoryBroker()
	hub2 := realtime.NewHub(realtime.WithBroker(mem2))
	t.Cleanup(func() { _ = hub2.Close() })

	postErrApp := &testApp{
		middlewares: []cakehttp.Middleware{
			cakehttp.MiddlewareFunc(func(r *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
				resp, err := next.Handle(r)
				if err != nil {
					return nil, err
				}
				// Returning (resp, err) triggers cakehttp.Server's resp.Close() cleanup.
				return resp, errors.New("post-middleware failure")
			}),
		},
		handler: hub2.SSEHandler("post-err"),
	}
	srv := cakehttp.NewServer(postErrApp, cakehttp.ServerConfig{}, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com/sse", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("post-middleware error status = %d, want 500", rec.Code)
	}
	if got := mem2.SubscriberCount("post-err"); got != 0 {
		t.Fatalf("SubscriberCount after post-middleware error = %d, want 0", got)
	}

	// 3. Replay error exits StreamHandler and unsubscribes cleanly.
	replayErrSentinel := errors.New("replay backend down")
	reqReplay := httptest.NewRequest(http.MethodGet, "http://example.com/sse", nil)
	reqReplay.Header.Set("Last-Event-ID", "10")
	sreqReplay := cakehttp.NewServerRequest(reqReplay)
	respReplay, err := hub2.ServeSSEHandler(sreqReplay, "replay-err", realtime.SSEOptions{
		Replay: func(context.Context, string) ([]realtime.Event, error) {
			return nil, replayErrSentinel
		},
	})
	if err != nil {
		t.Fatalf("ServeSSEHandler: %v", err)
	}
	if err := respReplay.StreamHandler()(context.Background(), newSpyResponseWriter()); !errors.Is(err, replayErrSentinel) {
		t.Fatalf("replay error = %v, want %v", err, replayErrSentinel)
	}
	if got := mem2.SubscriberCount("replay-err"); got != 0 {
		t.Fatalf("SubscriberCount after replay error = %d, want 0", got)
	}

	// 4. Real HTTP client disconnect unsubscribes cleanly.
	srv2 := cakehttp.NewServer(&testApp{handler: hub2.SSEHandler("disconnect")}, cakehttp.ServerConfig{WriteTimeout: 50 * time.Millisecond}, nil)
	ctxSrv, cancelSrv := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	srvDone := make(chan error, 1)
	go func() {
		srvDone <- srv2.ListenAndServe(ctxSrv, "127.0.0.1:0", func(a net.Addr) { addrs <- a })
	}()
	addr := (<-addrs).String()
	defer func() {
		cancelSrv()
		if err := <-srvDone; err != nil {
			t.Error(err)
		}
	}()

	reqCtx, cancelClient := context.WithCancel(context.Background())
	reqDisc, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+addr+"/sse", nil)
	respDisc, err := (&http.Client{Timeout: 3 * time.Second}).Do(reqDisc)
	if err != nil {
		t.Fatalf("GET disconnect SSE: %v", err)
	}
	_ = respDisc.Body.Close()
	cancelClient()

	waitSubGone := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitSubGone) && mem2.SubscriberCount("disconnect") > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := mem2.SubscriberCount("disconnect"); got != 0 {
		t.Fatalf("SubscriberCount after client disconnect = %d, want 0", got)
	}
}
