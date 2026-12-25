package authentication_test

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/golang-jwt/jwt/v5"
)

func tokenUserIdentifier(t *testing.T) *authentication.IdentifierCollection {
	t.Helper()
	resolver := &mapResolver{users: map[string]any{
		"mariano": &AuthUser{ID: 1, Username: "mariano", Password: "h:password"},
		"larry":   &AuthUser{ID: 3, Username: "larry", Password: "h:password"},
	}}
	tok := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
		TokenField: "username",
		Resolver:   resolver,
	})
	return authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Token", Identifier: tok})
}

type mapResolver struct {
	users map[string]any
}

func (m *mapResolver) Find(_ context.Context, conditions map[string]any, _ string) (any, error) {
	for _, v := range conditions {
		if s, ok := v.(string); ok {
			if u, found := m.users[s]; found {
				return u, nil
			}
		}
	}
	return nil, nil
}

// Ports: Authentication/Authenticator/TokenAuthenticatorTest::testAuthenticateViaHeaderToken, Authentication/Authenticator/TokenAuthenticatorTest::testViaQueryParamToken, Authentication/Authenticator/TokenAuthenticatorTest::testTokenPrefix, Authentication/Authenticator/TokenAuthenticatorTest::testWithoutQueryParamConfig, Authentication/Authenticator/TokenAuthenticatorTest::testWithoutHeaderConfig, Authentication/Authenticator/TokenAuthenticatorTest::testWithoutAnyConfig
func TestTokenAuthenticator(t *testing.T) {
	ids := tokenUserIdentifier(t)

	// Missing token when only queryParam configured
	req := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
	auth := authentication.NewTokenAuthenticator(ids, authentication.TokenAuthenticatorConfig{QueryParam: "token"})
	res, err := auth.Authenticate(req)
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("missing token = %v %v", res, err)
	}

	// Header token
	rHdr := httptest.NewRequest("GET", "/testpath", nil)
	rHdr.Header.Set("Token", "mariano")
	authHdr := authentication.NewTokenAuthenticator(ids, authentication.TokenAuthenticatorConfig{Header: "Token"})
	res, err = authHdr.Authenticate(cakehttp.NewServerRequest(rHdr))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("header token = %v %v", res, err)
	}

	// Query param valid and invalid
	res, err = auth.Authenticate(request("GET", "/testpath?token=mariano", nil))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("query valid = %v %v", res, err)
	}
	res, err = auth.Authenticate(request("GET", "/testpath?token=does-not-exist", nil))
	if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("query invalid = %v %v", res, err)
	}

	// Token prefixes: valid, custom, invalid, and prefix matching start of token
	for _, tc := range []struct {
		header, value, prefix string
		want                  authentication.Status
	}{
		{"Token", "identity mariano", "identity", authentication.StatusSuccess},
		{"X-Dipper-Auth", "dipper_mariano", "dipper_", authentication.StatusSuccess},
		{"Token", "bearer mariano", "identity", authentication.StatusFailureIdentityNotFound},
		{"X-Dipper-Auth", "mari mariano", "mari", authentication.StatusSuccess},
	} {
		r := httptest.NewRequest("GET", "/testpath", nil)
		r.Header.Set(tc.header, tc.value)
		a := authentication.NewTokenAuthenticator(ids, authentication.TokenAuthenticatorConfig{
			Header:      tc.header,
			TokenPrefix: tc.prefix,
		})
		res, err := a.Authenticate(cakehttp.NewServerRequest(r))
		if err != nil || res.Status() != tc.want {
			t.Errorf("prefix %q/%q = %v (%v), want %s", tc.prefix, tc.value, res.Status(), err, tc.want)
		}
	}

	// Without queryParam config, without header config, without any config
	blank := request("GET", "/", nil)
	for _, cfg := range []authentication.TokenAuthenticatorConfig{
		{Header: "Token"},
		{QueryParam: "token"},
		{},
	} {
		a := authentication.NewTokenAuthenticator(ids, cfg)
		res, err := a.Authenticate(blank)
		if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
			t.Errorf("cfg %+v = %v %v", cfg, res, err)
		}
	}
}

func basicPasswordIdentifier(users map[string]any) *authentication.IdentifierCollection {
	pw := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver:       &mapResolver{users: users},
		PasswordHasher: &checkingHasher{},
	})
	return authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Password", Identifier: pw})
}

// Ports: Authentication/Authenticator/HttpBasicAuthenticatorTest::testConstructor, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateNoData, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateNoUsername, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateNoPassword, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateInjection, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateSuccess
func TestHttpBasicAuthenticator(t *testing.T) {
	ids := basicPasswordIdentifier(map[string]any{
		"mariano": &AuthUser{ID: 1, Username: "mariano", Password: "h:password"},
	})

	// Constructor preserves config
	custom := authentication.NewHttpBasicAuthenticator(ids, authentication.HttpBasicAuthenticatorConfig{
		UsernameField: "user",
		PasswordField: "password",
	})
	if custom.Config().UsernameField != "user" || custom.Config().PasswordField != "password" {
		t.Errorf("config = %+v", custom.Config())
	}

	auth := authentication.NewHttpBasicAuthenticator(ids, authentication.HttpBasicAuthenticatorConfig{})

	// No data
	res, err := auth.Authenticate(request("GET", "/posts/index", nil))
	if err != nil || res.IsValid() || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("no data = %v %v", res, err)
	}

	// No username
	reqNoUser := authentication.WithServerParams(request("GET", "/posts/index", nil), map[string]string{"PHP_AUTH_PW": "foobar"})
	res, err = auth.Authenticate(reqNoUser)
	if err != nil || res.IsValid() || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("no username = %v %v", res, err)
	}

	// No password
	reqNoPass := authentication.WithServerParams(request("GET", "/posts/index", nil), map[string]string{"PHP_AUTH_USER": "mariano"})
	res, err = auth.Authenticate(reqNoPass)
	if err != nil || res.IsValid() || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("no password = %v %v", res, err)
	}

	// Injection attempt
	rInj := httptest.NewRequest("GET", "/posts/index", nil)
	rInj.SetBasicAuth("> 1", "' OR 1 = 1")
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rInj))
	if err != nil || res.IsValid() || res.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("injection = %v %v", res, err)
	}

	// Success via Authorization: Basic header
	rOK := httptest.NewRequest("GET", "/posts/index", nil)
	rOK.SetBasicAuth("mariano", "password")
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rOK))
	if err != nil || !res.IsValid() {
		t.Fatalf("success = %v %v", res, err)
	}
	if u, ok := res.Data().(*AuthUser); !ok || u.Username != "mariano" {
		t.Errorf("data = %#v", res.Data())
	}
}

// Ports: Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateUsernameZero, Authentication/Authenticator/HttpBasicAuthenticatorTest::testAuthenticateChallenge
func TestHttpBasicUsernameZeroAndChallenge(t *testing.T) {
	ids := basicPasswordIdentifier(map[string]any{
		"0": &AuthUser{ID: 1, Username: "0", Password: "h:password"},
	})
	auth := authentication.NewHttpBasicAuthenticator(ids, authentication.HttpBasicAuthenticatorConfig{})

	r := httptest.NewRequest("GET", "http://localhost/posts/index", nil)
	r.SetBasicAuth("0", "password")
	res, err := auth.Authenticate(cakehttp.NewServerRequest(r))
	if err != nil || !res.IsValid() {
		t.Fatalf("username '0' = %v %v", res, err)
	}
	if u, ok := res.Data().(*AuthUser); !ok || u.Username != "0" {
		t.Errorf("data = %#v", res.Data())
	}

	// Challenge
	req := authentication.WithServerParams(request("GET", "/posts/index", nil), map[string]string{"SERVER_NAME": "localhost"})
	err = auth.UnauthorizedChallenge(req)
	var authErr *authentication.AuthenticationRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected *AuthenticationRequiredError, got %v", err)
	}
	if authErr.Code != 401 || authErr.Headers.Get("WWW-Authenticate") != `Basic realm="localhost"` {
		t.Errorf("challenge = %d %v", authErr.Code, authErr.Headers)
	}
}

func makeTestDigestNonce(secret string, expires time.Time) string {
	expiryStr := strconv.FormatFloat(float64(expires.UnixNano())/1e9, 'f', 4, 64)
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(expiryStr + ":" + secret))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.StdEncoding.EncodeToString([]byte(expiryStr + ":" + sig))
}

func formatDigestHeader(data map[string]string) string {
	defaults := map[string]string{"username": "mariano", "realm": "localhost", "opaque": "123abc"}
	for k, v := range defaults {
		if _, ok := data[k]; !ok {
			data[k] = v
		}
	}
	return fmt.Sprintf(
		`Digest username="%s", realm="%s", nonce="%s", uri="%s", qop=%s, nc=%s, cnonce="%s", response="%s", opaque="%s"`,
		data["username"], data["realm"], data["nonce"], data["uri"], data["qop"], data["nc"], data["cnonce"], data["response"], data["opaque"],
	)
}

func newTestDigestAuth(t *testing.T) (*authentication.HttpDigestAuthenticator, string) {
	t.Helper()
	digestPass := authentication.DigestPassword("mariano", "cake", "localhost")
	ids := basicPasswordIdentifier(map[string]any{
		"mariano": &AuthUser{ID: 1, Username: "mariano", Password: digestPass},
	})
	auth, err := authentication.NewHttpDigestAuthenticator(ids, authentication.HttpDigestAuthenticatorConfig{
		Realm:  "localhost",
		Opaque: "123abc",
		Secret: "foo.bar",
	})
	if err != nil {
		t.Fatal(err)
	}
	return auth, digestPass
}

// Ports: Authentication/Authenticator/HttpDigestAuthenticatorTest::testConstructor, Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateNoData, Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateWrongUsername, Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateSuccess, Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateFailsOnBadNonce, Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateFailsNonceWithTooManyParts
func TestHttpDigestAuthenticate(t *testing.T) {
	auth, digestPass := newTestDigestAuth(t)

	// Constructor
	custom, err := authentication.NewHttpDigestAuthenticator(auth.Identifier(), authentication.HttpDigestAuthenticatorConfig{
		UsernameField: "user",
		PasswordField: "pass",
		Secret:        "foo.bar",
	})
	if err != nil {
		t.Fatal(err)
	}
	if custom.Config().UsernameField != "user" || custom.Config().PasswordField != "pass" {
		t.Errorf("config = %+v", custom.Config())
	}
	var _ authentication.StatelessAuthenticator = custom

	// No data
	res, err := auth.Authenticate(request("GET", "/posts/index", nil))
	if err != nil || res.IsValid() {
		t.Errorf("no data = %v %v", res, err)
	}

	// Wrong username
	wrongData := map[string]string{
		"username": "incorrect_user",
		"uri":      "/dir/index.html",
		"nonce":    makeTestDigestNonce("foo.bar", time.Now().Add(5*time.Minute)),
		"nc":       "00000001",
		"cnonce":   "0a4f113b",
		"qop":      "auth",
		"response": "6629fae49393a05397450978507c4ef1",
	}
	rWrong := httptest.NewRequest("GET", "http://localhost/posts/index", nil)
	rWrong.Header.Set("Authorization", formatDigestHeader(wrongData))
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rWrong))
	if err != nil || res.IsValid() {
		t.Errorf("wrong user = %v %v", res, err)
	}

	// Success
	okData := map[string]string{
		"username": "mariano",
		"uri":      "/dir/index.html",
		"nonce":    makeTestDigestNonce("foo.bar", time.Now().Add(5*time.Minute)),
		"nc":       "1",
		"cnonce":   "123",
		"qop":      "auth",
	}
	okData["response"] = auth.GenerateResponseHash(okData, digestPass, "GET")
	rOK := httptest.NewRequest("GET", "http://localhost/dir/index.html", nil)
	rOK.Header.Set("Authorization", formatDigestHeader(okData))
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rOK))
	if err != nil || !res.IsValid() {
		t.Fatalf("success = %v %v", res, err)
	}
	if u, ok := res.Data().(*AuthUser); !ok || u.Username != "mariano" {
		t.Errorf("data = %#v", res.Data())
	}

	// Bad nonce
	badNonce := map[string]string{
		"username": "mariano",
		"uri":      "/dir/index.html",
		"nonce":    "notbase64data",
		"nc":       "1",
		"cnonce":   "123",
		"qop":      "auth",
	}
	badNonce["response"] = auth.GenerateResponseHash(badNonce, digestPass, "GET")
	rBad := httptest.NewRequest("GET", "http://localhost/dir/index.html", nil)
	rBad.Header.Set("Authorization", formatDigestHeader(badNonce))
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rBad))
	if err != nil || res.IsValid() {
		t.Errorf("bad nonce = %v %v", res, err)
	}

	// Nonce with too many parts
	manyParts := map[string]string{
		"username": "mariano",
		"uri":      "/dir/index.html",
		"nonce":    base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%d:lol:lol", time.Now().Unix()))),
		"nc":       "1",
		"cnonce":   "123",
		"qop":      "auth",
	}
	manyParts["response"] = auth.GenerateResponseHash(manyParts, digestPass, "GET")
	rMany := httptest.NewRequest("GET", "http://localhost/dir/index.html", nil)
	rMany.Header.Set("Authorization", formatDigestHeader(manyParts))
	res, err = auth.Authenticate(cakehttp.NewServerRequest(rMany))
	if err != nil || res.IsValid() {
		t.Errorf("too many parts = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/HttpDigestAuthenticatorTest::testAuthenticateFailsOnStaleNonce, Authentication/Authenticator/HttpDigestAuthenticatorTest::testUnauthorizedChallenge, Authentication/Authenticator/HttpDigestAuthenticatorTest::testUnauthorizedFailReChallenge, Authentication/Authenticator/HttpDigestAuthenticatorTest::testUnauthorizedChallengeIncludesStaleAttributeOnStaleNonce, Authentication/Authenticator/HttpDigestAuthenticatorTest::testPassword
func TestHttpDigestStaleAndChallenge(t *testing.T) {
	auth, digestPass := newTestDigestAuth(t)

	// Stale nonce fails Authenticate
	staleData := map[string]string{
		"username": "mariano",
		"uri":      "/dir/index.html",
		"nonce":    makeTestDigestNonce("foo.bar", time.Now().Add(-10*time.Minute)),
		"nc":       "1",
		"cnonce":   "123",
		"qop":      "auth",
	}
	staleData["response"] = auth.GenerateResponseHash(staleData, digestPass, "GET")
	reqStale := authentication.WithServerParams(request("GET", "/posts/index", nil), map[string]string{
		"PHP_AUTH_DIGEST": formatDigestHeader(staleData),
	})
	res, err := auth.Authenticate(reqStale)
	if err != nil || res.IsValid() {
		t.Errorf("stale nonce = %v %v", res, err)
	}

	// UnauthorizedChallenge without credentials
	pattern := regexp.MustCompile(`^Digest realm="localhost",qop="auth",nonce="[A-Za-z0-9+/=]+",opaque="123abc"$`)
	err = auth.UnauthorizedChallenge(request("GET", "/posts/index", nil))
	var authErr *authentication.AuthenticationRequiredError
	if !errors.As(err, &authErr) || authErr.Code != 401 || !pattern.MatchString(authErr.Headers.Get("WWW-Authenticate")) {
		t.Errorf("challenge = %v", err)
	}

	// Re-challenge with valid nonce (no stale=true)
	freshData := map[string]string{
		"username": "mariano",
		"uri":      "/dir/index.html",
		"nonce":    makeTestDigestNonce("foo.bar", time.Now().Add(5*time.Minute)),
		"nc":       "1",
		"cnonce":   "abc123",
		"qop":      "auth",
		"response": "6629fae49393a05397450978507c4ef1",
	}
	reqFresh := authentication.WithServerParams(request("GET", "/posts/index", nil), map[string]string{
		"PHP_AUTH_DIGEST": formatDigestHeader(freshData),
	})
	err = auth.UnauthorizedChallenge(reqFresh)
	authErr = nil
	if !errors.As(err, &authErr) || authErr.Code != 401 || !pattern.MatchString(authErr.Headers.Get("WWW-Authenticate")) {
		t.Errorf("re-challenge = %v", err)
	}

	// Challenge with stale nonce includes stale=true
	err = auth.UnauthorizedChallenge(reqStale)
	authErr = nil
	if !errors.As(err, &authErr) || !strings.Contains(authErr.Headers.Get("WWW-Authenticate"), "stale=true") {
		t.Errorf("stale challenge = %v", err)
	}

	// DigestPassword matches md5(username:realm:password)
	gotPass := authentication.DigestPassword("mark", "password", "localhost")
	sum := md5.Sum([]byte("mark:localhost:password"))
	if want := hex.EncodeToString(sum[:]); gotPass != want {
		t.Errorf("DigestPassword = %q, want %q", gotPass, want)
	}
}

// Ports: Authentication/Authenticator/HttpDigestAuthenticatorTest::testParseAuthData, Authentication/Authenticator/HttpDigestAuthenticatorTest::testParseAuthDataFullUri, Authentication/Authenticator/HttpDigestAuthenticatorTest::testParseAuthEmailAddress
func TestHttpDigestParseAuthData(t *testing.T) {
	auth, _ := newTestDigestAuth(t)

	digest := `Digest username="Mufasa",
		realm="testrealm@host.com",
		nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093",
		uri="/dir/index.html?query=string&value=some%20value",
		qop=auth,
		nc=00000001,
		cnonce="0a4f113b",
		response="6629fae49393a05397450978507c4ef1",
		opaque="5ccc069c403ebaf9f0171e9517f40e41"`
	want := map[string]string{
		"username": "Mufasa",
		"realm":    "testrealm@host.com",
		"nonce":    "dcd98b7102dd2f0e8b11d0f600bfb0c093",
		"uri":      "/dir/index.html?query=string&value=some%20value",
		"qop":      "auth",
		"nc":       "00000001",
		"cnonce":   "0a4f113b",
		"response": "6629fae49393a05397450978507c4ef1",
		"opaque":   "5ccc069c403ebaf9f0171e9517f40e41",
	}
	if got := auth.ParseAuthData(digest); !reflect.DeepEqual(got, want) {
		t.Errorf("ParseAuthData = %v, want %v", got, want)
	}
	if got := auth.ParseAuthData(""); got != nil {
		t.Errorf("empty ParseAuthData = %v, want nil", got)
	}

	// Full URI
	fullURI := `Digest username="admin", realm="192.168.0.2", nonce="53a7f9b83f61b",
		uri="http://192.168.0.2/pvcollection/sites/pull/HFD%200001.json#fragment",
		qop=auth, nc=00000001, cnonce="b85ff144e496e6e18d1c73020566ea3b",
		response="5894f5d9cd41d012bac09eeb89d2ddf2", opaque="6f65e91667cf98dd13464deaf2739fde"`
	if got := auth.ParseAuthData(fullURI); got["uri"] != "http://192.168.0.2/pvcollection/sites/pull/HFD%200001.json#fragment" {
		t.Errorf("full URI = %v", got)
	}

	// Email address username
	emailDigest := `Digest username="mark@example.com", realm="testrealm@host.com",
		nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", uri="/dir/index.html",
		qop=auth, nc=00000001, cnonce="0a4f113b",
		response="6629fae49393a05397450978507c4ef1", opaque="5ccc069c403ebaf9f0171e9517f40e41"`
	if got := auth.ParseAuthData(emailDigest); got["username"] != "mark@example.com" {
		t.Errorf("email username = %v", got)
	}
}

func signHS256(t *testing.T, claims jwt.MapClaims, secret string) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Ports: Authentication/Authenticator/JwtAuthenticatorTest::testAuthenticateViaHeaderToken, Authentication/Authenticator/JwtAuthenticatorTest::testAuthenticateViaQueryParamToken, Authentication/Authenticator/JwtAuthenticatorTest::testAuthenticationViaIdentifierAndSubject, Authentication/Authenticator/JwtAuthenticatorTest::testAuthenticateInvalidPayloadEmpty, Authentication/Authenticator/JwtAuthenticatorTest::testAuthenticateInvalidPayloadNotAnObject, Authentication/Authenticator/JwtAuthenticatorTest::testInvalidToken
func TestJwtAuthenticator(t *testing.T) {
	claims := jwt.MapClaims{
		"subjectId": 3,
		"id":        3,
		"username":  "larry",
		"firstname": "larry",
	}
	token := signHS256(t, claims, "secretKey")

	// Header token
	rHdr := httptest.NewRequest("GET", "/", nil)
	rHdr.Header.Set("Authorization", "Bearer "+token)
	auth, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{
		SecretKey:  "secretKey",
		SubjectKey: "subjectId",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := auth.Authenticate(cakehttp.NewServerRequest(rHdr))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Fatalf("header JWT = %v %v", res, err)
	}
	if m, ok := res.Data().(map[string]any); !ok || m["username"] != "larry" {
		t.Errorf("data = %#v", res.Data())
	}

	// Query param token
	authQ, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{
		SecretKey:  "secretKey",
		SubjectKey: "subjectId",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = authQ.Authenticate(request("GET", "/?token="+token, nil))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Fatalf("query JWT = %v %v", res, err)
	}

	// Via identifier and subject (UseIdentifier: true)
	resolver := &recordingResolver{identity: map[string]any{
		"subjectId": 3, "id": 3, "username": "larry", "firstname": "larry",
	}}
	subID := authentication.NewJwtSubjectIdentifier(authentication.JwtSubjectIdentifierConfig{
		TokenField: "id",
		DataField:  "subjectId",
		Resolver:   resolver,
	})
	authSub, err := authentication.NewJwtAuthenticator(subID, authentication.JwtAuthenticatorConfig{
		SecretKey:     "secretKey",
		UseIdentifier: true,
		SubjectKey:    "subjectId",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = authSub.Authenticate(request("GET", "/?token="+token, nil))
	if err != nil || res.Status() != authentication.StatusSuccess || resolver.conditions["id"] != "3" {
		t.Fatalf("subject JWT = %v %v conds=%v", res, err, resolver.conditions)
	}

	// Empty payload (missing subject key)
	emptyTok := signHS256(t, jwt.MapClaims{}, "secretKey")
	authEmpty, _ := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{SecretKey: "secretKey"})
	res, err = authEmpty.Authenticate(request("GET", "/?token="+emptyTok, nil))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing || res.Data() != nil {
		t.Errorf("empty payload = %v %v", res, err)
	}

	// Missing token / non-object payload
	authNone, _ := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{SecretKey: "secretKey"})
	res, err = authNone.Authenticate(request("GET", "/", nil))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid || res.Data() != nil {
		t.Errorf("no token = %v %v", res, err)
	}

	// Invalid token string
	authBad, _ := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{SecretKey: "secretKey"})
	res, err = authBad.Authenticate(request("GET", "/?token=should-cause-an-error", nil))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid || res.Data() != nil || len(res.Errors()) == 0 {
		t.Errorf("invalid token = %v %v errs=%v", res, err, res.Errors())
	}

	// DisableQueryParam + RequirePrefix lockdown
	authLocked, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{
		SecretKey:         "secretKey",
		SubjectKey:        "subjectId",
		DisableQueryParam: true,
		RequirePrefix:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := authLocked.Authenticate(request("GET", "/?token="+token, nil)); err != nil || res.IsValid() {
		t.Errorf("DisableQueryParam accepted ?token=: %v %v", res, err)
	}
	rBare := httptest.NewRequest("GET", "/", nil)
	rBare.Header.Set("Authorization", token)
	if res, err := authLocked.Authenticate(cakehttp.NewServerRequest(rBare)); err != nil || res.IsValid() {
		t.Errorf("RequirePrefix accepted bare JWT: %v %v", res, err)
	}
	rConcat := httptest.NewRequest("GET", "/", nil)
	rConcat.Header.Set("Authorization", "Bearer"+token)
	if res, err := authLocked.Authenticate(cakehttp.NewServerRequest(rConcat)); err != nil || res.IsValid() {
		t.Errorf("RequirePrefix accepted concatenated BearerXYZ: %v %v", res, err)
	}
	rValid := httptest.NewRequest("GET", "/", nil)
	rValid.Header.Set("Authorization", "Bearer "+token)
	if res, err := authLocked.Authenticate(cakehttp.NewServerRequest(rValid)); err != nil || !res.IsValid() {
		t.Errorf("RequirePrefix rejected valid Bearer JWT: %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/JwtAuthenticatorTest::testGetPayloadHS256, Authentication/Authenticator/JwtAuthenticatorTest::testGetPayloadRS256
func TestJwtAuthenticatorPayloadHS256AndRS256(t *testing.T) {
	claims := jwt.MapClaims{
		"subjectId": float64(3),
		"id":        float64(3),
		"username":  "larry",
		"firstname": "larry",
	}
	tokHS := signHS256(t, claims, "secretKey")

	// HS256 GetPayload
	authHS, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{SecretKey: "secretKey"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := authHS.Payload(); err != nil || p != nil {
		t.Fatalf("initial payload = %v %v", p, err)
	}
	_, _ = authHS.Authenticate(request("GET", "/?token="+tokHS, nil))
	gotHS, err := authHS.Payload()
	if err != nil || gotHS["username"] != "larry" || gotHS["subjectId"] != float64(3) {
		t.Errorf("HS256 payload = %v %v", gotHS, err)
	}

	// RS256 with JWKS
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "jwk1"
	tokRS, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	jwksJSON, err := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": "jwk1",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.E)).Bytes()),
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	authRS, err := authentication.NewJwtAuthenticator(nil, authentication.JwtAuthenticatorConfig{
		JWKS: jwksJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := authRS.Payload(); err != nil || p != nil {
		t.Fatalf("initial RS256 payload = %v %v", p, err)
	}
	_, _ = authRS.Authenticate(request("GET", "/?token="+tokRS, nil))
	gotRS, err := authRS.Payload()
	if err != nil || gotRS["username"] != "larry" || gotRS["id"] != float64(3) {
		t.Errorf("RS256 payload = %v %v", gotRS, err)
	}
}
