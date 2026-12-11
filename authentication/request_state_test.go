package authentication_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
)

// A Service and a PasswordIdentifier keep one request's result. A
// ServiceProvider that hands the same one to concurrent requests would let
// one visitor see another's identity, so the middleware refuses every
// request after the first that uses it (REV-11). Run with -race.
func TestMiddlewareRefusesSharedService(t *testing.T) {
	shared := newService(authentication.ServiceConfig{})
	mw := authentication.NewMiddleware(fixed(shared))
	var (
		wg               sync.WaitGroup
		mu               sync.Mutex
		served, refused  int
		identitiesLeaked int
	)
	for range 8 {
		wg.Go(func() {
			_, err := mw.Process(request("GET", "/", nil), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
				if id, _ := r.Attribute("identity"); id != nil {
					mu.Lock()
					identitiesLeaked++
					mu.Unlock()
				}
				return cakehttp.NewResponse(), nil
			}))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				served++
			case errors.Is(err, authentication.ErrServiceReused):
				refused++
			default:
				t.Errorf("unexpected error %v", err)
			}
		})
	}
	wg.Wait()
	if served != 1 || refused != 7 || identitiesLeaked != 0 {
		t.Errorf("served %d, refused %d, identities seen %d", served, refused, identitiesLeaked)
	}

	// A new Service around a shared identifier is refused as well; one
	// identifier used by two authenticators of one service is fine.
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: &recordingResolver{}, PasswordHasher: checkingHasher{}})
	provider := func(*cakehttp.ServerRequest) *authentication.Service {
		return authentication.NewService(authentication.ServiceConfig{}).
			AddAuthenticator(authentication.NewSessionAuthenticator(identifier, authentication.SessionAuthenticatorConfig{})).
			AddAuthenticator(authentication.NewFormAuthenticator(identifier, authentication.FormAuthenticatorConfig{}))
	}
	ok := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) { return cakehttp.NewResponse(), nil })
	mw = authentication.NewMiddleware(provider)
	if _, err := mw.Process(request("GET", "/", nil), ok); err != nil {
		t.Fatalf("first request: %v", err)
	}
	if _, err := mw.Process(request("GET", "/", nil), ok); !errors.Is(err, authentication.ErrServiceReused) {
		t.Errorf("shared identifier: %v", err)
	}
}

type silentAuthenticator struct{}

func (silentAuthenticator) Authenticate(*cakehttp.ServerRequest) (*authentication.Result, error) {
	return nil, nil //nolint:nilnil // the broken authenticator under test
}
func (silentAuthenticator) Identifier() authentication.Identifier { return nil }

// An authenticator that returns neither a result nor an error is a bug
// in it; the service reports it instead of panicking on the nil result.
func TestServiceAuthenticatorWithoutResult(t *testing.T) {
	s := authentication.NewService(authentication.ServiceConfig{}).AddAuthenticator(silentAuthenticator{})
	if _, err := s.Authenticate(request("GET", "/", nil)); !errors.Is(err, authentication.ErrNoResult) {
		t.Errorf("err = %v", err)
	}
}

// Success needs identity data, and PHP's empty() decides what is empty:
// "", "0", false and 0 are not a user, and neither is session data false.
func TestResultEmptyScalars(t *testing.T) {
	for _, data := range []any{"", "0", false, 0, 0.0, int64(0), []any{}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("success with %#v did not panic", data)
				}
			}()
			authentication.NewResult(data, authentication.StatusSuccess)
		}()
	}
	if r := authentication.NewResult("x", authentication.StatusSuccess); r.Data() != "x" {
		t.Errorf("data = %v", r.Data())
	}
	for _, stored := range []any{false, "", 0} {
		req := request("GET", "/", nil)
		req.Session().Write("Auth", stored)
		r, err := authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{}).Authenticate(req)
		if err != nil {
			t.Fatal(err)
		}
		if r.IsValid() || r.Status() != authentication.StatusFailureIdentityNotFound {
			t.Errorf("session %#v: %v", stored, r.Status())
		}
	}
}

// A login URL pattern is configuration: an invalid one is reported when
// the authenticator is built, not ignored on every request.
func TestFormAuthenticatorInvalidPatternPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "invalid login URL pattern") {
			t.Errorf("recovered %v", r)
		}
	}()
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: &recordingResolver{}})
	authentication.NewFormAuthenticator(identifier, authentication.FormAuthenticatorConfig{
		LoginURL:        []string{`(`},
		URLCheckOptions: authentication.URLCheckOptions{UseRegex: true},
	})
}

// The URL checker compares the path as the client sent it, encoded, as
// PSR-7's getPath does: "/users%2Flogin" is not "/users/login".
func TestURLCheckerComparesEncodedPath(t *testing.T) {
	c := authentication.DefaultURLChecker{}
	if !c.Check(request("GET", "/users/log%20in", nil), []string{"/users/log%20in"}, authentication.URLCheckOptions{}) {
		t.Error("the encoded path did not match")
	}
	if c.Check(request("GET", "/users%2Flogin", nil), []string{"/users/login"}, authentication.URLCheckOptions{}) {
		t.Error("an encoded slash matched a real one")
	}
}

// Redirect targets are decoded and encoded as PHP's urldecode and
// urlencode do: an invalid escape elsewhere does not hide a nested
// redirect, a lone "%" in a local path is accepted, and "~" is encoded in
// the login page's query.
func TestServiceRedirectEncoding(t *testing.T) {
	s := authentication.NewService(authentication.ServiceConfig{QueryParam: "redirect", RedirectValidation: authentication.RedirectValidation{Enabled: true}})
	if got := s.LoginRedirect(getWithQuery("/login", "/x?a=%zz&b=redirect%3D1")); got != "" {
		t.Errorf("nested redirect behind an invalid escape = %q", got)
	}
	if got := s.LoginRedirect(getWithQuery("/login", "/articles/100%")); got != "/articles/100%" {
		t.Errorf("lone percent = %q", got)
	}
	s = authentication.NewService(authentication.ServiceConfig{UnauthenticatedRedirect: "/users/login", QueryParam: "redirect"})
	if got := s.UnauthenticatedRedirectURL(request("GET", "/~alice/a%20b", nil)); got != "/users/login?redirect=%2F%7Ealice%2Fa%2520b" {
		t.Errorf("unauthenticated redirect = %q", got)
	}
}

// requestWithSession returns a request whose client already has a
// session, so that Renew gives it a new id.
func requestWithSession(t *testing.T) *cakehttp.ServerRequest {
	t.Helper()
	handler := cakehttp.NewMemorySessionHandler()
	config := cakehttp.SessionConfig{Handler: handler}
	first := cakehttp.NewSession(t.Context(), config, "")
	first.Write("seen", true)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	session := cakehttp.NewSession(t.Context(), config, first.ID())
	if session.Read("seen") != true || session.ID() != first.ID() {
		t.Fatal("the stored session did not start")
	}
	return req.WithSession(session)
}
