package routing_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

type mountedApp struct {
	routes *routing.RouteCollection
}

func (a *mountedApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(routing.NewRoutingMiddleware(a.routes))
}

func (a *mountedApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	params, ok := routing.RequestParams(req)
	if !ok {
		return nil, cakehttp.NewNotFoundError("no route")
	}
	link, err := routing.URLFor(req, routing.URLArray{Controller: "Articles", Action: "view", Pass: []string{"hello"}})
	if err != nil {
		return nil, err
	}
	resp := cakehttp.NewResponse()
	resp.Header().Set("X-Controller", params.Controller)
	resp.Header().Set("X-Action", params.Action)
	resp.Header().Set("X-Link", link)
	if wr, ok := req.Attribute("webroot"); ok {
		if s, ok := wr.(string); ok {
			resp.Header().Set("X-Webroot", s)
		}
	}
	return resp, nil
}

// Serving an application with ServerConfig.BasePath strips the mount prefix
// before routing, sets routing.BaseAttribute and webroot, prefixes URLFor
// output and redirect route Locations with the mount path, and rejects
// paths outside the prefix with 404.
func TestServerBasePathMount(t *testing.T) {
	collection := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(collection, "/", nil)
	b.Connect("/", map[string]string{"controller": "Pages", "action": "home"}, routing.RouteOptions{})
	b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
	b.Connect("/articles/{slug}", map[string]string{"controller": "Articles", "action": "view"}, routing.RouteOptions{Pass: []string{"slug"}})
	b.Redirect("/old", routing.URLArray{Controller: "Articles", Action: "index"}, routing.RouteOptions{Status: http.StatusMovedPermanently})

	srv := cakehttp.NewServer(&mountedApp{routes: collection}, cakehttp.ServerConfig{BasePath: "/shop"}, nil)

	t.Run("mounted route and URLFor", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop/articles", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("X-Controller"); got != "Articles" {
			t.Errorf("controller = %q, want Articles", got)
		}
		if got := rec.Header().Get("X-Action"); got != "index" {
			t.Errorf("action = %q, want index", got)
		}
		if got := rec.Header().Get("X-Link"); got != "/shop/articles/hello" {
			t.Errorf("URLFor = %q, want /shop/articles/hello", got)
		}
		if got := rec.Header().Get("X-Webroot"); got != "/shop/" {
			t.Errorf("webroot = %q, want /shop/", got)
		}
	})

	t.Run("mount root matches /", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop", nil))
		if rec.Code != http.StatusOK || rec.Header().Get("X-Controller") != "Pages" {
			t.Errorf("GET /shop -> %d, controller=%q", rec.Code, rec.Header().Get("X-Controller"))
		}
	})

	t.Run("redirect route keeps mount prefix", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop/old", nil))
		if rec.Code != http.StatusMovedPermanently {
			t.Fatalf("status = %d, want 301", rec.Code)
		}
		if got := rec.Header().Get("Location"); got != "/shop/articles" {
			t.Errorf("Location = %q, want /shop/articles", got)
		}
	})

	t.Run("path outside mount prefix is 404", func(t *testing.T) {
		for _, path := range []string{"/articles", "/shopping/articles"} {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("GET %s -> %d, want 404", path, rec.Code)
			}
		}
	})
}
