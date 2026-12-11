package authentication_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/view"
)

func identityData() map[string]any {
	return map[string]any{"id": 1, "username": "cakephp", "profile": map[string]any{"first_name": "cake"}}
}

// Ports: Authentication/View/Helper/IdentityHelperTest::testWithIdentity
// Templates read the logged-in user's fields, nested ones by dotted path,
// and compare the id strictly.
func TestIdentityHelperWithIdentity(t *testing.T) {
	identity := authentication.NewIdentity(identityData(), authentication.IdentityConfig{})
	req := request("GET", "/", nil).WithAttribute("identity", identity)
	h := authentication.NewIdentityHelper(view.NewBuilder().Build(nil, req), authentication.IdentityHelperConfig{})
	if h.Get("id") != 1 || h.Get("profile.first_name") != "cake" {
		t.Errorf("Get: id %v, profile.first_name %v", h.Get("id"), h.Get("profile.first_name"))
	}
	if !reflect.DeepEqual(h.Get(), identity.OriginalData()) {
		t.Errorf("Get() = %v", h.Get())
	}
	if !h.IsLoggedIn() || h.ID() != 1 {
		t.Errorf("IsLoggedIn %v, ID %v", h.IsLoggedIn(), h.ID())
	}
	if !h.Is(1) || h.Is(2) || h.Is("1") || !h.Is("cakephp", "username") {
		t.Error("Is compared ids wrongly")
	}
}

// Ports: Authentication/View/Helper/IdentityHelperTest::testIdentityWithCustomAttribute
// An application that keeps the identity under another attribute
// configures the helper with it.
func TestIdentityHelperCustomAttribute(t *testing.T) {
	identity := authentication.NewIdentity(identityData(), authentication.IdentityConfig{})
	req := request("GET", "/", nil).WithAttribute("customIdentity", identity)
	h := authentication.NewIdentityHelper(view.NewBuilder().Build(nil, req), authentication.IdentityHelperConfig{IdentityAttribute: "customIdentity"})
	if !reflect.DeepEqual(h.Get(), identity.OriginalData()) {
		t.Errorf("Get() = %v", h.Get())
	}
}

// Ports: Authentication/View/Helper/IdentityHelperTest::testWithOutIdentity
// With nobody logged in every read is nil and nothing matches, which is
// what a layout's "logged out" branch relies on.
func TestIdentityHelperWithoutIdentity(t *testing.T) {
	for _, v := range []*view.View{
		view.NewBuilder().Build(nil, request("GET", "/", nil)),
		view.NewBuilder().Build(nil, nil),
	} {
		h := authentication.NewIdentityHelper(v, authentication.IdentityHelperConfig{})
		if h.Get("id") != nil || h.Get("profile.first_name") != nil || h.Get() != nil {
			t.Error("Get without identity is not nil")
		}
		if h.IsLoggedIn() || h.ID() != nil || h.Is(1) {
			t.Error("helper reports an identity that is not there")
		}
	}
}
