package routing

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

type headerRedirectRoute struct{ *Route }

func (r headerRedirectRoute) Parse(path, method string) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if err != nil || p == nil {
		return p, err
	}
	return nil, &RedirectError{Location: "http://localhost/pages", Status: http.StatusMovedPermanently, Headers: http.Header{"Redirect-Exception": {"yes"}}}
}

// Redirects terminate dispatch with the mounted destination and preserve headers supplied by custom routes.
// Ports: Routing/Middleware/RoutingMiddlewareTest::testRedirectResponse, Routing/Middleware/RoutingMiddlewareTest::testRedirectResponseWithHeaders
func TestRoutingMiddlewareRedirects(t *testing.T) {
	setFullBase(t, "http://localhost")
	for _, tc := range []struct {
		name, base, location, header string
	}{
		{"mounted", "/subdir", "http://localhost/subdir/pages", ""},
		{"custom headers", "", "http://localhost/pages", "yes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, b := newBuilder("/", nil)
			if tc.header != "" {
				b.ConnectInstance(headerRedirectRoute{mustRoute(t, "/testpath", named("controller", "Articles", "action", "index"), RouteOptions{})})
			} else {
				b.Redirect("/testpath", "/pages", RouteOptions{})
			}
			resp, err := NewRoutingMiddleware(c).Process(routerRequest("/testpath", tc.base, nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
				t.Fatal("redirect reached the handler")
				return nil, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode() != http.StatusMovedPermanently || resp.Header().Get("Location") != tc.location || resp.Header().Get("Redirect-Exception") != tc.header {
				t.Errorf("redirect = %d %v", resp.StatusCode(), resp.Header())
			}
		})
	}
}

func checkArticleParams(t *testing.T, req *cakehttp.ServerRequest, path string) *Params {
	t.Helper()
	p, ok := RequestParams(req)
	if !ok || p.Route == nil {
		t.Fatalf("no matched route for %s", path)
	}
	want := &Params{Controller: "Articles", Action: "index", Pass: []string{}, MatchedRoute: path, Route: p.Route}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("route parameters for %s = %+v, want %+v", path, p, want)
	}
	return p
}

// A POST form overriding its method reaches the PATCH route and its handler sees the same method.
// Ports: Routing/Middleware/RoutingMiddlewareTest::testFakedRequestMethodParsed
func TestRoutingMiddlewareFormMethod(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Method(http.MethodPatch, "/articles-patch", "Articles::index", RouteOptions{})
	raw := httptest.NewRequest(http.MethodPost, "/articles-patch", strings.NewReader("_method=PATCH"))
	raw.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req, err := cakehttp.ReadServerRequest(raw, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	handled := cakehttp.NewResponse()
	resp, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		p := checkArticleParams(t, req, "/articles-patch")
		if req.Method() != http.MethodPatch || !slices.Equal(p.Route.Methods(), []string{http.MethodPatch}) {
			t.Errorf("method = %s, route methods = %v", req.Method(), p.Route.Methods())
		}
		return handled, nil
	}))
	if err != nil || resp != handled {
		t.Fatalf("dispatch = %v, %v", resp, err)
	}
}

type routeHook func(*RouteBuilder)

func (hook routeHook) Routes(b *RouteBuilder) { hook(b) }

type appWithPlugins struct {
	routeHook
	plugins *core.PluginCollection
}

func (app appWithPlugins) Plugins() *core.PluginCollection { return app.plugins }

type pluginWithRouteHook struct {
	*core.BasePlugin
	routeHook
}

// Application and plugin hooks publish their routes in registration order for incoming requests.
// Ports: Routing/Middleware/RoutingMiddlewareTest::testRoutesHookInvokedOnApp, Routing/Middleware/RoutingMiddlewareTest::testRoutesHookCallsPluginHook
func TestRoutingMiddlewareLoadsRouteHooks(t *testing.T) {
	connect := routeHook(func(b *RouteBuilder) {
		b.Scope("/app", nil, func(b *RouteBuilder) { b.ConnectPath("/articles", "Articles::index", RouteOptions{}) })
	})
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(pluginWithRouteHook{core.NewBasePlugin(core.PluginOptions{Name: "Articles"}), connect}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		app       RoutingApplication
		templates []string
	}{
		{"application", connect, []string{"/app/articles"}},
		{"plugin", appWithPlugins{func(b *RouteBuilder) { b.ConnectPath("/status", "Status::index", RouteOptions{}) }, plugins}, []string{"/status", "/app/articles"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			middleware := NewRoutingMiddleware(LoadRoutes(nil, tc.app))
			handled := cakehttp.NewResponse()
			resp, err := middleware.Process(routerRequest("/app/articles", "", nil), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
				checkArticleParams(t, req, "/app/articles")
				value, _ := req.Attribute(RoutesAttribute)
				routes := value.(*RouteCollection).Routes()
				var templates []string
				for _, route := range routes {
					templates = append(templates, route.Template())
				}
				if !slices.Equal(templates, tc.templates) {
					t.Errorf("registered routes = %v, want %v", templates, tc.templates)
				}
				return handled, nil
			}))
			if err != nil || resp != handled {
				t.Fatalf("dispatch = %v, %v", resp, err)
			}
		})
	}
}

type appWithContainer struct {
	routeHook
	container *core.Container
}

func (app appWithContainer) GetContainer() *core.Container { return app.container }

// A route without scoped middleware passes through the handler's response with or without an application container.
// Ports: Routing/Middleware/RoutingMiddlewareTest::testAppWithContainerApplicationInterface, Routing/Middleware/RoutingMiddlewareTest::testAppWithoutContainerApplicationInterface
func TestRoutingMiddlewareOptionalContainer(t *testing.T) {
	hook := routeHook(func(b *RouteBuilder) { b.ConnectPath("/testpath", "Articles::index", RouteOptions{}) })
	for _, tc := range []struct {
		name string
		app  RoutingApplication
	}{
		{"without container", hook},
		{"with container", appWithContainer{hook, core.NewContainer(core.NewConfigure())}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handled := cakehttp.NewResponse()
			resp, err := NewRoutingMiddleware(LoadRoutes(nil, tc.app)).Process(routerRequest("/testpath", "", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
				return handled, nil
			}))
			if err != nil || resp != handled || resp.StatusCode() != http.StatusOK {
				t.Fatalf("dispatch = %v, %v", resp, err)
			}
		})
	}
}
