package authz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
)

func TestAuthorizationSample(t *testing.T) {
	mw, err := NewAuthzMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	owner := authentication.NewIdentity(map[string]any{"id": 7}, authentication.IdentityConfig{})
	other := authentication.NewIdentity(map[string]any{"id": 9}, authentication.IdentityConfig{})
	doc := &Document{ID: 1, OwnerID: 7, Title: "Spec"}

	check := func(id authentication.Identity) (bool, string) {
		req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/docs/1", nil)).
			WithAttribute("identity", id)
		var allowed bool
		var reason string
		_, err := mw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := r.Attribute("identity")
			dec := raw.(authorization.Identity)
			res, err := dec.CanResult(context.Background(), "edit", doc)
			if err != nil {
				return nil, err
			}
			allowed, reason = res.Status(), res.Reason()
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("Process: %v", err)
		}
		return allowed, reason
	}

	if ok, _ := check(owner); !ok {
		t.Error("expected owner to be allowed")
	}
	if ok, reason := check(other); ok || reason != "only the owner may edit" {
		t.Errorf("other = (%v, %q), want (false, only the owner may edit)", ok, reason)
	}
}
