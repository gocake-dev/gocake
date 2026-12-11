package authorization_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

type customMutableIdentity struct {
	*authorization.IdentityDecorator
	attached *authorization.AuthorizationService
}

func (c *customMutableIdentity) SetService(s *authorization.AuthorizationService) {
	c.attached = s
}

type testContainerApp struct {
	container *core.Container
	resolver  authorization.Resolver
}

func (a *testContainerApp) Container() *core.Container { return a.container }
func (a *testContainerApp) AuthorizationService(*cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
	return authorization.NewAuthorizationService(a.resolver), nil
}

// Ports: Authorization/Middleware/AuthorizationMiddlewareTest::testInvokeService, Authorization/Middleware/AuthorizationMiddlewareTest::testInvokeAuthorizationRequiredError, Authorization/Middleware/AuthorizationMiddlewareTest::testInvokeApp
// Verifies AuthorizationMiddleware attaches the service from a direct service or provider and enforces requireAuthorizationCheck.
func TestAuthorizationMiddlewareServiceAndCheck(t *testing.T) {
	t.Run("invokeService", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
		})
		called := false
		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			called = true
			gotSvc, _ := req.Attribute(authorization.ServiceAttribute)
			if gotSvc != svc {
				t.Fatalf("service attribute = %v, want %p", gotSvc, svc)
			}
			if gotID, ok := req.Attribute(authorization.DefaultIdentityAttribute); ok && gotID != nil {
				t.Fatalf("identity attribute = %v, want nil/absent", gotID)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil || !called {
			t.Fatalf("Process = (called=%v, err=%v), want (true, nil)", called, err)
		}
	})

	t.Run("authorizationRequiredError", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc)
		req := newTestRequest(http.MethodGet, "/articles").WithAttribute("identity", newTestIdentity(map[string]any{"id": 1}))
		_, err := mw.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return cakehttp.NewResponse(), nil
		}))
		var reqErr *authorization.AuthorizationRequiredError
		if !errors.As(err, &reqErr) || reqErr.URL != "/articles" {
			t.Fatalf("err = %v, want *AuthorizationRequiredError{URL:/articles}", err)
		}
	})

	t.Run("invokeAppProvider", func(t *testing.T) {
		providerCalls := 0
		var created *authorization.AuthorizationService
		provider := authorization.ServiceProviderFunc(func(*cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
			providerCalls++
			created = authorization.NewAuthorizationService(authorization.NewMapResolver())
			return created, nil
		})
		mw := authorization.NewAuthorizationMiddleware(provider, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
		})
		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			gotSvc, _ := req.Attribute(authorization.ServiceAttribute)
			if gotSvc != created {
				t.Fatalf("service = %v, want %p", gotSvc, created)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil || providerCalls != 1 {
			t.Fatalf("err=%v, providerCalls=%d, want (nil, 1)", err, providerCalls)
		}
	})
}

// Ports: Authorization/Middleware/AuthorizationMiddlewareTest::testInvokeServiceWithIdentity, Authorization/Middleware/AuthorizationMiddlewareTest::testIdentityInstance, Authorization/Middleware/AuthorizationMiddlewareTest::testCustomIdentity, Authorization/Middleware/AuthorizationMiddlewareTest::testCustomIdentityDecorator, Authorization/Middleware/AuthorizationMiddlewareTest::testInvalidIdentity
// Verifies default identity wrapping, preserving existing authorization.Identity instances, custom decorators, and rejecting invalid identities.
func TestAuthorizationMiddlewareIdentityHandling(t *testing.T) {
	t.Run("wrapsAuthIdentity", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{SkipAuthorizationCheck: true})
		req := newTestRequest(http.MethodGet, "/").WithAttribute("identity", newTestIdentity(map[string]any{"id": 1}))

		_, err := mw.Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := req.Attribute("identity")
			authzID, ok := raw.(authorization.Identity)
			if !ok {
				t.Fatalf("identity = %T, want authorization.Identity", raw)
			}
			authnID, ok := raw.(authentication.Identity)
			if !ok || authnID.Identifier() != 1 || authzID.Identifier() != 1 {
				t.Fatalf("identity identifier = %v, want 1", authzID.Identifier())
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("preservesExistingIdentityInstance", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		existing := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{SkipAuthorizationCheck: true})
		req := newTestRequest(http.MethodGet, "/").WithAttribute("identity", existing)

		_, err := mw.Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := req.Attribute("identity")
			if raw != existing {
				t.Fatalf("identity = %p, want exact existing instance %p", raw, existing)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("customAttributeAndDecorator", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			IdentityAttribute:      "user",
			SkipAuthorizationCheck: true,
			IdentityDecorator: func(s *authorization.AuthorizationService, raw any) (any, error) {
				return authorization.NewIdentityDecorator(s, newTestIdentity(raw)), nil
			},
		})
		req := newTestRequest(http.MethodGet, "/").WithAttribute("user", map[string]any{"id": 1})

		_, err := mw.Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := req.Attribute("user")
			id, ok := raw.(authorization.Identity)
			if !ok || id.Get("id") != 1 {
				t.Fatalf("user attribute = %#v, want Identity with id=1", raw)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("customDecoratorCalledEvenOnIdentityInstance", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		custom := &customMutableIdentity{
			IdentityDecorator: authorization.NewIdentityDecorator(nil, newTestIdentity(map[string]any{"id": 1})),
		}
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
			IdentityDecorator: func(s *authorization.AuthorizationService, raw any) (any, error) {
				c := raw.(*customMutableIdentity)
				c.SetService(s)
				return c, nil
			},
		})
		req := newTestRequest(http.MethodGet, "/").WithAttribute("identity", custom)

		_, err := mw.Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := req.Attribute("identity")
			got, ok := raw.(*customMutableIdentity)
			if !ok || got != custom || got.attached != svc {
				t.Fatalf("custom identity not updated by decorator: got=%#v", raw)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("invalidIdentityFromDecorator", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
			IdentityDecorator: func(*authorization.AuthorizationService, any) (any, error) {
				return struct{}{}, nil
			},
		})
		req := newTestRequest(http.MethodGet, "/").WithAttribute("identity", map[string]any{"id": 1})
		_, err := mw.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			t.Fatal("next handler should not run on invalid identity")
			return nil, nil
		}))
		if !errors.Is(err, authorization.ErrInvalidIdentity) {
			t.Fatalf("err = %v, want ErrInvalidIdentity", err)
		}
	})
}

// Ports: Authorization/Middleware/AuthorizationMiddlewareTest::testUnauthorizedHandler, Authorization/Middleware/AuthorizationMiddlewareTest::testUnauthorizedHandlerSuppress, Authorization/Middleware/AuthorizationMiddlewareTest::testUnauthorizedHandlerRequireAuthz
// Ensures AuthorizationMiddleware routes authorization errors through UnauthorizedHandler without triggering AuthorizationRequiredError afterwards.
func TestAuthorizationMiddlewareUnauthorizedHandlers(t *testing.T) {
	t.Run("defaultExceptionHandler", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{SkipAuthorizationCheck: true})
		want := &authorization.Error{Message: "denied"}
		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, want
		}))
		if !errors.Is(err, want) {
			t.Fatalf("err = %v, want %v", err, want)
		}
	})

	t.Run("suppressHandler", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
			UnauthorizedHandler:    suppressHandler{},
		})
		resp, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, &authorization.Error{Message: "denied"}
		}))
		if err != nil || resp == nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("got (%v, %v), want 200 response", resp, err)
		}
	})

	t.Run("suppressWithRequireAuthz", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: false,
			UnauthorizedHandler:    suppressHandler{},
		})
		resp, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, &authorization.Error{Message: "denied"}
		}))
		if err != nil || resp == nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("got (%v, %v), want 200 response without AuthorizationRequiredError", resp, err)
		}
	})
}

// Ports: Authorization/Middleware/AuthorizationMiddlewareTest::testMiddlewareInjectsServiceIntoDIC, Authorization/Middleware/AuthorizationMiddlewareTest::testMiddlewareInjectsServiceIntoDICViaCustomContainerInstance
// Verifies AuthorizationMiddleware injects the per-request AuthorizationService into either the provider's container or a custom container.
func TestAuthorizationMiddlewareInjectsServiceIntoDIC(t *testing.T) {
	ctx := context.Background()

	t.Run("viaProviderContainer", func(t *testing.T) {
		c := core.NewContainer(core.NewConfigure())
		app := &testContainerApp{container: c, resolver: authorization.NewMapResolver()}
		mw := authorization.NewAuthorizationMiddleware(app, authorization.MiddlewareConfig{SkipAuthorizationCheck: true})

		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := core.Service[*authorization.AuthorizationService](ctx, c, authorization.ServiceContainerID)
		if err != nil || got == nil {
			t.Fatalf("container.Get = (%v, %v), want *AuthorizationService", got, err)
		}
	})

	t.Run("viaCustomContainerConfig", func(t *testing.T) {
		c := core.NewContainer(core.NewConfigure())
		svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
		provider := authorization.ServiceProviderFunc(func(*cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
			return svc, nil
		})
		mw := authorization.NewAuthorizationMiddleware(provider, authorization.MiddlewareConfig{
			SkipAuthorizationCheck: true,
			Container:              c,
		})

		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := core.Service[*authorization.AuthorizationService](ctx, c, authorization.ServiceContainerID)
		if err != nil || got != svc {
			t.Fatalf("container.Get = (%p, %v), want %p", got, err, svc)
		}
	})
}

func TestAuthorizationMiddlewarePreventsServiceReuse(t *testing.T) {
	svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
	mw := authorization.NewAuthorizationMiddleware(svc, authorization.MiddlewareConfig{SkipAuthorizationCheck: true})
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	if _, err := mw.Process(newTestRequest(http.MethodGet, "/one"), okHandler); err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	if _, err := mw.Process(newTestRequest(http.MethodGet, "/two"), okHandler); !errors.Is(err, authorization.ErrServiceReused) {
		t.Fatalf("second request err = %v, want ErrServiceReused", err)
	}
}

// Ports: Authorization/Middleware/RequestAuthorizationMiddlewareTest::testRuntimeExceptionWhenServiceIsMissing, Authorization/Middleware/RequestAuthorizationMiddlewareTest::testInvokeService, Authorization/Middleware/RequestAuthorizationMiddlewareTest::testInvokeServiceWithResult, Authorization/Middleware/RequestAuthorizationMiddlewareTest::testUnauthorizedHandlerSuppress, Authorization/Middleware/RequestAuthorizationMiddlewareTest::testPolicyExceptionRoutedThroughUnauthorizedHandler
// Verifies RequestAuthorizationMiddleware requires the service attribute, evaluates RequestPolicy/custom methods, preserves denial results, and routes policy errors through UnauthorizedHandler.
func TestRequestAuthorizationMiddleware(t *testing.T) {
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})

	t.Run("missingService", func(t *testing.T) {
		mw := authorization.NewRequestAuthorizationMiddleware()
		_, err := mw.Process(newTestRequest(http.MethodGet, "/"), okHandler)
		if !errors.Is(err, authorization.ErrMissingService) {
			t.Fatalf("err = %v, want ErrMissingService", err)
		}
	})

	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[cakehttp.ServerRequest](), &requestTestPolicy{}); err != nil {
		t.Fatal(err)
	}
	newReqWithService := func(action string) *cakehttp.ServerRequest {
		svc := authorization.NewAuthorizationService(resolver)
		return newTestRequest(http.MethodGet, "/articles/"+action).
			WithAttribute(routing.ParamsAttribute, &routing.Params{Controller: "Articles", Action: action}).
			WithAttribute(authorization.ServiceAttribute, svc)
	}

	t.Run("invokeServiceDefaultAccess", func(t *testing.T) {
		reqMw := authorization.NewRequestAuthorizationMiddleware()
		// Run through AuthorizationMiddleware first for Articles/index.
		authMw := authorization.NewAuthorizationMiddleware(
			authorization.NewAuthorizationService(resolver),
			authorization.MiddlewareConfig{SkipAuthorizationCheck: true},
		)
		req := newTestRequest(http.MethodGet, "/articles/index").
			WithAttribute(routing.ParamsAttribute, &routing.Params{Controller: "Articles", Action: "index"})
		resp, err := authMw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return reqMw.Process(r, okHandler)
		}))
		if err != nil || resp == nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("Articles/index = (%v, %v), want 200", resp, err)
		}

		// Denied for Articles/add.
		_, err = reqMw.Process(newReqWithService("add"), okHandler)
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) || forbidden.StatusCode() != http.StatusForbidden {
			t.Fatalf("Articles/add err = %v, want *ForbiddenError", err)
		}
	})

	t.Run("invokeServiceWithResult", func(t *testing.T) {
		reqMw := authorization.NewRequestAuthorizationMiddleware(authorization.RequestMiddlewareConfig{
			Method: "enter",
		})
		resp, err := reqMw.Process(newReqWithService("index"), okHandler)
		if err != nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("index = (%v, %v), want 200", resp, err)
		}

		_, err = reqMw.Process(newReqWithService("add"), okHandler)
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) {
			t.Fatalf("add err = %v, want *ForbiddenError", err)
		}
		if forbidden.Result.Reason() != "wrong action" || forbidden.Result.Status() {
			t.Fatalf("forbidden.Result = (%v, %q), want (false, wrong action)", forbidden.Result.Status(), forbidden.Result.Reason())
		}
	})

	t.Run("unauthorizedHandlerSuppress", func(t *testing.T) {
		reqMw := authorization.NewRequestAuthorizationMiddleware(authorization.RequestMiddlewareConfig{
			UnauthorizedHandler: suppressHandler{},
		})
		resp, err := reqMw.Process(newReqWithService("add"), okHandler)
		if err != nil || resp == nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("got (%v, %v), want 200", resp, err)
		}
	})

	t.Run("policyExceptionRoutedThroughUnauthorizedHandler", func(t *testing.T) {
		reqMw := authorization.NewRequestAuthorizationMiddleware(authorization.RequestMiddlewareConfig{
			Method:              "doesNotExist",
			UnauthorizedHandler: suppressHandler{},
		})
		resp, err := reqMw.Process(newReqWithService("index"), okHandler)
		if err != nil || resp == nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("got (%v, %v), want 200 (MissingMethodError suppressed)", resp, err)
		}
	})
}
