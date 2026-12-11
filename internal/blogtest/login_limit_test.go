// Package blogtest holds the blog's tests that drive it over HTTP. They
// live outside examples/blog because the application may import only
// gocake and the standard library without net/http, and its tests count.
package blogtest

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"

	"github.com/gocake-dev/gocake/examples/blog/app"
	"github.com/gocake-dev/gocake/examples/blog/model"
)

// blogServer chdirs to examples/blog, bootstraps it on dsn with
// LOGIN_MAX_ATTEMPTS=maxAttempts, migrates it and returns its server.
func blogServer(t *testing.T, dsn string, maxAttempts string) *httptest.Server {
	t.Helper()
	t.Chdir("../../examples/blog")
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("LOGIN_MAX_ATTEMPTS", maxAttempts)
	datasource.Drop("default")
	t.Cleanup(func() { datasource.Drop("default") })
	application := app.New()
	out := consoletest.NewStubOutput()
	code, err := console.NewCommandRunner(application, "cake").
		Run(context.Background(), []string{"cake", "migrations", "migrate"}, console.NewConsoleIo(out, out, consoletest.NewStubInput()))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("migrate: code %d, error %v\n%s", code, err, out.Output())
	}
	server := httptest.NewServer(cakehttp.NewServer(application, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler)))
	t.Cleanup(server.Close)
	return server
}

// visitor is a browser of the blog: a client with its own cookies (it
// does not follow redirects) and the CSRF token of its cookie.
type visitor struct {
	server *httptest.Server
	client *http.Client
	token  string
}

// newVisitor fetches the login page with a fresh cookie jar and keeps the
// URL-decoded value of its CSRF cookie, which X-CSRF-Token repeats.
func newVisitor(t *testing.T, server *httptest.Server) *visitor {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := &visitor{server: server, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	resp, err := v.client.Get(server.URL + "/users/login")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == "csrfToken" {
			if v.token, err = url.QueryUnescape(c.Value); err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatal("the login page set no csrfToken cookie")
	return nil
}

// login sends data to /users/login with method as a form and returns the
// status.
func (v *visitor) login(t *testing.T, method string, data url.Values) int {
	t.Helper()
	req, err := http.NewRequest(method, v.server.URL+"/users/login", strings.NewReader(data.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", v.token)
	resp, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// The blog limits failed logins per e-mail address. The form
// authenticator checks credentials whatever the method (it looks only at
// the path and the body), so the limiter must count every request that
// carries them, not only an upper-case POST: a POST overridden to PUT, a
// raw PUT or PATCH with a form body, and the request line "post" (which
// routing takes for a POST) each got unlimited password attempts before
// REV-83. Once the limit is spent, each form is refused with 429.
func TestLoginLimitCountsEveryMethod(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		server := blogServer(t, dsn, "2")
		v := newVisitor(t, server)
		forms := []struct {
			name, method string
			extra        url.Values
		}{
			{"post overridden to put", http.MethodPost, url.Values{"_method": {"PUT"}}},
			{"raw put", http.MethodPut, nil},
			{"raw patch", http.MethodPatch, nil},
			{"lower-case post", "post", nil},
		}
		for _, form := range forms {
			email := strings.ReplaceAll(form.name, " ", "-") + "@example.com"
			var statuses []int
			for range 3 {
				data := url.Values{"email": {email}, "password": {"wrong password"}}
				for k, v := range form.extra {
					data[k] = v
				}
				statuses = append(statuses, v.login(t, form.method, data))
			}
			if statuses[0] == http.StatusTooManyRequests || statuses[2] != http.StatusTooManyRequests {
				t.Errorf("%s: statuses %v, want the third attempt refused with 429", form.name, statuses)
			}
		}
	})
}

// A successful login forgets the failed attempts of the address, but only
// a login by the form does: before REV-83 any POST to /users/login that
// ended logged in reset the posted address, so a visitor logged in to
// their own account through the session could post somebody else's
// address after each guess and wipe its count, guessing without limit.
func TestLoginLimitResetOnlyByFormLogin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		server := blogServer(t, dsn, "2")
		addUser(t, "attacker@example.com", "attacker password")
		attacker := newVisitor(t, server)
		if status := attacker.login(t, http.MethodPost, url.Values{"email": {"attacker@example.com"}, "password": {"attacker password"}}); status != http.StatusFound {
			t.Fatalf("the attacker's own login answered %d, want 302", status)
		}
		guess := url.Values{"email": {"victim@example.com"}, "password": {"a guess"}}
		guesser := newVisitor(t, server)
		if status := guesser.login(t, http.MethodPost, guess); status != http.StatusOK {
			t.Fatalf("first guess: %d", status)
		}
		// Logged in through the session, the attacker posts the victim's
		// address: counted, and it must not reset the count.
		if status := attacker.login(t, http.MethodPost, guess); status != http.StatusFound {
			t.Fatalf("the logged-in post answered %d, want 302", status)
		}
		if status := guesser.login(t, http.MethodPost, guess); status != http.StatusTooManyRequests {
			t.Errorf("third attempt on the address: %d, want 429 (the count was reset)", status)
		}
	})
}

// addUser inserts a user of the blog's database with the password hashed.
func addUser(t *testing.T, email, password string) {
	t.Helper()
	hash, err := authentication.DefaultPasswordHasher{}.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	c, err := datasource.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.(*database.Connection).Execute(context.Background(),
		"INSERT INTO users (email, password) VALUES (?, ?)", email, hash); err != nil {
		t.Fatal(err)
	}
}

// findsUser reports whether the users table finds a row for email, as
// the password identifier looks it up.
func findsUser(t *testing.T, email string) bool {
	t.Helper()
	u, err := model.NewUsersTable().Find().Where(map[string]any{"Users.email": email}).First(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return u != nil
}

// Every spelling of an address that the users lookup resolves to the same
// account shares one counter: on MySQL, whose collation ignores case,
// accents and trailing spaces, "René@example.com" reaches the row of
// "rene@example.com", and a limiter keyed on the text sent gave each
// variant a fresh set of attempts on the same password (REV-83b). The
// variants are tried in turn; once the limit is spent on the account,
// every variant that finds it is refused, even with the right password.
func TestLoginLimitSharedByAddressVariants(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		server := blogServer(t, dsn, "2")
		addUser(t, "rene@example.com", "right password")
		var variants []string
		for _, e := range []string{"rene@example.com", "René@example.com", "RENE@EXAMPLE.COM", "rene@example.com "} {
			if findsUser(t, e) {
				variants = append(variants, e)
			}
		}
		if kind == "mysql" && len(variants) != 4 {
			t.Fatalf("MySQL found the user by %q only; the test needs the case, accent and space variants", variants)
		}
		v := newVisitor(t, server)
		var statuses []int
		for i := range 2 {
			statuses = append(statuses, v.login(t, http.MethodPost, url.Values{"email": {variants[(i+1)%len(variants)]}, "password": {"wrong password"}}))
		}
		for _, e := range variants {
			statuses = append(statuses, v.login(t, http.MethodPost, url.Values{"email": {e}, "password": {"right password"}}))
		}
		want := []int{http.StatusOK, http.StatusOK}
		for range variants {
			want = append(want, http.StatusTooManyRequests)
		}
		if !slices.Equal(statuses, want) {
			t.Errorf("variants %q: statuses %v, want %v", variants, statuses, want)
		}
	})
}

// A form login by any spelling that finds the account resets the
// account's count, the same key the failures were charged to: keyed on
// the text sent, a login as "René@example.com" left the failures of
// "rene@example.com" counted.
func TestLoginLimitResetByAddressVariant(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		server := blogServer(t, dsn, "2")
		addUser(t, "rene@example.com", "right password")
		login := "rene@example.com"
		if kind == "mysql" {
			login = "René@example.com"
		}
		guesser := newVisitor(t, server)
		wrong := url.Values{"email": {"rene@example.com"}, "password": {"wrong password"}}
		if status := guesser.login(t, http.MethodPost, wrong); status != http.StatusOK {
			t.Fatalf("first failure: %d", status)
		}
		if status := newVisitor(t, server).login(t, http.MethodPost, url.Values{"email": {login}, "password": {"right password"}}); status != http.StatusFound {
			t.Fatalf("login as %q answered %d, want 302", login, status)
		}
		var statuses []int
		for range 3 {
			statuses = append(statuses, guesser.login(t, http.MethodPost, wrong))
		}
		if want := []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}; !slices.Equal(statuses, want) {
			t.Errorf("after the login as %q: statuses %v, want %v (the count was not reset)", login, statuses, want)
		}
	})
}
