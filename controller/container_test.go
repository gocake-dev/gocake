package controller_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

type pricingService interface {
	Quote(cents int) int
}

type basePricing struct{}

func (basePricing) Quote(cents int) int { return cents }

type discountPricing struct{ inner pricingService }

func (d discountPricing) Quote(cents int) int { return d.inner.Quote(cents) - 100 }

type quotesController struct {
	controller.BaseController
	gotCents int
}

func (c *quotesController) Index(ctx context.Context) error {
	svc, err := core.Service[pricingService](ctx, c.Container(), "pricing")
	if err != nil {
		return err
	}
	c.gotCents = svc.Quote(1000)
	c.DisableAutoRender()
	c.Response().SetBody("ok")
	return nil
}

func TestBaseControllerContainerAccess(t *testing.T) {
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Connect("/quotes", map[string]string{"controller": "Quotes", "action": "index"}, routing.RouteOptions{})

	var captured *quotesController
	factory := controller.NewFactory().Register("Quotes", func() controller.Controller {
		captured = &quotesController{}
		return captured
	})

	app := cakehttp.NewBaseApplication("", nil, factory)
	app.SetServicesHook(func(c *core.Container) {
		core.ProvideShared[pricingService](c, "pricing", func(context.Context, *core.Container) (pricingService, error) {
			return basePricing{}, nil
		})
		if err := core.Decorate[pricingService](context.Background(), c, "pricing", func(_ context.Context, _ *core.Container, inner pricingService) (pricingService, error) {
			return discountPricing{inner: inner}, nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	app.SetMiddlewareHook(func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
		return q.Add(routing.NewRoutingMiddleware(routes))
	})

	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/quotes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if captured == nil || captured.gotCents != 900 {
		t.Fatalf("captured = %+v, want gotCents=900", captured)
	}

	// Explicit SetContainer overrides request lookup for direct unit tests.
	direct := &quotesController{}
	manual := core.NewContainer(nil)
	direct.SetContainer(manual)
	if direct.Container() != manual {
		t.Fatalf("SetContainer did not bind container")
	}
}
