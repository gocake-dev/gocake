package cakehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Defaults for HealthConfig when fields are left zero.
const (
	DefaultHealthLivePath  = "/healthz"
	DefaultHealthReadyPath = "/readyz"
	DefaultHealthTimeout   = 5 * time.Second
)

// HealthCheck probes the readiness of a dependency under the request context
// bounded by HealthConfig.Timeout. Returning a non-nil error marks the
// readiness check unhealthy.
type HealthCheck func(ctx context.Context) error

// HealthConfig configures NewHealthMiddleware. Zero fields take defaults:
// LivePath defaults to "/healthz", ReadyPath to "/readyz", Timeout to 5s, and
// ExposeDetails defaults to false so readiness failures return "unhealthy"
// rather than raw internal errors or panic messages.
type HealthConfig struct {
	LivePath      string
	ReadyPath     string
	Checks        map[string]HealthCheck
	Timeout       time.Duration
	ExposeDetails bool
	Logger        *slog.Logger
}

type healthCheckEntry struct {
	name string
	fn   HealthCheck
}

// HealthMiddleware serves liveness and readiness HTTP endpoints on GET and
// HEAD requests, passing all other requests through to the next handler.
type HealthMiddleware struct {
	livePath      string
	readyPath     string
	checks        []healthCheckEntry
	timeout       time.Duration
	exposeDetails bool
	logger        *slog.Logger
}

// NewHealthMiddleware returns middleware handling GET and HEAD requests to
// LivePath (default "/healthz") and ReadyPath (default "/readyz").
func NewHealthMiddleware(cfg HealthConfig) Middleware {
	livePath := cfg.LivePath
	if livePath == "" {
		livePath = DefaultHealthLivePath
	}
	readyPath := cfg.ReadyPath
	if readyPath == "" {
		readyPath = DefaultHealthReadyPath
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultHealthTimeout
	}
	var checks []healthCheckEntry
	if len(cfg.Checks) > 0 {
		names := slices.Sorted(maps.Keys(cfg.Checks))
		checks = make([]healthCheckEntry, 0, len(names))
		for _, name := range names {
			checks = append(checks, healthCheckEntry{name: name, fn: cfg.Checks[name]})
		}
	}
	return &HealthMiddleware{
		livePath:      livePath,
		readyPath:     readyPath,
		checks:        checks,
		timeout:       timeout,
		exposeDetails: cfg.ExposeDetails,
		logger:        cfg.Logger,
	}
}

type liveHealthPayload struct {
	Status string `json:"status"`
}

type readyHealthPayload struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// Process answers GET/HEAD requests for LivePath and ReadyPath and delegates
// everything else to next.
func (m *HealthMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if !req.IsMethod(http.MethodGet, http.MethodHead) {
		return next.Handle(req)
	}
	headOnly := req.Method() == http.MethodHead
	switch req.Path() {
	case m.livePath:
		return healthJSONResponse(http.StatusOK, liveHealthPayload{Status: "ok"}, headOnly)
	case m.readyPath:
		return m.handleReady(req.Context(), headOnly)
	default:
		return next.Handle(req)
	}
}

func (m *HealthMiddleware) handleReady(ctx context.Context, headOnly bool) (*Response, error) {
	results := make(map[string]string, len(m.checks))
	if len(m.checks) == 0 {
		return healthJSONResponse(http.StatusOK, readyHealthPayload{
			Status: "ok",
			Checks: results,
		}, headOnly)
	}

	checkCtx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()

	chs := make([]chan error, len(m.checks))
	var wg sync.WaitGroup
	for i, entry := range m.checks {
		ch := make(chan error, 1)
		chs[i] = ch
		wg.Add(1)
		go func(fn HealthCheck, out chan<- error) {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					out <- fmt.Errorf("panic: %v", p)
				}
			}()
			if fn == nil {
				out <- errors.New("nil health check")
				return
			}
			out <- fn(checkCtx)
		}(entry.fn, ch)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-checkCtx.Done():
	}

	healthy := true
	for i, entry := range m.checks {
		var err error
		select {
		case err = <-chs[i]:
		default:
			if ctxErr := checkCtx.Err(); ctxErr != nil {
				err = ctxErr
			} else {
				err = context.DeadlineExceeded
			}
		}
		if err != nil {
			healthy = false
			if m.logger != nil {
				m.logger.Error("readiness check failed", "check", entry.name, "error", err)
			}
			if m.exposeDetails {
				results[entry.name] = "error: " + err.Error()
			} else {
				results[entry.name] = "unhealthy"
			}
		} else {
			results[entry.name] = "ok"
		}
	}

	status := http.StatusOK
	state := "ok"
	if !healthy {
		status = http.StatusServiceUnavailable
		state = "unhealthy"
	}
	return healthJSONResponse(status, readyHealthPayload{
		Status: state,
		Checks: results,
	}, headOnly)
}

func healthJSONResponse(status int, payload any, headOnly bool) (*Response, error) {
	resp := NewResponse().SetStatus(status)
	resp.Header().Set("Content-Type", "application/json")
	resp.Header().Set("Cache-Control", "no-store")
	if headOnly {
		return resp, nil
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("cakehttp: marshal health response: %w", err)
	}
	resp.SetBody(string(b))
	return resp, nil
}
