package authentication_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
)

// actionRequest is a routed request for the view action that went through
// the authentication middleware with nobody logged in.
func actionRequest(action string) *cakehttp.ServerRequest {
	return request("GET", "/", nil).
		WithAttribute(routing.ParamsAttribute, &routing.Params{Action: action}).
		WithAttribute(authentication.ServiceAttribute, newService(authentication.ServiceConfig{})).
		WithAttribute("identity", nil)
}

// controllerFor is a controller handling req.
func controllerFor(req *cakehttp.ServerRequest) *controller.BaseController {
	c := &controller.BaseController{}
	c.SetRequest(req)
	c.SetResponse(cakehttp.NewResponse())
	return c
}

func newComponent(t *testing.T, req *cakehttp.ServerRequest, config authentication.ComponentConfig) *authentication.Component {
	t.Helper()
	c, err := authentication.NewComponent(controllerFor(req), config)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActions
// A controller lists the actions anyone may see; adding keeps the list a
// set, in the order the actions were first given.
func TestComponentUnauthenticatedActions(t *testing.T) {
	c := newComponent(t, actionRequest("view"), authentication.ComponentConfig{})
	for _, step := range []struct {
		add     bool
		actions []string
		want    []string
	}{
		{false, []string{"view"}, []string{"view"}},
		{false, []string{"add", "delete"}, []string{"add", "delete"}},
		{true, []string{"index"}, []string{"add", "delete", "index"}},
		{true, []string{"index", "view"}, []string{"add", "delete", "index", "view"}},
	} {
		if step.add {
			c.AddUnauthenticatedActions(step.actions...)
		} else {
			c.AllowUnauthenticated(step.actions...)
		}
		if got := c.UnauthenticatedActions(); !slices.Equal(got, step.want) {
			t.Errorf("after %v: %v, want %v", step.actions, got, step.want)
		}
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActionsOk, Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActionsMismatchAction, Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActionsNoActionsFails, Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActionsDisabledOptions, Authentication/Controller/Component/AuthenticationComponentTest::testUnauthenticatedActionsDisabledOptionsCall
// Every action needs a logged-in user unless it is listed or the check is
// turned off; refusing is a 401 the middleware turns into a login redirect.
func TestComponentCheckIdentity(t *testing.T) {
	if err := newComponent(t, actionRequest("view"), authentication.ComponentConfig{}).AllowUnauthenticated("view").CheckIdentity(); err != nil {
		t.Errorf("listed action: %v", err)
	}
	for name, c := range map[string]*authentication.Component{
		"other actions listed": newComponent(t, actionRequest("view"), authentication.ComponentConfig{}).AllowUnauthenticated("index", "add"),
		"nothing listed":       newComponent(t, actionRequest("view"), authentication.ComponentConfig{}),
	} {
		err := c.CheckIdentity()
		if !errors.Is(err, authentication.ErrUnauthenticated) || cakehttp.ErrorStatus(err) != http.StatusUnauthorized {
			t.Errorf("%s: %v", name, err)
		}
	}
	off := newComponent(t, actionRequest("view"), authentication.ComponentConfig{SkipIdentityCheck: true}).AllowUnauthenticated("index", "add")
	if err := off.CheckIdentity(); err != nil {
		t.Errorf("SkipIdentityCheck: %v", err)
	}
	called := newComponent(t, actionRequest("view"), authentication.ComponentConfig{}).DisableIdentityCheck().AllowUnauthenticated("index", "add")
	if err := called.CheckIdentity(); err != nil {
		t.Errorf("DisableIdentityCheck: %v", err)
	}
	loggedIn := actionRequest("view").WithAttribute("identity", authentication.NewIdentity(map[string]any{"id": 1}, authentication.IdentityConfig{}))
	if err := newComponent(t, loggedIn, authentication.ComponentConfig{}).CheckIdentity(); err != nil {
		t.Errorf("logged in: %v", err)
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testCustomUnauthenticatedMessage
// The refusal can carry the application's own message and is still the
// unauthenticated error.
func TestComponentCustomUnauthenticatedMessage(t *testing.T) {
	c := newComponent(t, actionRequest("view"), authentication.ComponentConfig{UnauthenticatedMessage: "You shall not pass!"})
	err := c.AllowUnauthenticated("index", "add").CheckIdentity()
	var httpErr *cakehttp.HTTPError
	if !errors.Is(err, authentication.ErrUnauthenticated) || !errors.As(err, &httpErr) {
		t.Fatalf("err = %v", err)
	}
	if httpErr.Message != "You shall not pass!" || httpErr.Code != http.StatusUnauthorized || err.Error() != "You shall not pass!" {
		t.Errorf("err = %d %q", httpErr.Code, err)
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testGetAuthenticationServiceMissingServiceAttribute, Authentication/Controller/Component/AuthenticationComponentTest::testGetIdentityWithCustomAttribute
// Without the middleware there is no component; the identity is read from
// the attribute the component is configured with.
func TestComponentServiceAndIdentityAttribute(t *testing.T) {
	_, err := authentication.NewComponent(controllerFor(request("GET", "/", nil)), authentication.ComponentConfig{})
	if !errors.Is(err, authentication.ErrMissingService) {
		t.Errorf("no service: %v", err)
	}
	identity := authentication.NewIdentity(map[string]any{"username": "florian", "profession": "developer"}, authentication.IdentityConfig{})
	req := actionRequest("view").WithAttribute("customIdentity", identity)
	c := newComponent(t, req, authentication.ComponentConfig{IdentityAttribute: "customIdentity"})
	if id := c.Identity(); id == nil || id.Get("username") != "florian" {
		t.Errorf("identity = %v", id)
	}
	if err := c.CheckIdentity(); err != nil {
		t.Errorf("identity in the custom attribute: %v", err)
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testGetAuthenticationService, Authentication/Controller/Component/AuthenticationComponentTest::testGetAuthenticationServiceInvalidServiceObject
// The component hands out the very service the middleware put on the
// request, so an action can ask which authenticator succeeded; anything
// else in the attribute is no service at all.
func TestComponentService(t *testing.T) {
	service := newService(authentication.ServiceConfig{})
	req := actionRequest("view").WithAttribute(authentication.ServiceAttribute, service)
	if got := newComponent(t, req, authentication.ComponentConfig{}).Service(); got != service {
		t.Errorf("Service() = %p, want %p", got, service)
	}
	invalid := actionRequest("view").WithAttribute(authentication.ServiceAttribute, "not a service")
	if _, err := authentication.NewComponent(controllerFor(invalid), authentication.ComponentConfig{}); !errors.Is(err, authentication.ErrMissingService) {
		t.Errorf("invalid service: %v", err)
	}
}

// loggedIn is a routed request whose identity is florian, logged in
// through the session.
func loggedIn() (*cakehttp.ServerRequest, authentication.Identity) {
	data := map[string]any{"id": 1, "username": "florian", "profession": "developer", "profile": map[string]any{"first_name": "Florian"}}
	identity := authentication.NewIdentity(data, authentication.IdentityConfig{})
	req := actionRequest("index").WithAttribute("identity", identity)
	req.Session().Write("Auth", data)
	return req, identity
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testLogout
// Logging out drops the identity from the session (which renews its id,
// see TestSessionAuthenticatorPersistAndClear) and gives the controller the request without the identity, so the page
// rendered afterwards shows nobody logged in. (The Authentication.logout
// event waits for the Event package.)
func TestComponentLogout(t *testing.T) {
	req, _ := loggedIn()
	ctrl := controllerFor(req)
	c := mustComponent(t, ctrl, authentication.ComponentConfig{})
	if got, _ := c.IdentityData("username"); got != "florian" {
		t.Fatalf("username before logout = %v", got)
	}
	redirect, err := c.Logout()
	if err != nil || redirect != "" {
		t.Fatalf("Logout = %q, %v; want no redirect", redirect, err)
	}
	if v, _ := ctrl.Request().Attribute("identity"); v != nil {
		t.Errorf("identity after logout = %v", v)
	}
	if c.Identity() != nil || ctrl.Request().Session().Check("Auth") {
		t.Error("identity still present after logout")
	}

	req, _ = loggedIn()
	c = mustComponent(t, controllerFor(req), authentication.ComponentConfig{LogoutRedirect: "users//login/"})
	if redirect, err := c.Logout(); err != nil || redirect != "/users/login" {
		t.Errorf("Logout with LogoutRedirect = %q, %v", redirect, err)
	}
}

func mustComponent(t *testing.T, ctrl authentication.Controller, config authentication.ComponentConfig) *authentication.Component {
	t.Helper()
	c, err := authentication.NewComponent(ctrl, config)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testGetId, Authentication/Controller/Component/AuthenticationComponentTest::testGetIdentityData, Authentication/Controller/Component/AuthenticationComponentTest::testGetMissingIdentityData
// A controller reads the logged-in user's id and fields through the
// component; asking for a field when nobody is logged in is an error, not
// a silent nil.
func TestComponentIdentityData(t *testing.T) {
	anonymous := newComponent(t, actionRequest("index"), authentication.ComponentConfig{})
	if anonymous.Identifier() != nil {
		t.Errorf("Identifier without identity = %v", anonymous.Identifier())
	}
	if _, err := anonymous.IdentityData("profession"); !errors.Is(err, authentication.ErrIdentityNotFound) || err.Error() != "the identity has not been found" {
		t.Errorf("IdentityData without identity: %v", err)
	}
	req, identity := loggedIn()
	c := newComponent(t, req, authentication.ComponentConfig{})
	if c.Identifier() != identity.Identifier() {
		t.Errorf("Identifier = %v", c.Identifier())
	}
	for path, want := range map[string]any{"profession": "developer", "profile.first_name": "Florian", "profile.missing": nil, "missing.deeper": nil} {
		if got, err := c.IdentityData(path); err != nil || got != want {
			t.Errorf("IdentityData(%q) = %v, %v; want %v", path, got, err, want)
		}
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testSetIdentity, Authentication/Controller/Component/AuthenticationComponentTest::testSetIdentityOverwrite, Authentication/Controller/Component/AuthenticationComponentTest::testSetIdentityInstance
// Logging somebody in from a controller (after registering, say) stores
// them in the session and on the request; a second call replaces the
// first identity rather than keeping it, and an Identity is kept as given.
func TestComponentSetIdentity(t *testing.T) {
	req := actionRequest("index")
	ctrl := controllerFor(req)
	c := mustComponent(t, ctrl, authentication.ComponentConfig{})
	first := map[string]any{"id": 1, "username": "florian"}
	if err := c.SetIdentity(first); err != nil {
		t.Fatal(err)
	}
	if got := c.Identity(); got == nil || got.Get("username") != "florian" {
		t.Fatalf("identity = %v", got)
	}
	if got := req.Session().Read("Auth.username"); got != "florian" {
		t.Errorf("session Auth.username = %v", got)
	}
	second := map[string]any{"id": 99, "username": "jessie"}
	if err := c.SetIdentity(second); err != nil {
		t.Fatal(err)
	}
	if got := c.Identity(); got.Get("id") != 99 {
		t.Errorf("identity after overwrite = %v", got.OriginalData())
	}
	if got := req.Session().Read("Auth.username"); got != "jessie" {
		t.Errorf("session Auth.username after overwrite = %v", got)
	}
	instance := authentication.NewIdentity(first, authentication.IdentityConfig{})
	if err := c.SetIdentity(instance); err != nil {
		t.Fatal(err)
	}
	if c.Identity() != authentication.Identity(instance) {
		t.Error("an Identity given to SetIdentity was not kept as it is")
	}
}

// reopen ends the request's session and returns a request carrying the
// same session id, as the next request with the session cookie.
func reopen(t *testing.T, req *cakehttp.ServerRequest) *cakehttp.ServerRequest {
	t.Helper()
	session := req.Session()
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	next := cakehttp.NewSession(context.Background(), session.Config(), session.ID())
	return request("GET", "/", nil).WithSession(next)
}

// An identity set from a controller (after registering, say) is stored as
// the user it wraps, so the next request is still logged in as that user;
// stored as {} it would log the visitor out on the next page (REV-5).
func TestComponentSetIdentitySurvivesTheSession(t *testing.T) {
	req := actionRequest("index")
	ctrl := controllerFor(req)
	c := mustComponent(t, ctrl, authentication.ComponentConfig{})
	identity := authentication.NewIdentity(map[string]any{"id": 1, "username": "florian"}, authentication.IdentityConfig{})
	if err := c.SetIdentity(identity); err != nil {
		t.Fatal(err)
	}
	next := reopen(t, ctrl.Request())
	auth := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})
	result, err := auth.Authenticate(next)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsValid() {
		t.Fatalf("next request: %s", result.Status())
	}
	got := authentication.NewIdentity(result.Data(), authentication.IdentityConfig{})
	if got.Get("username") != "florian" {
		t.Errorf("username on the next request = %v", got.Get("username"))
	}
	if id, err := authentication.IdentifierInt(got); err != nil || id != 1 {
		t.Errorf("IdentifierInt = %d, %v; want 1", id, err)
	}
}

// Ids come back from the session as JSON numbers (float64), from entities
// as integer types and from forms as strings; IdentifierInt gives all of
// them as the int an application compares with its foreign keys, and
// refuses what is not an integer rather than guessing.
func TestIdentifierInt(t *testing.T) {
	for _, id := range []any{1000000, int64(1000000), uint32(1000000), float64(1000000), json.Number("1000000"), "1000000"} {
		identity := authentication.NewIdentity(map[string]any{"id": id}, authentication.IdentityConfig{})
		if n, err := authentication.IdentifierInt(identity); err != nil || n != 1000000 {
			t.Errorf("IdentifierInt(%T %v) = %d, %v", id, id, n, err)
		}
	}
	for _, id := range []any{nil, 1.5, "x", "1e6", math.Inf(1), 1e300, true} {
		identity := authentication.NewIdentity(map[string]any{"id": id}, authentication.IdentityConfig{})
		if n, err := authentication.IdentifierInt(identity); err == nil {
			t.Errorf("IdentifierInt(%T %v) = %d, want an error", id, id, n)
		}
	}
	if _, err := authentication.IdentifierInt(nil); err == nil {
		t.Error("IdentifierInt(nil) gave no error")
	}
}
