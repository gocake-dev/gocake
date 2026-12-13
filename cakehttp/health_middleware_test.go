package cakehttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestHealthMiddlewareLiveness(t *testing.T) {
	nextCalled := false
	next := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		nextCalled = true
		return cakehttp.NewResponse().SetBody("next"), nil
	})

	mw := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{})

	// GET /healthz returns 200 OK JSON with Cache-Control: no-store.
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/healthz", nil))
	resp, err := mw.Process(req, next)
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	if nextCalled {
		t.Fatal("next handler should not be called for /healthz")
	}
	if resp.StatusCode() != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode())
	}
	if got := resp.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := resp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := string(resp.Body()); got != `{"status":"ok"}` {
		t.Errorf("body = %q, want %q", got, `{"status":"ok"}`)
	}

	// HEAD /healthz returns 200 OK with empty body and same headers.
	headReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodHead, "/healthz", nil))
	headResp, err := mw.Process(headReq, next)
	if err != nil {
		t.Fatalf("HEAD /healthz: %v", err)
	}
	if headResp.StatusCode() != http.StatusOK || len(headResp.Body()) != 0 ||
		headResp.Header().Get("Cache-Control") != "no-store" ||
		headResp.Header().Get("Content-Type") != "application/json" {
		t.Errorf("HEAD /healthz = status %d headers %v body %q", headResp.StatusCode(), headResp.Header(), string(headResp.Body()))
	}
}

func TestHealthMiddlewareReadinessAllPassAndConcurrent(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	bothStarted := make(chan struct{})
	var once sync.Once

	check := func() cakehttp.HealthCheck {
		return func(ctx context.Context) error {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur >= 2 {
				once.Do(func() { close(bothStarted) })
			}
			select {
			case <-bothStarted:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	mw := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Timeout: time.Second,
		Checks: map[string]cakehttp.HealthCheck{
			"db":    check(),
			"redis": check(),
		},
	})

	next := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		t.Fatal("next handler should not be called for /readyz")
		return nil, nil
	})

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil))
	resp, err := mw.Process(req, next)
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	if resp.StatusCode() != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode())
	}
	if maxInFlight.Load() < 2 {
		t.Errorf("checks did not run concurrently: maxInFlight = %d", maxInFlight.Load())
	}
	if got := resp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := string(resp.Body()); got != `{"status":"ok","checks":{"db":"ok","redis":"ok"}}` {
		t.Errorf("body = %q", got)
	}
}

func TestHealthMiddlewareReadinessFailuresTimeoutAndPanic(t *testing.T) {
	mw := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Timeout: 50 * time.Millisecond,
		Checks: map[string]cakehttp.HealthCheck{
			"db": func(context.Context) error {
				return errors.New("connection refused")
			},
			"cache": func(context.Context) error {
				return nil
			},
		},
	})

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil))
	resp, err := mw.Process(req, nil)
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	if resp.StatusCode() != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", resp.StatusCode())
	}
	if got := string(resp.Body()); got != `{"status":"unhealthy","checks":{"cache":"ok","db":"unhealthy"}}` {
		t.Errorf("body = %q", got)
	}
	if strings.Contains(string(resp.Body()), "connection refused") {
		t.Errorf("default /readyz leaked raw error: %q", string(resp.Body()))
	}

	// HEAD /readyz preserves 503 status with empty body.
	headResp, err := mw.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodHead, "/readyz", nil)), nil)
	if err != nil || headResp.StatusCode() != http.StatusServiceUnavailable || len(headResp.Body()) != 0 {
		t.Errorf("HEAD /readyz = status %d, err %v, body %q", headResp.StatusCode(), err, string(headResp.Body()))
	}

	// Timeout bounds both context-aware and context-ignoring slow checks.
	releaseHang := make(chan struct{})
	defer close(releaseHang)
	timeoutMW := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Timeout: 40 * time.Millisecond,
		Checks: map[string]cakehttp.HealthCheck{
			"ctx_slow": func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			},
			"blocking_slow": func(context.Context) error {
				<-releaseHang
				return nil
			},
			"panicker": func(context.Context) error {
				panic("boom")
			},
			"nil_check": nil,
		},
	})

	start := time.Now()
	tResp, err := timeoutMW.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("timeout /readyz: %v", err)
	}
	if elapsed > time.Second {
		t.Errorf("timeout took too long: %s", elapsed)
	}
	if tResp.StatusCode() != http.StatusServiceUnavailable {
		t.Errorf("timeout status = %d, want 503", tResp.StatusCode())
	}
	var payload struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(tResp.Body(), &payload); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, string(tResp.Body()))
	}
	if payload.Status != "unhealthy" {
		t.Errorf("status = %q, want unhealthy", payload.Status)
	}
	for _, key := range []string{"ctx_slow", "blocking_slow", "panicker", "nil_check"} {
		if payload.Checks[key] != "unhealthy" {
			t.Errorf("%s = %q, want unhealthy", key, payload.Checks[key])
		}
	}
	if strings.Contains(string(tResp.Body()), "boom") || strings.Contains(string(tResp.Body()), "nil health check") {
		t.Errorf("default /readyz leaked internal error/panic payload: %s", string(tResp.Body()))
	}
}

func TestHealthMiddlewareExposeDetailsAndLogging(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	// Default (ExposeDetails: false) hides raw errors & panic payloads from HTTP body while logging them.
	redactedMW := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		Logger: logger,
		Checks: map[string]cakehttp.HealthCheck{
			"db": func(context.Context) error {
				return errors.New("postgres://app:secret@10.0.0.5:5432 connection refused")
			},
			"panicker": func(context.Context) error {
				panic("internal panic secret")
			},
		},
	})
	resp, err := redactedMW.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), nil)
	if err != nil {
		t.Fatalf("GET /readyz (redacted): %v", err)
	}
	if resp.StatusCode() != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode())
	}
	body := string(resp.Body())
	if body != `{"status":"unhealthy","checks":{"db":"unhealthy","panicker":"unhealthy"}}` {
		t.Fatalf("unexpected redacted body: %s", body)
	}
	if !strings.Contains(logBuf.String(), "connection refused") || !strings.Contains(logBuf.String(), "internal panic secret") {
		t.Fatalf("expected logger to record internal error & panic, got: %s", logBuf.String())
	}

	// Opt-in ExposeDetails: true returns diagnostic error & panic payloads.
	detailedMW := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		ExposeDetails: true,
		Checks: map[string]cakehttp.HealthCheck{
			"db": func(context.Context) error {
				return errors.New("connection refused")
			},
			"panicker": func(context.Context) error {
				panic("boom")
			},
			"ok_dep": func(context.Context) error {
				return nil
			},
		},
	})
	dResp, err := detailedMW.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/readyz", nil)), nil)
	if err != nil {
		t.Fatalf("GET /readyz (detailed): %v", err)
	}
	var detailed struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(dResp.Body(), &detailed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if detailed.Checks["db"] != "error: connection refused" {
		t.Errorf("db = %q, want error: connection refused", detailed.Checks["db"])
	}
	if detailed.Checks["panicker"] != "error: panic: boom" {
		t.Errorf("panicker = %q, want error: panic: boom", detailed.Checks["panicker"])
	}
	if detailed.Checks["ok_dep"] != "ok" {
		t.Errorf("ok_dep = %q, want ok", detailed.Checks["ok_dep"])
	}
}

func TestHealthMiddlewarePassThroughAndCustomPaths(t *testing.T) {
	mw := cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
		LivePath:  "/live",
		ReadyPath: "/ready",
	})

	nextCalls := 0
	next := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		nextCalls++
		return cakehttp.NewResponse().SetBody("ok:" + req.Method() + ":" + req.Path()), nil
	})

	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodGet, "/"},
		{http.MethodGet, "/healthz"},
		{http.MethodGet, "/readyz"},
		{http.MethodPost, "/live"},
		{http.MethodDelete, "/ready"},
	} {
		req := cakehttp.NewServerRequest(httptest.NewRequest(tc.method, tc.target, nil))
		resp, err := mw.Process(req, next)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.target, err)
		}
		if got := string(resp.Body()); got != "ok:"+tc.method+":"+tc.target {
			t.Errorf("%s %s: body = %q", tc.method, tc.target, got)
		}
	}
	if nextCalls != 5 {
		t.Errorf("nextCalls = %d, want 5", nextCalls)
	}

	// Custom paths respond as expected, including empty checks map on ready.
	liveResp, err := mw.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/live", nil)), next)
	if err != nil || liveResp.StatusCode() != http.StatusOK || string(liveResp.Body()) != `{"status":"ok"}` {
		t.Errorf("GET /live = (%v, %v)", liveResp, err)
	}
	readyResp, err := mw.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/ready", nil)), next)
	if err != nil || readyResp.StatusCode() != http.StatusOK || string(readyResp.Body()) != `{"status":"ok","checks":{}}` {
		t.Errorf("GET /ready = (%v, %v)", readyResp, err)
	}
}

func TestHealthMiddlewareServerIntegrationConcurrent(t *testing.T) {
	var hits atomic.Int32
	srv := cakehttp.NewServer(cakehttp.NewMiddlewareApplication(func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
		return q.Add(cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{
			Checks: map[string]cakehttp.HealthCheck{
				"app": func(context.Context) error {
					hits.Add(1)
					return nil
				},
			},
		}))
	}), cakehttp.ServerConfig{}, nil)

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			path := "/healthz"
			wantStatus := http.StatusOK
			switch idx % 3 {
			case 1:
				path = "/readyz"
			case 2:
				path = "/other"
				wantStatus = http.StatusNotFound
			}
			resp := serve(t, srv, httptest.NewRequest(http.MethodGet, path, nil))
			if resp.StatusCode != wantStatus {
				t.Errorf("%s: status = %d, want %d", path, resp.StatusCode, wantStatus)
			}
		}(i)
	}
	wg.Wait()
	if hits.Load() == 0 {
		t.Error("expected readiness check to be invoked")
	}
}
