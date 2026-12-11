package authentication_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/routing"
	"github.com/golang-jwt/jwt/v5"
)

// Ports: Authentication/AuthenticationServiceTest::testAuthenticateDeprecated, Authentication/AuthenticationServiceTest::testAuthenticateWithChallenge, Authentication/AuthenticationServiceTest::testAuthenticateWithChallengeDisabled, Authentication/AuthenticationServiceTest::testAuthenticationWithSessionIdentify, Authentication/AuthenticationServiceTest::testIdentifiers, Authentication/AuthenticationServiceTest::testLoadAuthenticatorException
func TestServiceChallengeSessionIdentifyAndCollections(t *testing.T) {
	// IdentifierCollection unwrapping via Service.IdentificationProvider
	pw := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver:       &recordingResolver{identity: map[string]any{"username": "mariano", "password": "h:password"}},
		PasswordHasher: &checkingHasher{},
	})
	col := authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Password", Identifier: pw})
	svc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewFormAuthenticator(col, authentication.FormAuthenticatorConfig{}))

	res, err := svc.Authenticate(request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"}))
	if err != nil || !res.IsValid() {
		t.Fatalf("authenticate = %v %v", res, err)
	}
	if _, ok := svc.AuthenticationProvider().(*authentication.FormAuthenticator); !ok {
		t.Errorf("auth provider = %T", svc.AuthenticationProvider())
	}
	if svc.IdentificationProvider() != pw {
		t.Errorf("id provider = %#v, want pw", svc.IdentificationProvider())
	}

	// Service.Identifiers() returns an *IdentifierCollection
	if svc.Identifiers() == nil {
		t.Error("Service.Identifiers() returned nil")
	}

	// Unknown authenticator load returns ErrAuthenticatorNotFound
	authCol := authentication.NewAuthenticatorCollection(svc.Identifiers())
	if _, err := authCol.Load("does-not-exist", nil); !errors.Is(err, authentication.ErrAuthenticatorNotFound) {
		t.Errorf("unknown auth load err = %v", err)
	}

	// Authenticate with challenge (HttpBasic fails -> returns *AuthenticationRequiredError)
	basicSvc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewHttpBasicAuthenticator(col, authentication.HttpBasicAuthenticatorConfig{}))
	rWrong := httptest.NewRequest("GET", "http://example.com/testpath", nil)
	rWrong.SetBasicAuth("mariano", "WRONG")
	_, err = basicSvc.Authenticate(cakehttp.NewServerRequest(rWrong))
	var authErr *authentication.AuthenticationRequiredError
	if !errors.As(err, &authErr) || authErr.Headers.Get("WWW-Authenticate") != `Basic realm="example.com"` {
		t.Errorf("challenge err = %v", err)
	}

	// Authenticate with challenge disabled
	skipSvc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewHttpBasicAuthenticator(col, authentication.HttpBasicAuthenticatorConfig{SkipChallenge: true}))
	res, err = skipSvc.Authenticate(cakehttp.NewServerRequest(rWrong))
	if err != nil || res.IsValid() {
		t.Errorf("skip challenge = %v %v", res, err)
	}

	// Session with Identify: true reads fresh DB record after update
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := usersTable(t, kind, dsn)
		resolver := authentication.NewOrmResolver(table)
		req := request("GET", "/testpath", nil)
		req.Session().Write("Auth", map[string]any{"username": "mariano"})

		makeSvc := func() *authentication.Service {
			id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver})
			return authentication.NewService(authentication.ServiceConfig{}).
				AddAuthenticator(authentication.NewSessionAuthenticator(id, authentication.SessionAuthenticatorConfig{Identify: true}))
		}
		res1, err := makeSvc().Authenticate(req)
		if err != nil || !res1.IsValid() || res1.Data().(*AuthUser).Password == "updated-hash" {
			t.Fatalf("first session identify = %v %v", res1, err)
		}
		if _, err := table.UpdateAll(context.Background(), map[string]any{"password": "updated-hash"}, map[string]any{"id": 1}); err != nil {
			t.Fatal(err)
		}
		res2, err := makeSvc().Authenticate(req)
		if err != nil || !res2.IsValid() || res2.Data().(*AuthUser).Password != "updated-hash" {
			t.Fatalf("second session identify = %v %v", res2, err)
		}
	})
}

// Ports: Authentication/AuthenticationServiceTest::testClearIdentityWithCustomIdentityAttributeShouldPreserveDefault, Authentication/AuthenticationServiceTest::testClearIdentityWithImpersonation, Authentication/AuthenticationServiceTest::testPersistIdentityWithCustomIdentityAttributeShouldPreserveDefault, Authentication/AuthenticationServiceTest::testPersistIdentityArray, Authentication/AuthenticationServiceTest::testPersistIdentityInstance, Authentication/AuthenticationServiceTest::testPersistIdentityInterface
func TestServicePersistAndClearVariants(t *testing.T) {
	// Custom identity attribute preserves default "identity" attribute on Clear and Persist
	svcCustom := authentication.NewService(authentication.ServiceConfig{IdentityAttribute: "customIdentity"}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{IdentityAttribute: "customIdentity"}))

	req := request("GET", "/", nil).WithAttribute("identity", map[string]any{"username": "johndoe"})
	resp := cakehttp.NewResponse()
	req, resp, err := svcCustom.PersistIdentity(req, resp, map[string]any{"username": "florian"})
	if err != nil {
		t.Fatal(err)
	}
	if customID, _ := req.Attribute("customIdentity"); customID == nil {
		t.Fatal("customIdentity not set")
	}
	if def, _ := req.Attribute("identity"); !reflect.DeepEqual(def, map[string]any{"username": "johndoe"}) {
		t.Errorf("default identity altered on persist: %v", def)
	}
	req, _, err = svcCustom.ClearIdentity(req, resp)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := req.Attribute("customIdentity"); ok && v != nil {
		t.Errorf("customIdentity not cleared: %v", v)
	}
	if def, _ := req.Attribute("identity"); !reflect.DeepEqual(def, map[string]any{"username": "johndoe"}) {
		t.Errorf("default identity altered on clear: %v", def)
	}

	// ClearIdentity stops active impersonation and clears both session keys
	svcSess := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
	reqImp := request("GET", "/", nil).WithAttribute("identity", map[string]any{"username": "larry"})
	reqImp.Session().Write("Auth", map[string]any{"username": "larry"})
	reqImp.Session().Write("AuthImpersonate", map[string]any{"username": "mariano"})
	reqImp, _, err = svcSess.ClearIdentity(reqImp, cakehttp.NewResponse())
	if err != nil {
		t.Fatal(err)
	}
	if reqImp.Session().Check("Auth") || reqImp.Session().Check("AuthImpersonate") {
		t.Error("impersonation keys not cleared")
	}
	if v, ok := reqImp.Attribute("identity"); ok && v != nil {
		t.Errorf("identity still present: %v", v)
	}

	// PersistIdentity with map (array), struct (interface-like entity), and Identity instance
	emptySvc := authentication.NewService(authentication.ServiceConfig{})
	req1, _, err := emptySvc.PersistIdentity(request("GET", "/", nil), cakehttp.NewResponse(), map[string]any{"username": "robert"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mustAttr(t, req1, "identity").(authentication.Identity); !ok {
		t.Error("map not wrapped in Identity")
	}
	req2, _, err := emptySvc.PersistIdentity(request("GET", "/", nil), cakehttp.NewResponse(), &AuthUser{ID: 2, Username: "nate"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mustAttr(t, req2, "identity").(authentication.Identity); !ok {
		t.Error("struct not wrapped in Identity")
	}
	existing := authentication.NewIdentity(map[string]any{"id": 5}, authentication.IdentityConfig{})
	req3, _, err := emptySvc.PersistIdentity(request("GET", "/", nil), cakehttp.NewResponse(), existing)
	if err != nil {
		t.Fatal(err)
	}
	if mustAttr(t, req3, "identity") != existing {
		t.Error("existing Identity instance was not preserved")
	}
}

func mustAttr(t *testing.T, req *cakehttp.ServerRequest, name string) any {
	t.Helper()
	v, ok := req.Attribute(name)
	if !ok {
		t.Fatalf("missing attribute %q", name)
	}
	return v
}

type identityReturningAuth struct {
	id authentication.Identity
}

func (a *identityReturningAuth) Authenticate(_ *cakehttp.ServerRequest) (*authentication.Result, error) {
	return authentication.NewResult(a.id, authentication.StatusSuccess), nil
}
func (a *identityReturningAuth) Identifier() authentication.Identifier { return nil }

// Ports: Authentication/AuthenticationServiceTest::testGetIdentityInterface, Authentication/AuthenticationServiceTest::testGetUnauthenticatedRedirectUrlAsArray, Authentication/AuthenticationServiceTest::testGetUnauthenticatedRedirectUrlWithBasePath
func TestServiceIdentityInterfaceAndRedirects(t *testing.T) {
	// Authenticator returning an Identity directly
	customID := authentication.NewIdentity(map[string]any{"id": 42}, authentication.IdentityConfig{})
	svcID := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(&identityReturningAuth{id: customID})
	if _, err := svcID.Authenticate(request("GET", "/", nil)); err != nil {
		t.Fatal(err)
	}
	if svcID.Identity() != customID {
		t.Error("Service.Identity() did not return the Identity instance directly")
	}

	// UnauthenticatedRedirect as routed URLArray
	routes := routing.NewRouteCollection()
	routes.CreateRouteBuilder("/").Connect("/login", map[string]string{"controller": "Users", "action": "login"}, routing.RouteOptions{Name: "login"})
	svcArr := authentication.NewService(authentication.ServiceConfig{
		Routes: routes,
		UnauthenticatedRedirectRoute: &routing.URLArray{
			NoPrefix:   true,
			NoPlugin:   true,
			Controller: "Users",
			Action:     "login",
		},
	})
	if got := svcArr.UnauthenticatedRedirectURL(request("GET", "/secrets", nil)); got != "/login" {
		t.Errorf("redirect array = %q, want /login", got)
	}

	// UnauthenticatedRedirect with request base attribute does not duplicate base in query param
	svcBase := authentication.NewService(authentication.ServiceConfig{
		UnauthenticatedRedirect: "/users/login",
		QueryParam:              "redirect",
	})
	reqBase := request("GET", "/secrets", nil).WithAttribute(routing.BaseAttribute, "/base")
	if got := svcBase.UnauthenticatedRedirectURL(reqBase); got != "/users/login?redirect=%2Fsecrets" {
		t.Errorf("redirect with base = %q", got)
	}
}

// Ports: Authentication/AuthenticationServiceTest::testImpersonate, Authentication/AuthenticationServiceTest::testImpersonateAlreadyImpersonating, Authentication/AuthenticationServiceTest::testImpersonateWrongProvider, Authentication/AuthenticationServiceTest::testStopImpersonating, Authentication/AuthenticationServiceTest::testStopImpersonatingWrongProvider, Authentication/AuthenticationServiceTest::testIsImpersonatingImpersonating
func TestServiceImpersonation(t *testing.T) {
	impersonator := map[string]any{"username": "mariano"}
	impersonated := map[string]any{"username": "larry"}

	// Impersonate, IsImpersonating, AlreadyImpersonating, StopImpersonating
	req := request("GET", "/", nil)
	req.Session().Write("Auth", impersonator)
	svc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
	if _, err := svc.Authenticate(req); err != nil {
		t.Fatal(err)
	}
	req, resp, err := svc.Impersonate(req, cakehttp.NewResponse(), impersonator, impersonated)
	if err != nil {
		t.Fatal(err)
	}
	if active, err := svc.IsImpersonating(req); err != nil || !active {
		t.Errorf("IsImpersonating = %v %v", active, err)
	}
	if _, _, err := svc.Impersonate(req, resp, impersonator, impersonated); !errors.Is(err, authentication.ErrAlreadyImpersonating) {
		t.Errorf("already impersonating err = %v", err)
	}
	req, _, err = svc.StopImpersonating(req, resp)
	if err != nil {
		t.Fatal(err)
	}
	if req.Session().Check("AuthImpersonate") || !reflect.DeepEqual(req.Session().Read("Auth"), impersonator) {
		t.Errorf("after stop: Auth=%v Imp=%v", req.Session().Read("Auth"), req.Session().Read("AuthImpersonate"))
	}

	// Wrong provider (FormAuthenticator does not implement ImpersonationAuthenticator)
	form, _ := formAuth(authentication.FormAuthenticatorConfig{})
	svcForm := authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
	reqForm := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
	if _, err := svcForm.Authenticate(reqForm); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svcForm.Impersonate(reqForm, cakehttp.NewResponse(), impersonator, impersonated); !errors.Is(err, authentication.ErrNoImpersonationProvider) {
		t.Errorf("wrong provider Impersonate err = %v", err)
	}
	if _, _, err := svcForm.StopImpersonating(reqForm, cakehttp.NewResponse()); !errors.Is(err, authentication.ErrNoImpersonationProvider) {
		t.Errorf("wrong provider StopImpersonating err = %v", err)
	}
}

// Ports: Authentication/AuthenticationServiceTest::testIsImpersonatingNotImpersonating, Authentication/AuthenticationServiceTest::testIsImpersonatingWrongProvider
func TestServiceIsImpersonatingFalseAndWrongProvider(t *testing.T) {
	req := request("GET", "/", nil)
	req.Session().Write("Auth", map[string]any{"username": "mariano"})
	svc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
	if _, err := svc.Authenticate(req); err != nil {
		t.Fatal(err)
	}
	if active, err := svc.IsImpersonating(req); err != nil || active {
		t.Errorf("not impersonating = %v %v", active, err)
	}

	form, _ := formAuth(authentication.FormAuthenticatorConfig{})
	svcForm := authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
	reqForm := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
	if _, err := svcForm.Authenticate(reqForm); err != nil {
		t.Fatal(err)
	}
	if _, err := svcForm.IsImpersonating(reqForm); !errors.Is(err, authentication.ErrNoImpersonationProvider) {
		t.Errorf("wrong provider IsImpersonating err = %v", err)
	}
}

type fakeApp struct {
	container *core.Container
	calls     int
	lastReq   *cakehttp.ServerRequest
}

func (a *fakeApp) AuthenticationService(req *cakehttp.ServerRequest) *authentication.Service {
	a.calls++
	a.lastReq = req
	form, _ := formAuth(authentication.FormAuthenticatorConfig{})
	return authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
}

func (a *fakeApp) Container() *core.Container { return a.container }

// Ports: Authentication/Middleware/AuthenticationMiddlewareTest::testApplicationAuthentication, Authentication/Middleware/AuthenticationMiddlewareTest::testApplicationAuthenticationRequestResponse, Authentication/Middleware/AuthenticationMiddlewareTest::testSuccessfulAuthenticationApplicationHook, Authentication/Middleware/AuthenticationMiddlewareTest::testNonSuccessfulAuthenticationWithChallenge, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedNoRedirectMiddlewareConfiguration, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirectWithBase
func TestMiddlewareAppChallengeAndRedirects(t *testing.T) {
	// Application hook (ServiceProviderApp)
	app := &fakeApp{}
	mw := authentication.NewMiddlewareForApp(app)
	req := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
	var seenReq *cakehttp.ServerRequest
	_, err := mw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		seenReq = r
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if app.calls != 1 || app.lastReq != req {
		t.Errorf("app calls=%d", app.calls)
	}
	svc := mustAttr(t, seenReq, authentication.ServiceAttribute).(*authentication.Service)
	if !svc.Result().IsValid() {
		t.Error("expected valid result via app hook")
	}
	if _, ok := mustAttr(t, seenReq, "identity").(authentication.Identity); !ok {
		t.Error("expected Identity attribute via app hook")
	}

	// Non-successful authentication with stateless challenge -> 401 + WWW-Authenticate
	mwChallenge := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		ids := basicPasswordIdentifier(map[string]any{"mariano": mariano()})
		return authentication.NewService(authentication.ServiceConfig{}).
			AddAuthenticator(authentication.NewHttpBasicAuthenticator(ids, authentication.HttpBasicAuthenticatorConfig{}))
	})
	reqBasic := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/testpath", nil))
	resp, err := mwChallenge.Process(reqBasic, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		t.Fatal("handler must not be called when challenge fails")
		return nil, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != 401 || resp.Header().Get("WWW-Authenticate") == "" || len(resp.Body()) != 0 {
		t.Errorf("challenge response = %d hdr=%q body=%q", resp.StatusCode(), resp.Header().Get("WWW-Authenticate"), resp.Body())
	}

	// Unauthenticated without redirect bubbles up ErrUnauthenticated
	mwNoRedirect := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		return authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
	})
	_, err = mwNoRedirect.Process(req, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, authentication.ErrUnauthenticated
	}))
	if !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Errorf("no redirect err = %v", err)
	}

	// Unauthenticated redirect with base attribute does not double-prefix base in query param
	withFullBaseURL(t, "")
	mwBase := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		return authentication.NewService(authentication.ServiceConfig{
			UnauthenticatedRedirect: "/users/login",
			QueryParam:              "redirect",
		}).AddAuthenticator(form)
	})
	reqBase := request("GET", "/testpath", nil).WithAttribute(routing.BaseAttribute, "/base")
	resp, err = mwBase.Process(reqBase, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, authentication.ErrUnauthenticated
	}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != 302 || resp.Header().Get("Location") != "/users/login?redirect=%2Ftestpath" {
		t.Errorf("redirect with base = %d %q", resp.StatusCode(), resp.Header().Get("Location"))
	}
}

// Ports: Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirectWithQueryBackwardsCompatible, Authentication/Middleware/AuthenticationMiddlewareTest::testJwtTokenAuthorizationThroughTheMiddlewareStack, Authentication/Middleware/AuthenticationMiddlewareTest::testCookieAuthorizationThroughTheMiddlewareStack, Authentication/Middleware/AuthenticationMiddlewareTest::testMiddlewareInjectsServiceIntoDIC, Authentication/Middleware/AuthenticationMiddlewareTest::testMiddlewareInjectsServiceIntoDICCustomContainerInstance
func TestMiddlewareJwtCookieAndDIC(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	withFullBaseURL(t, "")

	// Unauthenticated redirect with queryParam
	mwQuery := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		return authentication.NewService(authentication.ServiceConfig{
			UnauthenticatedRedirect: "/users/login",
			QueryParam:              "redirect",
		}).AddAuthenticator(form)
	})
	resp, err := mwQuery.Process(request("GET", "/testpath", nil), cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, authentication.ErrUnauthenticated
	}))
	if err != nil || resp.StatusCode() != 302 || resp.Header().Get("Location") != "/users/login?redirect=%2Ftestpath" {
		t.Errorf("query redirect = %d %q %v", resp.StatusCode(), resp.Header().Get("Location"), err)
	}

	// JWT authentication through middleware stack
	tok := signHS256(t, jwt.MapClaims{"sub": 3, "id": 3, "username": "larry", "firstname": "larry"}, "secretKey")
	mwJWT := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		jwtAuth, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{SecretKey: "secretKey"})
		if err != nil {
			t.Fatal(err)
		}
		return authentication.NewService(authentication.ServiceConfig{}).
			AddAuthenticator(form).
			AddAuthenticator(jwtAuth)
	})
	var seenJWT *cakehttp.ServerRequest
	_, err = mwJWT.Process(request("GET", "/?token="+tok, nil), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		seenJWT = r
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	jwtID := mustAttr(t, seenJWT, "identity").(authentication.Identity)
	if jwtID.Get("username") != "larry" {
		t.Errorf("jwt identity username = %v", jwtID.Get("username"))
	}

	// Cookie persistence through middleware stack
	mwCookie := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		cookieAuth := authentication.NewCookieAuthenticator(cookieIdentifier(), authentication.CookieAuthenticatorConfig{})
		return authentication.NewService(authentication.ServiceConfig{}).
			AddAuthenticator(form).
			AddAuthenticator(cookieAuth)
	})
	reqCookie := request("POST", "/", map[string]any{"username": "mariano", "password": "password", "remember_me": true})
	resp, err = mwCookie.Process(reqCookie, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	ck := resp.Cookie("CookieAuth")
	if ck == nil || !strings.HasPrefix(ck.Value, `["mariano"`) {
		t.Errorf("cookie = %#v", ck)
	}

	// DIC injection via ContainerApp
	appWithDIC := &fakeApp{container: core.NewContainer(nil)}
	mwDIC := authentication.NewMiddlewareForApp(appWithDIC)
	_, err = mwDIC.Process(request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"}), cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	gotSvc, err := appWithDIC.container.Get(context.Background(), authentication.ServiceContainerKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := gotSvc.(*authentication.Service); !ok {
		t.Errorf("container service = %T", gotSvc)
	}

	// DIC injection via custom container instance
	customContainer := core.NewContainer(nil)
	mwCustomDIC := authentication.NewMiddlewareWithContainer(func(_ *cakehttp.ServerRequest) *authentication.Service {
		form, _ := formAuth(authentication.FormAuthenticatorConfig{})
		return authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
	}, customContainer)
	_, err = mwCustomDIC.Process(request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"}), cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	gotCustomSvc, err := customContainer.Get(context.Background(), authentication.ServiceContainerKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := gotCustomSvc.(*authentication.Service); !ok {
		t.Errorf("custom container service = %T", gotCustomSvc)
	}
}

type stubCtrl struct {
	req  *cakehttp.ServerRequest
	resp *cakehttp.Response
	em   *event.Manager
}

func (c *stubCtrl) Request() *cakehttp.ServerRequest     { return c.req }
func (c *stubCtrl) SetRequest(r *cakehttp.ServerRequest) { c.req = r }
func (c *stubCtrl) Response() *cakehttp.Response         { return c.resp }
func (c *stubCtrl) SetResponse(r *cakehttp.Response)     { c.resp = r }
func (c *stubCtrl) EventManager() *event.Manager         { return c.em }

type failingImpersonationService struct {
	impersonateOK bool
	stopOK        bool
}

func (f *failingImpersonationService) Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, _, _ any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	return req, resp, nil
}
func (f *failingImpersonationService) StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	return req, resp, nil
}
func (f *failingImpersonationService) IsImpersonating(_ *cakehttp.ServerRequest) (bool, error) {
	if !f.impersonateOK {
		return false, nil
	}
	return !f.stopOK, nil
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testAfterIdentifyEvent, Authentication/Controller/Component/AuthenticationComponentTest::testIdentityCheckInBeforeFilter, Authentication/Controller/Component/AuthenticationComponentTest::testImpersonate, Authentication/Controller/Component/AuthenticationComponentTest::testImpersonateDecoratorIgnored, Authentication/Controller/Component/AuthenticationComponentTest::testImpersonateNoIdentity, Authentication/Controller/Component/AuthenticationComponentTest::testImpersonateFailure
func TestComponentEventsAndImpersonate(t *testing.T) {
	// Authentication.afterIdentify event dispatched in BeforeFilter for FormAuthenticator
	em := event.NewManager()
	var gotEvent *event.Event
	em.On("Authentication.afterIdentify", event.Func(func(_ context.Context, e *event.Event) error {
		gotEvent = e
		return nil
	}))

	form, _ := formAuth(authentication.FormAuthenticatorConfig{})
	svcForm := authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(form)
	reqForm := request("POST", "/users/login", map[string]any{"username": "mariano", "password": "password"})
	if _, err := svcForm.Authenticate(reqForm); err != nil {
		t.Fatal(err)
	}
	reqForm = reqForm.WithAttribute(authentication.ServiceAttribute, svcForm).
		WithAttribute("identity", svcForm.Identity())
	ctrl := &stubCtrl{req: reqForm, resp: cakehttp.NewResponse(), em: em}
	comp, err := authentication.NewComponent(ctrl, authentication.ComponentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := comp.BeforeFilter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotEvent == nil || gotEvent.Name() != "Authentication.afterIdentify" ||
		gotEvent.Data("provider") != form || gotEvent.Data("service") != svcForm || gotEvent.Data("identity") == nil {
		t.Errorf("afterIdentify event = %#v", gotEvent)
	}

	// IdentityCheck in BeforeFilter when IdentityCheckEvent == "Controller.initialize"
	reqAnon := request("GET", "/protected", nil).WithAttribute(authentication.ServiceAttribute, svcForm)
	ctrlAnon := &stubCtrl{req: reqAnon, resp: cakehttp.NewResponse(), em: event.NewManager()}
	compInit, err := authentication.NewComponent(ctrlAnon, authentication.ComponentConfig{
		IdentityCheckEvent: "Controller.initialize",
	})
	if err != nil {
		t.Fatal(err)
	}
	compInit.AllowUnauthenticated("index", "add")
	if err := compInit.BeforeFilter(context.Background()); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Errorf("identity check in BeforeFilter err = %v", err)
	}

	// Impersonate with struct and map (decorator/array data)
	for _, impData := range []any{&AuthUser{ID: 1, Username: "mariano"}, map[string]any{"username": "mariano"}} {
		reqSess := request("GET", "/", nil)
		reqSess.Session().Write("Auth", impData)
		svcSess := authentication.NewService(authentication.ServiceConfig{}).
			AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
		if _, err := svcSess.Authenticate(reqSess); err != nil {
			t.Fatal(err)
		}
		reqSess = reqSess.WithAttribute(authentication.ServiceAttribute, svcSess).
			WithAttribute("identity", authentication.NewIdentity(impData, authentication.IdentityConfig{}))
		c := &stubCtrl{req: reqSess, resp: cakehttp.NewResponse(), em: event.NewManager()}
		ac, err := authentication.NewComponent(c, authentication.ComponentConfig{})
		if err != nil {
			t.Fatal(err)
		}
		target := map[string]any{"username": "larry"}
		if err := ac.Impersonate(target); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(c.Request().Session().Read("Auth"), target) || !reflect.DeepEqual(c.Request().Session().Read("AuthImpersonate"), impData) {
			t.Errorf("session after impersonate = Auth:%v Imp:%v", c.Request().Session().Read("Auth"), c.Request().Session().Read("AuthImpersonate"))
		}
		if err := ac.StopImpersonating(); err != nil {
			t.Fatal(err)
		}
		if c.Request().Session().Check("AuthImpersonate") {
			t.Error("AuthImpersonate still set after stop")
		}
	}

	// Impersonate without identity -> ErrUnauthenticated
	reqNoID := request("GET", "/", nil).WithAttribute(authentication.ServiceAttribute, svcForm)
	acNoID, _ := authentication.NewComponent(&stubCtrl{req: reqNoID, resp: cakehttp.NewResponse()}, authentication.ComponentConfig{})
	err = acNoID.Impersonate(map[string]any{"username": "larry"})
	if !errors.Is(err, authentication.ErrUnauthenticated) || !strings.Contains(err.Error(), "logged in") {
		t.Errorf("impersonate no identity err = %v", err)
	}

	// Impersonate failure when IsImpersonating returns false afterwards
	reqFail := request("GET", "/", nil).
		WithAttribute(authentication.ServiceAttribute, svcForm).
		WithAttribute("identity", authentication.NewIdentity(map[string]any{"username": "mariano"}, authentication.IdentityConfig{}))
	acFail, _ := authentication.NewComponent(&stubCtrl{req: reqFail, resp: cakehttp.NewResponse()}, authentication.ComponentConfig{
		Impersonator: &failingImpersonationService{impersonateOK: false},
	})
	if err := acFail.Impersonate(map[string]any{"username": "larry"}); !errors.Is(err, authentication.ErrImpersonationFailed) {
		t.Errorf("impersonate fail err = %v", err)
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testStopImpersonating, Authentication/Controller/Component/AuthenticationComponentTest::testStopImpersonatingFailure, Authentication/Controller/Component/AuthenticationComponentTest::testIsImpersonating, Authentication/Controller/Component/AuthenticationComponentTest::testIsImpersonatingNotImpersonating, Authentication/Controller/Component/AuthenticationComponentTest::testGetImpersonationAuthenticationServiceFailure
func TestComponentStopAndIsImpersonating(t *testing.T) {
	impersonator := map[string]any{"username": "mariano"}
	impersonated := map[string]any{"username": "larry"}

	// StopImpersonating and IsImpersonating
	req := request("GET", "/", nil)
	req.Session().Write("Auth", impersonated)
	req.Session().Write("AuthImpersonate", impersonator)
	svc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}))
	if _, err := svc.Authenticate(req); err != nil {
		t.Fatal(err)
	}
	req = req.WithAttribute(authentication.ServiceAttribute, svc).
		WithAttribute("identity", authentication.NewIdentity(impersonated, authentication.IdentityConfig{}))
	ctrl := &stubCtrl{req: req, resp: cakehttp.NewResponse(), em: event.NewManager()}
	comp, err := authentication.NewComponent(ctrl, authentication.ComponentConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if active, err := comp.IsImpersonating(); err != nil || !active {
		t.Errorf("IsImpersonating = %v %v", active, err)
	}
	if err := comp.StopImpersonating(); err != nil {
		t.Fatal(err)
	}
	if ctrl.Request().Session().Check("AuthImpersonate") || !reflect.DeepEqual(ctrl.Request().Session().Read("Auth"), impersonator) {
		t.Errorf("after stop: Auth=%v Imp=%v", ctrl.Request().Session().Read("Auth"), ctrl.Request().Session().Read("AuthImpersonate"))
	}

	// IsImpersonating false after logout (no identity) and when not impersonating
	if active, err := comp.IsImpersonating(); err != nil || active {
		t.Errorf("not impersonating = %v %v", active, err)
	}
	if _, err := comp.Logout(); err != nil {
		t.Fatal(err)
	}
	if active, err := comp.IsImpersonating(); err != nil || active {
		t.Errorf("after logout IsImpersonating = %v %v", active, err)
	}

	// StopImpersonating failure when IsImpersonating remains true
	acStopFail, _ := authentication.NewComponent(&stubCtrl{req: req, resp: cakehttp.NewResponse()}, authentication.ComponentConfig{
		Impersonator: &failingImpersonationService{impersonateOK: true, stopOK: false},
	})
	if err := acStopFail.StopImpersonating(); !errors.Is(err, authentication.ErrStopImpersonationFailed) {
		t.Errorf("stop fail err = %v", err)
	}

	// Impersonation service not supported
	acNoImp, _ := authentication.NewComponent(&stubCtrl{req: req, resp: cakehttp.NewResponse()}, authentication.ComponentConfig{
		DisableImpersonation: true,
	})
	if _, err := acNoImp.IsImpersonating(); !errors.Is(err, authentication.ErrImpersonationNotSupported) {
		t.Errorf("no impersonation support err = %v", err)
	}
}
