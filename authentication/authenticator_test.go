package authentication_test

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
)

// request returns a request for target with body as its parsed form.
func request(method, target string, body map[string]any) *cakehttp.ServerRequest {
	req := cakehttp.NewServerRequest(httptest.NewRequest(method, target, nil))
	if body != nil {
		req = req.WithParsedBody(body)
	}
	return req
}

// Ports: Authentication/Authenticator/ResultTest::testConstructorEmptyData, Authentication/Authenticator/ResultTest::testIsValid, Authentication/Authenticator/ResultTest::testGetCode, Authentication/Authenticator/ResultTest::testGetIdentity, Authentication/Authenticator/ResultTest::testGetIdentityArray, Authentication/Authenticator/ResultTest::testGetErrors
// A result says whether the login worked and carries the identity or the
// reasons; a success without an identity is a programming error.
func TestResult(t *testing.T) {
	func() {
		defer func() {
			if recover() == nil {
				t.Error("success without data did not panic")
			}
		}()
		authentication.NewResult(nil, authentication.StatusSuccess)
	}()
	for _, s := range []authentication.Status{authentication.StatusFailureCredentialsInvalid, authentication.StatusFailureCredentialsMissing,
		authentication.StatusFailureIdentityNotFound, authentication.StatusFailureOther} {
		r := authentication.NewResult(nil, s)
		if r.IsValid() || r.Status() != s || r.Data() != nil {
			t.Errorf("%s: valid %v status %s", s, r.IsValid(), r.Status())
		}
	}
	entity := &AuthUser{ID: 1, Username: "florian"}
	r := authentication.NewResult(entity, authentication.StatusSuccess)
	if !r.IsValid() || r.Data() != entity || r.Status() != "SUCCESS" {
		t.Errorf("success: %v %v", r.IsValid(), r.Data())
	}
	data := map[string]any{"user": "florian"}
	if got := authentication.NewResult(data, authentication.StatusSuccess).Data(); !reflect.DeepEqual(got, data) {
		t.Errorf("map data = %v", got)
	}
	errs := []string{"Out of coffee!", "Out of beer!"}
	if got := authentication.NewResult(entity, authentication.StatusFailureOther, errs...).Errors(); !reflect.DeepEqual(got, errs) {
		t.Errorf("errors = %v", got)
	}
}

// Ports: Authentication/IdentityTest::testGetIdentifier, Authentication/IdentityTest::testFieldMapping, Authentication/IdentityTest::testGetOriginalData, Authentication/IdentityTest::testBuildArray
// An identity reads fields from an entity or from session data, with
// renamed fields, and gives back what it wraps.
func TestIdentity(t *testing.T) {
	data := map[string]any{"id": 1, "first_name": "florian", "mail": "info@cakephp.org"}
	id := authentication.NewIdentity(data, authentication.IdentityConfig{FieldMap: map[string]string{"username": "first_name", "email": "mail"}})
	if id.Identifier() != 1 || id.Get("username") != "florian" || id.Get("first_name") != "florian" || id.Get("email") != "info@cakephp.org" || id.Get("missing") != nil {
		t.Errorf("identity fields: %v %v %v", id.Identifier(), id.Get("username"), id.Get("missing"))
	}
	if !reflect.DeepEqual(id.OriginalData(), data) {
		t.Errorf("original = %v", id.OriginalData())
	}
	entity := &AuthUser{ID: 7, Username: "florian"}
	eid := authentication.NewIdentity(entity, authentication.IdentityConfig{FieldMap: map[string]string{"id": "username"}})
	if eid.Identifier() != "florian" || eid.Get("id") != "florian" || eid.OriginalData() != entity {
		t.Errorf("entity identity: %v", eid.Identifier())
	}
	if got := authentication.NewIdentity(entity, authentication.IdentityConfig{}).Get("username"); got != "florian" {
		t.Errorf("entity field = %v", got)
	}
}

// Ports: Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckSimple, Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckArray, Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckFailure, Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckFull, Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckRegexp
// The login form is checked only at its own URL, given as paths, full URLs
// or patterns; elsewhere the posted fields are ignored.
func TestDefaultURLChecker(t *testing.T) {
	c := authentication.DefaultURLChecker{}
	req := request("GET", "/users/login", nil)
	if !c.Check(req, []string{"/users/login"}, authentication.URLCheckOptions{}) {
		t.Error("simple")
	}
	if !c.Check(req, []string{"/users/login", "/admin/login"}, authentication.URLCheckOptions{}) {
		t.Error("array")
	}
	if !c.Check(request("GET", "/admin/login", nil), []string{"/users/login", "/admin/login"}, authentication.URLCheckOptions{}) {
		t.Error("array second")
	}
	if c.Check(request("GET", "/users/does-not-match", nil), []string{"/users/login", "/admin/login"}, authentication.URLCheckOptions{}) {
		t.Error("failure matched")
	}
	if !c.Check(req, nil, authentication.URLCheckOptions{}) {
		t.Error("no login URLs accept any URL")
	}
	if !c.Check(req, []string{"http://example.com/users/login"}, authentication.URLCheckOptions{CheckFullURL: true}) {
		t.Error("full")
	}
	if !c.Check(request("GET", "/en/users/login", nil), []string{`^/[a-z]{2}/users/login/?$`}, authentication.URLCheckOptions{UseRegex: true}) {
		t.Error("regexp")
	}
	if c.Check(req, []string{`(`}, authentication.URLCheckOptions{UseRegex: true}) {
		t.Error("an invalid pattern matched")
	}
}

// formAuth returns a Form authenticator over a recording resolver holding
// mariano, whose password is "password".
func formAuth(config authentication.FormAuthenticatorConfig) (*authentication.FormAuthenticator, *recordingResolver) {
	resolver := &recordingResolver{identity: map[string]any{"username": "mariano", "password": "h:password"}}
	hasher := &checkingHasher{}
	fields := []string{config.UsernameField}
	if fields[0] == "" {
		fields = nil
	}
	id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver, PasswordHasher: hasher, UsernameFields: fields})
	return authentication.NewFormAuthenticator(id, config), resolver
}

// checkingHasher accepts a password p for the hash "h:p".
type checkingHasher struct{}

func (checkingHasher) Hash(p string) (string, error) { return "h:" + p, nil }
func (checkingHasher) Check(p, hash string) bool     { return hash == "h:"+p }
func (checkingHasher) NeedsRehash(string) bool       { return false }

// Ports: Authentication/Authenticator/FormAuthenticatorTest::testAuthenticate, Authentication/Authenticator/FormAuthenticatorTest::testCredentialsNotPresent, Authentication/Authenticator/FormAuthenticatorTest::testCredentialsEmpty, Authentication/Authenticator/FormAuthenticatorTest::testIdentityNotFound, Authentication/Authenticator/FormAuthenticatorTest::testAuthenticateValidData, Authentication/Authenticator/FormAuthenticatorTest::testAuthenticateCustomFields
// The login form succeeds only with both fields as non-empty strings and
// credentials the identifier accepts; anything else is a failure result,
// not an error, so the page can say why.
func TestFormAuthenticator(t *testing.T) {
	form, _ := formAuth(authentication.FormAuthenticatorConfig{})
	ok := map[string]any{"username": "mariano", "password": "password"}
	for _, tc := range []struct {
		body map[string]any
		want authentication.Status
	}{
		{ok, authentication.StatusSuccess},
		{map[string]any{}, authentication.StatusFailureCredentialsMissing},
		{map[string]any{"username": "", "password": ""}, authentication.StatusFailureCredentialsMissing},
		{map[string]any{"username": []any{"x"}, "password": "password"}, authentication.StatusFailureCredentialsMissing},
		{map[string]any{"username": "mariano", "password": "wrong"}, authentication.StatusFailureIdentityNotFound},
		{map[string]any{"username": "mariano", "password": "password", "extra": "x"}, authentication.StatusSuccess},
	} {
		r, err := form.Authenticate(request("POST", "/users/login", tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if r.Status() != tc.want {
			t.Errorf("%v: %s, want %s", tc.body, r.Status(), tc.want)
		}
	}
	if r, _ := form.Authenticate(request("POST", "/", map[string]any{})); !reflect.DeepEqual(r.Errors(), []string{"Login credentials not found"}) {
		t.Errorf("missing errors = %v", r.Errors())
	}
	custom, resolver := formAuth(authentication.FormAuthenticatorConfig{UsernameField: "email", PasswordField: "secret"})
	r, _ := custom.Authenticate(request("POST", "/users/login", map[string]any{"email": "mariano@cakephp.org", "secret": "password"}))
	if !r.IsValid() || resolver.conditions["email"] != "mariano@cakephp.org" {
		t.Errorf("custom fields: %s %v", r.Status(), resolver.conditions)
	}
}

// Ports: Authentication/Authenticator/FormAuthenticatorTest::testSingleLoginUrlMismatch, Authentication/Authenticator/FormAuthenticatorTest::testSingleLoginUrlSuccess, Authentication/Authenticator/FormAuthenticatorTest::testMultipleLoginUrlMismatch, Authentication/Authenticator/FormAuthenticatorTest::testMultipleLoginUrlSuccess, Authentication/Authenticator/FormAuthenticatorTest::testRegexLoginUrlSuccess, Authentication/Authenticator/FormAuthenticatorTest::testFullRegexLoginUrlSuccess
// Credentials posted anywhere but the login URLs are ignored, and the
// failure says which URLs were expected.
func TestFormAuthenticatorLoginURL(t *testing.T) {
	body := map[string]any{"username": "mariano", "password": "password"}
	single, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{"/users/login"}})
	r, _ := single.Authenticate(request("POST", "/users/does-not-match", body))
	if r.Status() != authentication.StatusFailureOther || !reflect.DeepEqual(r.Errors(), []string{"Login URL `/users/does-not-match` did not match `/users/login`."}) {
		t.Errorf("single mismatch: %s %v", r.Status(), r.Errors())
	}
	if r, _ := single.Authenticate(request("POST", "/users/login", body)); !r.IsValid() {
		t.Errorf("single success: %s", r.Status())
	}
	multi, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{"/en/users/login", "/de/users/login"}})
	r, _ = multi.Authenticate(request("POST", "/users/does-not-match", body))
	if !reflect.DeepEqual(r.Errors(), []string{"Login URL `/users/does-not-match` did not match `/en/users/login` or `/de/users/login`."}) {
		t.Errorf("multiple mismatch: %v", r.Errors())
	}
	if r, _ := multi.Authenticate(request("POST", "/de/users/login", body)); !r.IsValid() {
		t.Errorf("multiple success: %s", r.Status())
	}
	regex, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{`^/[a-z]{2}/users/login/?$`}, URLCheckOptions: authentication.URLCheckOptions{UseRegex: true}})
	if r, _ := regex.Authenticate(request("POST", "/de/users/login", body)); !r.IsValid() {
		t.Errorf("regex: %s", r.Status())
	}
	full, _ := formAuth(authentication.FormAuthenticatorConfig{LoginURL: []string{`^https?://example\.com/[a-z]{2}/users/login/?$`},
		URLCheckOptions: authentication.URLCheckOptions{UseRegex: true, CheckFullURL: true}})
	if r, _ := full.Authenticate(request("POST", "http://example.com/de/users/login", body)); !r.IsValid() {
		t.Errorf("full regex: %s %v", r.Status(), r.Errors())
	}
}

// Ports: Authentication/Authenticator/SessionAuthenticatorTest::testAuthenticateSuccess, Authentication/Authenticator/SessionAuthenticatorTest::testAuthenticateFailure, Authentication/Authenticator/SessionAuthenticatorTest::testVerifyByDatabaseSuccess, Authentication/Authenticator/SessionAuthenticatorTest::testVerifyByDatabaseFailure
// A login is remembered in the session; with Identify the stored user is
// looked up again, so a user deleted since is no longer logged in.
func TestSessionAuthenticator(t *testing.T) {
	req := request("GET", "/", nil)
	auth := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})
	if r, _ := auth.Authenticate(req); r.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("empty session: %s", r.Status())
	}
	user := map[string]any{"username": "mariano", "password": "h:password"}
	req.Session().Write("Auth", user)
	if r, _ := auth.Authenticate(req); !r.IsValid() || !reflect.DeepEqual(r.Data(), user) {
		t.Errorf("session user: %s %v", r.Status(), r.Data())
	}
	resolver := &recordingResolver{identity: user}
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver})
	verify := authentication.NewSessionAuthenticator(identifier, authentication.SessionAuthenticatorConfig{Identify: true})
	if r, _ := verify.Authenticate(req); !r.IsValid() || resolver.conditions["username"] != "mariano" {
		t.Errorf("verify success: %s %v", r.Status(), resolver.conditions)
	}
	resolver.identity = nil
	if r, _ := verify.Authenticate(req); r.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("verify failure: %s", r.Status())
	}
}

// Ports: Authentication/Authenticator/SessionAuthenticatorTest::testPersistIdentity, Authentication/Authenticator/SessionAuthenticatorTest::testClearIdentity
// Logging in stores the identity once under a new session id; logging out
// removes it, renews the id and drops the identity from the request.
func TestSessionAuthenticatorPersistAndClear(t *testing.T) {
	req := requestWithSession(t)
	auth := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})
	user := map[string]any{"username": "florian"}
	before := req.Session().ID()
	if _, _, err := auth.PersistIdentity(req, cakehttp.NewResponse(), user); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req.Session().Read("Auth"), user) {
		t.Errorf("Auth = %v", req.Session().Read("Auth"))
	}
	if loggedIn := req.Session().ID(); loggedIn == before || loggedIn == "" {
		t.Errorf("persisting kept the session id %q", loggedIn)
	}
	// The store keeps an identified session when it has to evict (SEC-04).
	if !req.Session().Identified() {
		t.Error("the logged-in session is not marked identified")
	}
	if _, _, err := auth.PersistIdentity(req, cakehttp.NewResponse(), map[string]any{"username": "other"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req.Session().Read("Auth"), user) {
		t.Error("a stored identity was replaced")
	}
	req = req.WithAttribute("identity", "x")
	loggedIn := req.Session().ID()
	out, _, err := auth.ClearIdentity(req, cakehttp.NewResponse())
	if err != nil {
		t.Fatal(err)
	}
	if req.Session().ID() == loggedIn {
		t.Error("clearing kept the session id")
	}
	if req.Session().Check("Auth") {
		t.Error("identity still in the session")
	}
	if req.Session().Identified() {
		t.Error("the logged-out session is still marked identified")
	}
	if _, ok := out.Attribute("identity"); ok {
		t.Error("identity attribute kept")
	}
}

// With Identify the stored user is looked up by the fields read back from
// the session, where numbers are float64: the id 1000000 must reach the
// identifier as "1000000", not as fmt's "1e+06", or a user whose id has
// seven digits is logged out on every request (REV-5).
func TestSessionAuthenticatorIdentifyLargeID(t *testing.T) {
	req := request("GET", "/", nil)
	req.Session().Write("Auth", map[string]any{"id": float64(1000000), "username": "mariano"})
	resolver := &recordingResolver{identity: map[string]any{"id": 1000000, "username": "mariano"}}
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver})
	auth := authentication.NewSessionAuthenticator(identifier, authentication.SessionAuthenticatorConfig{
		Identify: true,
		Fields:   map[string]string{"username": "id"},
	})
	r, err := auth.Authenticate(req)
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsValid() || resolver.conditions["username"] != "1000000" {
		t.Errorf("identify by id: %s, conditions %v", r.Status(), resolver.conditions)
	}
}
