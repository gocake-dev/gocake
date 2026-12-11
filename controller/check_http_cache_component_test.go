package controller_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/event"
)

func newCacheTestController(t *testing.T) (*PostsController, *controller.CheckHttpCacheComponent) {
	t.Helper()
	hr := httptest.NewRequest(http.MethodGet, "/", nil)
	hr.Header.Set("If-Modified-Since", "2012-01-01 00:00:00")
	hr.Header.Set("If-None-Match", "*")
	req := cakehttp.NewServerRequest(hr)
	c := &PostsController{}
	if err := controller.InitController(c, req, "Posts"); err != nil {
		t.Fatal(err)
	}
	comp, err := controller.NewCheckHttpCacheComponent(c.Components(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, comp
}

// Ports: Controller/Component/CheckHttpCacheComponentTest::testBeforeRenderSuccess
// When the response Etag matches If-None-Match, CheckHttpCache turns the response into 304 Not Modified and stops rendering.
func TestCheckHttpCacheBeforeRenderSuccess(t *testing.T) {
	c, comp := newCacheTestController(t)
	c.Response().Header().Set("Etag", `W/"something"`)

	e := event.New("Controller.beforeRender", c, nil)
	if err := comp.BeforeRender(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if !e.IsStopped() {
		t.Error("expected beforeRender event to be stopped")
	}
	if got := c.Response().StatusCode(); got != http.StatusNotModified {
		t.Errorf("status = %d, want 304", got)
	}
}

// Ports: Controller/Component/CheckHttpCacheComponentTest::testBeforeRenderNoOp
// Without Etag or Last-Modified headers on the response, CheckHttpCache leaves rendering and the 200 status untouched.
func TestCheckHttpCacheBeforeRenderNoOp(t *testing.T) {
	c, comp := newCacheTestController(t)

	e := event.New("Controller.beforeRender", c, nil)
	if err := comp.BeforeRender(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if e.IsStopped() {
		t.Error("expected beforeRender event not to be stopped")
	}
	if got := c.Response().StatusCode(); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
}
