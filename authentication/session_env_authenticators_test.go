package authentication_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

func envTokenIDs() *authentication.IdentifierCollection {
	tok := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
		TokenField: "username",
		DataField:  "USER_ID",
		Resolver: &mapResolver{users: map[string]any{
			"mariano": &AuthUser{ID: 1, Username: "mariano"},
		}},
	})
	return authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Token", Identifier: tok})
}

// Ports: Authentication/Authenticator/EnvironmentAuthenticatorTest::testAuthenticate, Authentication/Authenticator/EnvironmentAuthenticatorTest::testFailedAuthentication, Authentication/Authenticator/EnvironmentAuthenticatorTest::testWithoutFieldConfig, Authentication/Authenticator/EnvironmentAuthenticatorTest::testWithIncorrectFieldConfig, Authentication/Authenticator/EnvironmentAuthenticatorTest::testCredentialsEmpty, Authentication/Authenticator/EnvironmentAuthenticatorTest::testOptionalFields
func TestEnvironmentAuthenticatorCredentials(t *testing.T) {
	// Success with 2 required fields
	cb := authentication.NewCallbackIdentifier(func(_ context.Context, data map[string]string) (any, error) {
		if data["USER_ID"] != "" && data["ATTRIBUTE"] != "" {
			return authentication.NewResult(data, authentication.StatusSuccess), nil
		}
		return nil, nil
	})
	envAuth := authentication.NewEnvironmentAuthenticator(cb, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/secure"},
		Fields:   []string{"USER_ID", "ATTRIBUTE"},
	})
	req := authentication.WithServerParams(request("GET", "/secure", nil), map[string]string{
		"USER_ID":   "mariano",
		"ATTRIBUTE": "anything",
	})
	res, err := envAuth.Authenticate(req)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Fatalf("success = %v %v", res, err)
	}

	// Failed authentication (unknown user)
	tokIDs := envTokenIDs()
	envFail := authentication.NewEnvironmentAuthenticator(tokIDs, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/secure"},
		Fields:   []string{"USER_ID", "SOME_ATTRIBUTE"},
	})
	reqUnknown := authentication.WithServerParams(request("GET", "/secure", nil), map[string]string{
		"USER_ID":        "Guy",
		"SOME_ATTRIBUTE": "dondecourse",
	})
	res, err = envFail.Authenticate(reqUnknown)
	if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("failed auth = %v %v", res, err)
	}

	// Without field config
	envNoFields := authentication.NewEnvironmentAuthenticator(tokIDs, authentication.EnvironmentAuthenticatorConfig{})
	res, err = envNoFields.Authenticate(request("GET", "/", nil))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("without fields = %v %v", res, err)
	}

	// Incorrect field config
	envWrongField := authentication.NewEnvironmentAuthenticator(tokIDs, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/secure"},
		Fields:   []string{"INCORRECT_USER_ID", "SOME_ATTRIBUTE"},
	})
	reqWrongField := authentication.WithServerParams(request("GET", "/secure", nil), map[string]string{
		"USER_ID":        "mariano",
		"SOME_ATTRIBUTE": "anything",
	})
	res, err = envWrongField.Authenticate(reqWrongField)
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("incorrect field = %v %v", res, err)
	}

	// Empty credential value
	reqEmpty := authentication.WithServerParams(request("GET", "/secure", nil), map[string]string{
		"USER_ID":        "",
		"SOME_ATTRIBUTE": "anything",
	})
	res, err = envFail.Authenticate(reqEmpty)
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("empty value = %v %v", res, err)
	}

	// Optional fields forwarded
	cbOpt := authentication.NewCallbackIdentifier(func(_ context.Context, data map[string]string) (any, error) {
		if data["USER_ID"] != "" && data["OPTIONAL_FIELD"] == "gotcha" {
			return authentication.NewResult(data, authentication.StatusSuccess), nil
		}
		return nil, nil
	})
	envOpt := authentication.NewEnvironmentAuthenticator(cbOpt, authentication.EnvironmentAuthenticatorConfig{
		LoginURL:       []string{"/secure"},
		Fields:         []string{"USER_ID", "SOME_ATTRIBUTE"},
		OptionalFields: []string{"OPTIONAL_FIELD"},
	})
	reqOpt := authentication.WithServerParams(request("GET", "/secure", nil), map[string]string{
		"USER_ID":        "mariano",
		"SOME_ATTRIBUTE": "anything",
		"OPTIONAL_FIELD": "gotcha",
	})
	res, err = envOpt.Authenticate(reqOpt)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("optional fields = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/EnvironmentAuthenticatorTest::testSingleLoginUrlMismatch, Authentication/Authenticator/EnvironmentAuthenticatorTest::testMultipleLoginUrlMismatch, Authentication/Authenticator/EnvironmentAuthenticatorTest::testSingleLoginUrlSuccess, Authentication/Authenticator/EnvironmentAuthenticatorTest::testMultipleLoginUrlSuccess, Authentication/Authenticator/EnvironmentAuthenticatorTest::testLoginUrlSuccessWithBase
func TestEnvironmentAuthenticatorURLs(t *testing.T) {
	ids := envTokenIDs()
	params := map[string]string{"USER_ID": "mariano", "ATTRIBUTE": "anything"}

	// Single loginUrl mismatch
	auth := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/secure"},
		Fields:   []string{"USER_ID", "ATTRIBUTE"},
	})
	res, err := auth.Authenticate(authentication.WithServerParams(request("GET", "/de/secure", nil), params))
	if err != nil || res.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(res.Errors(), []string{"Login URL `/de/secure` did not match `/secure`."}) {
		t.Errorf("single mismatch = %v %v errs=%v", res, err, res.Errors())
	}

	// Multiple routed loginUrls mismatch
	routes := routing.NewRouteCollection()
	routes.CreateRouteBuilder("/").Connect("/{lang}/secure", map[string]string{"controller": "Users", "action": "login"}, routing.RouteOptions{})
	authRoutes := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		Routes: routes,
		LoginRoutes: []routing.URLArray{
			{Controller: "Users", Action: "login", Named: map[string]string{"lang": "en"}},
			{Controller: "Users", Action: "login", Named: map[string]string{"lang": "de"}},
		},
		Fields: []string{"USER_ID", "ATTRIBUTE"},
	})
	res, err = authRoutes.Authenticate(authentication.WithServerParams(request("GET", "/fr/secure", nil), params))
	if err != nil || res.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(res.Errors(), []string{"Login URL `/fr/secure` did not match `/en/secure` or `/de/secure`."}) {
		t.Errorf("multi route mismatch = %v %v errs=%v", res, err, res.Errors())
	}

	// Single loginUrl success
	authSingle := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/en/secure"},
		Fields:   []string{"USER_ID"},
	})
	res, err = authSingle.Authenticate(authentication.WithServerParams(request("GET", "/en/secure", nil), params))
	if err != nil || res.Status() != authentication.StatusSuccess || len(res.Errors()) != 0 {
		t.Errorf("single success = %v %v", res, err)
	}

	// Multiple loginUrl success
	authMulti := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/en/secure", "/de/secure"},
		Fields:   []string{"USER_ID", "ATTRIBUTE"},
	})
	res, err = authMulti.Authenticate(authentication.WithServerParams(request("GET", "/de/secure", nil), params))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("multi success = %v %v", res, err)
	}

	// LoginUrl success with base attribute
	authBase := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"/base/secure"},
		Fields:   []string{"USER_ID"},
	})
	reqBase := authentication.WithServerParams(request("GET", "/secure", nil).WithAttribute(routing.BaseAttribute, "/base"), params)
	res, err = authBase.Authenticate(reqBase)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("base success = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/EnvironmentAuthenticatorTest::testRegexLoginUrlSuccess, Authentication/Authenticator/EnvironmentAuthenticatorTest::testFullRegexLoginUrlFailure, Authentication/Authenticator/EnvironmentAuthenticatorTest::testFullRegexLoginUrlSuccess, Authentication/Authenticator/EnvironmentAuthenticatorTest::testFullLoginUrlFailureWithoutCheckFullUrlOption
func TestEnvironmentAuthenticatorRegexAndFullURL(t *testing.T) {
	ids := envTokenIDs()
	params := map[string]string{"USER_ID": "mariano"}

	// Regex loginUrl success
	authRegex := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL:        []string{`^/[a-z]{2}/secure/?$`},
		URLCheckOptions: authentication.URLCheckOptions{UseRegex: true},
		Fields:          []string{"USER_ID"},
	})
	res, err := authRegex.Authenticate(authentication.WithServerParams(request("GET", "/de/secure", nil), params))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("regex success = %v %v", res, err)
	}

	// Full regex failure & success
	authFullRegex := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL:        []string{`auth\.localhost/[a-z]{2}/secure/?$`},
		URLCheckOptions: authentication.URLCheckOptions{UseRegex: true, CheckFullURL: true},
		Fields:          []string{"USER_ID"},
	})
	reqLocal := authentication.WithServerParams(cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/de/secure", nil)), params)
	res, err = authFullRegex.Authenticate(reqLocal)
	if err != nil || res.Status() != authentication.StatusFailureOther {
		t.Errorf("full regex failure = %v %v", res, err)
	}
	reqAuth := authentication.WithServerParams(cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://auth.localhost/de/secure", nil)), params)
	res, err = authFullRegex.Authenticate(reqAuth)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("full regex success = %v %v", res, err)
	}

	// Full URL failure without CheckFullURL
	authNoFull := authentication.NewEnvironmentAuthenticator(ids, authentication.EnvironmentAuthenticatorConfig{
		LoginURL: []string{"http://localhost/secure"},
		Fields:   []string{"USER_ID"},
	})
	reqPath := authentication.WithServerParams(cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/secure", nil)), params)
	res, err = authNoFull.Authenticate(reqPath)
	if err != nil || res.Status() != authentication.StatusFailureOther {
		t.Errorf("full without option = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/FormAuthenticatorTest::testExplicitIdentifierNotOverridden, Authentication/Authenticator/FormAuthenticatorTest::testFullLoginUrlFailureWithoutCheckFullUrlOption, Authentication/Authenticator/FormAuthenticatorTest::testFullRegexLoginUrlFailure, Authentication/Authenticator/FormAuthenticatorTest::testLoginUrlMismatchWithBase, Authentication/Authenticator/FormAuthenticatorTest::testLoginUrlSuccessWithBase
func TestFormAuthenticatorExtra(t *testing.T) {
	// Explicit identifier not overridden
	cb := authentication.NewCallbackIdentifier(func(_ context.Context, _ map[string]string) (any, error) {
		return map[string]any{"username": "custom"}, nil
	})
	formCustom := authentication.NewFormAuthenticator(cb, authentication.FormAuthenticatorConfig{})
	if formCustom.Identifier() != cb {
		t.Error("explicit identifier was overridden")
	}

	body := map[string]any{"username": "mariano", "password": "password"}

	// Full login URL failure without CheckFullURL
	formFull, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{"http://localhost/users/login"}})
	r := cakehttp.NewServerRequest(httptest.NewRequest("POST", "http://localhost/users/login", nil)).WithParsedBody(body)
	res, err := formFull.Authenticate(r)
	if err != nil || res.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(res.Errors(), []string{"Login URL `/users/login` did not match `http://localhost/users/login`."}) {
		t.Errorf("full without option = %v %v errs=%v", res, err, res.Errors())
	}

	// Full regex login URL failure
	formFullRegex, _ := formAuth(authentication.FormAuthenticatorConfig{
		LoginURL:        []string{`auth\.localhost/[a-z]{2}/users/login/?$`},
		URLCheckOptions: authentication.URLCheckOptions{UseRegex: true, CheckFullURL: true},
	})
	rDe := cakehttp.NewServerRequest(httptest.NewRequest("POST", "http://localhost/de/users/login", nil)).WithParsedBody(body)
	res, err = formFullRegex.Authenticate(rDe)
	if err != nil || res.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(res.Errors(), []string{`Login URL ` + "`http://localhost/de/users/login`" + ` did not match ` + "`auth\\.localhost/[a-z]{2}/users/login/?$`."}) {
		t.Errorf("full regex failure = %v %v errs=%v", res, err, res.Errors())
	}

	// Base path mismatch and success
	formBase, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{"/base/users/login"}})
	rBaseOK := request("POST", "/users/login", body).WithAttribute(routing.BaseAttribute, "/base")
	res, err = formBase.Authenticate(rBaseOK)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("base success = %v %v", res, err)
	}
	formNoBase, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{"/users/login"}})
	res, err = formNoBase.Authenticate(rBaseOK)
	if err != nil || res.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(res.Errors(), []string{"Login URL `/base/users/login` did not match `/users/login`."}) {
		t.Errorf("base mismatch = %v %v errs=%v", res, err, res.Errors())
	}
}

// Ports: Authentication/Authenticator/SessionAuthenticatorTest::testAuthenticateSuccessWithDirectCollection, Authentication/Authenticator/SessionAuthenticatorTest::testAuthenticateSuccessWithoutCollection, Authentication/Authenticator/SessionAuthenticatorTest::testAuthenticateSuccessWithoutCollectionButObject
func TestSessionAuthenticatorCollectionVariants(t *testing.T) {
	req := request("GET", "/", nil)
	req.Session().Write("Auth", map[string]any{"username": "mariano"})

	// Direct IdentifierCollection
	ids := basicPasswordIdentifier(map[string]any{"mariano": mariano()})
	a1 := authentication.NewSessionAuthenticator(ids, authentication.SessionAuthenticatorConfig{})
	if res, err := a1.Authenticate(req); err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("direct collection = %v %v", res, err)
	}

	// Without collection (nil identifier)
	a2 := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})
	if res, err := a2.Authenticate(req); err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("nil identifier = %v %v", res, err)
	}

	// Single identifier object directly
	pw := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver:       &recordingResolver{identity: mariano()},
		PasswordHasher: &recordingHasher{ok: true},
	})
	a3 := authentication.NewSessionAuthenticator(pw, authentication.SessionAuthenticatorConfig{})
	if res, err := a3.Authenticate(req); err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("direct identifier = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/SessionAuthenticatorTest::testImpersonate, Authentication/Authenticator/SessionAuthenticatorTest::testImpersonateAlreadyImpersonating, Authentication/Authenticator/SessionAuthenticatorTest::testIsImpersonating, Authentication/Authenticator/SessionAuthenticatorTest::testStopImpersonating, Authentication/Authenticator/SessionAuthenticatorTest::testStopImpersonatingNotImpersonating
func TestSessionAuthenticatorImpersonation(t *testing.T) {
	auth := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})
	impersonator := map[string]any{"username": "mariano"}
	impersonated := map[string]any{"username": "larry"}

	req := request("GET", "/", nil)
	resp := cakehttp.NewResponse()
	if auth.IsImpersonating(req) {
		t.Fatal("should not be impersonating initially")
	}

	// StopImpersonating when not impersonating is a no-op
	if _, _, err := auth.StopImpersonating(req, resp); err != nil {
		t.Fatal(err)
	}
	if req.Session().Check("Auth") {
		t.Error("StopImpersonating when not impersonating should not write Auth")
	}

	// Impersonate
	req, resp, err := auth.Impersonate(req, resp, impersonator, impersonated)
	if err != nil {
		t.Fatal(err)
	}
	if !auth.IsImpersonating(req) {
		t.Error("expected IsImpersonating true")
	}
	if !reflect.DeepEqual(req.Session().Read("Auth"), impersonated) || !reflect.DeepEqual(req.Session().Read("AuthImpersonate"), impersonator) {
		t.Errorf("session = Auth:%v Imp:%v", req.Session().Read("Auth"), req.Session().Read("AuthImpersonate"))
	}

	// Already impersonating fails
	if _, _, err := auth.Impersonate(req, resp, impersonator, impersonated); !errors.Is(err, authentication.ErrAlreadyImpersonating) {
		t.Errorf("already impersonating err = %v", err)
	}

	// StopImpersonating restores impersonator
	req, _, err = auth.StopImpersonating(req, resp)
	if err != nil {
		t.Fatal(err)
	}
	if auth.IsImpersonating(req) || !reflect.DeepEqual(req.Session().Read("Auth"), impersonator) {
		t.Errorf("after stop: imp=%v Auth=%v", auth.IsImpersonating(req), req.Session().Read("Auth"))
	}
}

// Ports: Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testAuthenticateSuccess, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testAuthenticateSuccessCustomFinder, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testAuthenticateFailure, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testVerifyByDatabaseFailure, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testPersistIdentity, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testClearIdentity
func TestPrimaryKeySessionAuthenticator(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := usersTable(t, kind, dsn)
		table.AddFinder("auth", func(q *orm.Query[AuthUser], _ ...any) (*orm.Query[AuthUser], error) {
			return q, nil
		})

		resolver := authentication.NewOrmResolver(table)
		tokID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
			TokenField: "id",
			DataField:  "key",
			Resolver:   resolver,
		})
		auth := authentication.NewPrimaryKeySessionAuthenticator(tokID, authentication.PrimaryKeySessionAuthenticatorConfig{})

		// Authenticate success
		req := request("GET", "/", nil)
		req.Session().Write("Auth", 1)
		res, err := auth.Authenticate(req)
		if err != nil || res.Status() != authentication.StatusSuccess {
			t.Fatalf("success = %v %v", res, err)
		}
		if u, ok := res.Data().(*AuthUser); !ok || u.Username != "mariano" {
			t.Errorf("user = %#v", res.Data())
		}

		// Authenticate success with custom finder
		customResolver := authentication.NewOrmResolver(table).WithFinder("auth")
		customID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
			TokenField: "id",
			DataField:  "key",
			Resolver:   customResolver,
		})
		authCustom := authentication.NewPrimaryKeySessionAuthenticator(customID, authentication.PrimaryKeySessionAuthenticatorConfig{})
		res, err = authCustom.Authenticate(req)
		if err != nil || res.Status() != authentication.StatusSuccess {
			t.Fatalf("custom finder = %v %v", res, err)
		}

		// Missing session key -> failure
		reqEmpty := request("GET", "/", nil)
		res, err = auth.Authenticate(reqEmpty)
		if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
			t.Errorf("empty session = %v %v", res, err)
		}

		// Unknown DB ID -> failure
		reqMissing := request("GET", "/", nil)
		reqMissing.Session().Write("Auth", 999)
		res, err = auth.Authenticate(reqMissing)
		if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
			t.Errorf("unknown id = %v %v", res, err)
		}

		// PersistIdentity writes only ID and does not overwrite existing session key
		reqPersist := request("GET", "/", nil)
		resp := cakehttp.NewResponse()
		reqPersist, resp, err = auth.PersistIdentity(reqPersist, resp, &AuthUser{ID: 1, Username: "mariano"})
		if err != nil {
			t.Fatal(err)
		}
		if got := reqPersist.Session().Read("Auth"); got != 1 {
			t.Errorf("persisted Auth = %#v, want 1", got)
		}
		_, _, err = auth.PersistIdentity(reqPersist, resp, &AuthUser{ID: 2, Username: "nate"})
		if err != nil {
			t.Fatal(err)
		}
		if got := reqPersist.Session().Read("Auth"); got != 1 {
			t.Errorf("existing Auth overwritten to %#v", got)
		}

		// ClearIdentity removes key and identity attribute
		reqPersist = reqPersist.WithAttribute("identity", authentication.NewIdentity(&AuthUser{ID: 1}, authentication.IdentityConfig{}))
		reqPersist, _, err = auth.ClearIdentity(reqPersist, resp)
		if err != nil {
			t.Fatal(err)
		}
		if reqPersist.Session().Check("Auth") {
			t.Error("Auth still in session after ClearIdentity")
		}
		if v, ok := reqPersist.Attribute("identity"); ok && v != nil {
			t.Errorf("identity attr = %v", v)
		}
	})
}

// Ports: Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testImpersonate, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testImpersonateAlreadyImpersonating, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testStopImpersonating, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testStopImpersonatingNotImpersonating, Authentication/Authenticator/PrimaryKeySessionAuthenticatorTest::testIsImpersonating
func TestPrimaryKeySessionImpersonation(t *testing.T) {
	tokID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
		TokenField: "id",
		DataField:  "key",
		Resolver:   &recordingResolver{},
	})
	auth := authentication.NewPrimaryKeySessionAuthenticator(tokID, authentication.PrimaryKeySessionAuthenticatorConfig{})

	req := request("GET", "/", nil)
	resp := cakehttp.NewResponse()
	if auth.IsImpersonating(req) {
		t.Fatal("should not be impersonating initially")
	}

	// Stop when not impersonating
	if _, _, err := auth.StopImpersonating(req, resp); err != nil {
		t.Fatal(err)
	}
	if req.Session().Check("Auth") {
		t.Error("StopImpersonating no-op should not write Auth")
	}

	// Impersonate writes IDs only
	impersonator := &AuthUser{ID: 123, Username: "mariano"}
	impersonated := &AuthUser{ID: 456, Username: "larry"}
	req, resp, err := auth.Impersonate(req, resp, impersonator, impersonated)
	if err != nil {
		t.Fatal(err)
	}
	if !auth.IsImpersonating(req) || req.Session().Read("AuthImpersonate") != 123 || req.Session().Read("Auth") != 456 {
		t.Errorf("impersonate session = Auth:%v Imp:%v", req.Session().Read("Auth"), req.Session().Read("AuthImpersonate"))
	}

	// Already impersonating
	if _, _, err := auth.Impersonate(req, resp, impersonator, impersonated); !errors.Is(err, authentication.ErrAlreadyImpersonating) {
		t.Errorf("already impersonating err = %v", err)
	}

	// Stop impersonating restores impersonator ID
	req, _, err = auth.StopImpersonating(req, resp)
	if err != nil {
		t.Fatal(err)
	}
	if auth.IsImpersonating(req) || req.Session().Read("Auth") != 123 {
		t.Errorf("after stop: imp=%v Auth=%v", auth.IsImpersonating(req), req.Session().Read("Auth"))
	}
}
