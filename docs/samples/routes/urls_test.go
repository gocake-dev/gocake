package routes

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

func TestArticleURL(t *testing.T) {
	collection := routing.NewRouteCollection()
	ArticleRoutes(routing.NewRouteBuilder(collection, "/", nil))
	got, err := ArticleURL(collection, &Article{CategoryID: 3, Slug: "spring-sale"})
	if err != nil || got != "/articles/3/spring-sale" {
		t.Errorf("ArticleURL = %q, %v", got, err)
	}
	p, err := collection.Parse("/articles/3/spring-sale", "GET", nil)
	if err != nil || p.Controller != "Articles" || p.Named["slug"] != "spring-sale" {
		t.Errorf("Parse = %+v, %v", p, err)
	}
}

func TestStylesheetURL(t *testing.T) {
	webroot := fstest.MapFS{"css/shop.css": {ModTime: time.Unix(1700000000, 0)}}
	if got := StylesheetURL(webroot, "shop"); got != "/css/shop.css?1700000000" {
		t.Errorf("StylesheetURL = %q", got)
	}
}

func TestLocalisedLinks(t *testing.T) {
	collection := routing.NewRouteCollection()
	LocalisedRoutes(collection)
	builder := routing.NewRouteBuilder(collection, "/", nil)
	builder.Connect("/", map[string]string{"controller": "Home", "action": "index"}, routing.RouteOptions{})
	contact := routing.URLArray{Controller: "Pages", Action: "display", Named: map[string]string{"page": "contact"}}
	for target, want := range map[string]string{"/fr/pages/about": "/fr/pages/contact", "/": "/en/pages/contact"} {
		var got string
		var urlErr error
		if _, err := serve(t, collection, "GET", target, func(req *cakehttp.ServerRequest) {
			got, urlErr = routing.URLFor(req, contact)
		}); err != nil || urlErr != nil || got != want {
			t.Errorf("link from %s = %q, %v, %v; want %q", target, got, err, urlErr, want)
		}
	}
}

func TestStoreRoutes(t *testing.T) {
	collection := routing.NewRouteCollection()
	StoreRoutes(routing.NewRouteBuilder(collection, "/", nil))
	if p := params(t, collection, "GET", "http://acme.stores.example.com/"); p.Controller != "Stores" {
		t.Errorf("store host = %+v", p)
	}
	_, err := serve(t, collection, "GET", "http://www.example.com/", nil)
	var missing *routing.MissingRouteError
	if !errors.As(err, &missing) {
		t.Errorf("other host = %v", err)
	}
}

type sampleMountedApp struct{ routes *routing.RouteCollection }

func (a *sampleMountedApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(routing.NewRoutingMiddleware(a.routes))
}

func (a *sampleMountedApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	u, err := routing.URLFor(req, routing.URLArray{Controller: "Articles", Action: "index"})
	if err != nil {
		return nil, err
	}
	resp := cakehttp.NewResponse()
	resp.Header().Set("X-URL", u)
	return resp, nil
}

func TestMountedServer(t *testing.T) {
	collection := routing.NewRouteCollection()
	routing.NewRouteBuilder(collection, "/", nil).Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
	srv := MountedServer(&sampleMountedApp{routes: collection}, "/shop")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop/articles", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-URL") != "/shop/articles" {
		t.Errorf("status=%d X-URL=%q", rec.Code, rec.Header().Get("X-URL"))
	}
}
