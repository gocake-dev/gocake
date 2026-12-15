package cakehttp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

type greeter interface {
	Greet(name string) string
}

type plainGreeter struct{}

func (plainGreeter) Greet(name string) string { return "hello " + name }

type decoratedGreeter struct{ inner greeter }

func (d decoratedGreeter) Greet(name string) string { return "[" + d.inner.Greet(name) + "]" }

func TestBaseApplicationContainerOnRequestAndConcurrentAccess(t *testing.T) {
	app := cakehttp.NewBaseApplication("", nil, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		c := cakehttp.ContainerFromRequest(req)
		if c == nil {
			t.Error("ContainerFromRequest returned nil inside handler")
			return cakehttp.NewResponse().SetStatus(http.StatusInternalServerError), nil
		}
		if fromCtx := cakehttp.ContainerFromContext(req.Context()); fromCtx != c {
			t.Errorf("ContainerFromContext = %p, want %p", fromCtx, c)
		}
		g, err := core.Service[greeter](req.Context(), c, "greeter")
		if err != nil {
			return nil, err
		}
		return cakehttp.NewResponse().SetBody(g.Greet("world")), nil
	}))
	app.SetServicesHook(func(c *core.Container) {
		core.ProvideShared[greeter](c, "greeter", func(context.Context, *core.Container) (greeter, error) {
			return plainGreeter{}, nil
		})
		if err := core.Decorate[greeter](context.Background(), c, "greeter", func(_ context.Context, _ *core.Container, inner greeter) (greeter, error) {
			return decoratedGreeter{inner: inner}, nil
		}); err != nil {
			t.Fatalf("Decorate: %v", err)
		}
	})
	var middlewareSawContainer atomic.Bool
	app.SetMiddlewareHook(func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
		return q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			if cakehttp.ContainerFromRequest(req) != nil {
				middlewareSawContainer.Store(true)
			}
			return next.Handle(req)
		}))
	})

	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)

	// Run concurrent HTTP requests to validate race-free container resolution.
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusOK || rec.Body.String() != "[hello world]" {
				t.Errorf("response = %d %q, want 200 [hello world]", rec.Code, rec.Body.String())
			}
		})
	}
	wg.Wait()

	if !middlewareSawContainer.Load() {
		t.Error("expected middleware to see container via cakehttp.ContainerFromRequest")
	}
}
