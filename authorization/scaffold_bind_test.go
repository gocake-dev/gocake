package authorization_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

type bindItem struct {
	orm.Entity
	ID      int
	OwnerID int
}

type bindCtrl struct {
	controller.BaseController
}

func TestBindScaffoldAndCheckActionScope(t *testing.T) {
	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{
		"sales": {"items.index": "own", "items.add": "all", "items.convert": "own"},
	})
	tbl := orm.NewTable[bindItem](orm.TableConfig{Alias: "Items", Table: "items"})
	s := scaffold.NewAPI(tbl)
	var prevCalled bool
	s.BeforeMarshal = func(_ context.Context, _ controller.Controller, _ string, _ map[string]any) error {
		prevCalled = true
		return nil
	}
	authorization.BindScaffold(s, policy, "items", "owner_id")

	ident := authentication.NewIdentity(map[string]any{"id": 42, "role": "sales"}, authentication.IdentityConfig{})
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/items", nil)).WithAttribute("identity", ident)
	ctrl := &bindCtrl{}
	ctrl.SetRequest(req)

	data := map[string]any{"owner_id": 999}
	if err := s.BeforeMarshal(context.Background(), ctrl, "add", data); err != nil {
		t.Fatalf("BeforeMarshal: %v", err)
	}
	if !prevCalled {
		t.Fatal("existing BeforeMarshal hook was not preserved")
	}
	if data["owner_id"] != 42 {
		t.Fatalf("owner_id = %v, want 42", data["owner_id"])
	}

	scope, gotIdent, err := authorization.CheckActionScope(context.Background(), req, policy, "items.convert")
	if err != nil || scope != "own" || gotIdent == nil {
		t.Fatalf("CheckActionScope = (%q, %v, %v), want (own, ident, nil)", scope, gotIdent, err)
	}
	if _, _, err := authorization.CheckActionScope(context.Background(), req, policy, "items.delete"); err == nil {
		t.Fatal("expected ForbiddenError for missing permission")
	}
	unauthReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/items/1/convert", nil))
	if _, _, err := authorization.CheckActionScope(context.Background(), unauthReq, policy, "items.convert"); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Fatalf("unauth CheckActionScope err = %v, want ErrUnauthenticated", err)
	}

	// RequireAction middleware attaches scope and owner *int onto the request.
	mw := authorization.RequireAction(policy, "items.convert")
	var gotOwner *int
	var gotScope string
	_, err = mw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		gotScope = authorization.RequestScope(r)
		gotOwner = authorization.RequestOwnerInt(r)
		return cakehttp.NewResponse(), nil
	}))
	if err != nil || gotScope != "own" || gotOwner == nil || *gotOwner != 42 {
		t.Fatalf("RequireAction = (%v, %q, %v), want (nil, own, 42)", err, gotScope, gotOwner)
	}
	if _, err := authorization.RequireAction(policy, "items.delete").Process(req, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})); err == nil {
		t.Fatal("expected ForbiddenError from RequireAction for denied permission")
	}
}
