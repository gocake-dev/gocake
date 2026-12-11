package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// BLOG-40: a GET issues the csrfToken cookie and forms carry _csrfToken.
func TestCsrfCookieAndFormToken(t *testing.T) {
	b := newBrowser(t)
	p := b.get("/users/login").mustStatus(200)
	if b.cookie("csrfToken") == "" {
		p.fail("a GET should set the csrfToken cookie")
	}
	if p.formAt("/users/login").mustHave("_csrfToken").value("_csrfToken") == "" {
		p.fail("the form's _csrfToken field is empty")
	}
}

// BLOG-40: an unsafe request without a token is refused, with or without the
// cookie.
func TestPostWithoutCsrfTokenIsRejected(t *testing.T) {
	creds := url.Values{"email": {"someone@example.com"}, "password": {"whatever-password"}}
	newBrowser(t).post("/users/login", creds).mustStatus(403)

	b := newBrowser(t)
	f := b.get("/users/login").mustStatus(200).formAt("/users/login")
	f.remove("_csrfToken").set("email", "someone@example.com").set("password", "whatever-password").submit().mustStatus(403)
}

// BLOG-40: a token that does not match the cookie is refused.
func TestPostWithWrongCsrfTokenIsRejected(t *testing.T) {
	b := newBrowser(t)
	f := b.get("/users/login").mustStatus(200).formAt("/users/login")
	f.set("_csrfToken", "this-is-not-the-token").set("email", "someone@example.com").set("password", "whatever-password").submit().mustStatus(403)
}

// BLOG-40: JavaScript clients send the token in the X-CSRF-Token header.
func TestCsrfTokenAcceptedInHeader(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	creds := url.Values{"email": {uniq() + "@example.com"}, "password": {"not the password"}}
	p := b.do(http.MethodPost, "/users/login", creds, map[string]string{"X-CSRF-Token": token})
	p.mustStatus(200).mustSee("Invalid email or password")
}

// BLOG-30, BLOG-32: the whole sign-up and login flow.
func TestRegisterThenLogIn(t *testing.T) {
	b := newBrowser(t)
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login").follow().mustStatus(200).mustSee("The user has been saved.")
	b.login(a).mustRedirectTo(indexPaths...).follow().mustStatus(200)
	b.get("/articles/add").mustStatus(200)
}

// BLOG-30: the framework's email rule and its default message.
func TestRegisterRejectsInvalidEmail(t *testing.T) {
	b := newBrowser(t)
	a := account{email: "not-an-email-" + uniq(), password: "a long enough password"}
	p := b.register(a).mustStatus(200)
	p.mustSee("The user could not be saved. Please, try again.", "The provided value must be an e-mail address")
	if got := p.formAt("/users/add").value("email"); got != a.email {
		p.fail("the form should keep the submitted email, got %q", got)
	}
}

// BLOG-30: uniqueness is an application rule (isUnique) with CakePHP's message.
func TestRegisterRejectsDuplicateEmail(t *testing.T) {
	a := newAccount()
	newBrowser(t).register(a).mustRedirectTo("/users/login")
	p := newBrowser(t).register(a).mustStatus(200)
	p.mustSee("The user could not be saved. Please, try again.", "This value is already in use")
}

// BLOG-30: password presence and minimum length.
func TestRegisterValidatesPassword(t *testing.T) {
	empty := account{email: uniq() + "@example.com", password: ""}
	newBrowser(t).register(empty).mustStatus(200).mustSee("This field cannot be left empty")

	short := account{email: uniq() + "@example.com", password: "short"}
	newBrowser(t).register(short).mustStatus(200).mustSee("The provided value must be at least `8` characters long")

	// Neither attempt created an account.
	newBrowser(t).login(short).mustStatus(200).mustSee("Invalid email or password")
}

// BLOG-32: a wrong password shows the form again and logs nobody in.
func TestLoginFailsWithWrongPassword(t *testing.T) {
	b := newBrowser(t)
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login")
	b.login(account{email: a.email, password: a.password + "x"}).mustStatus(200).mustSee("Invalid email or password")
	b.get("/articles/add").mustRedirectTo("/users/login")
}

// BLOG-32: an unknown email gets the same answer, so accounts cannot be probed.
func TestLoginFailsForUnknownEmail(t *testing.T) {
	newBrowser(t).login(newAccount()).mustStatus(200).mustSee("Invalid email or password")
}

// BLOG-31: the database never holds a readable password.
func TestPasswordIsStoredAsBcryptHash(t *testing.T) {
	a := newAccount()
	newBrowser(t).register(a).mustRedirectTo("/users/login")
	stored := dbQuery(t, "SELECT password FROM users WHERE email = '"+a.email+"'")
	if !strings.HasPrefix(stored, "$2") || len(stored) < 59 {
		t.Fatalf("users.password should be a bcrypt hash, got %q", stored)
	}
	if strings.Contains(stored, a.password) {
		t.Fatal("users.password contains the plain password")
	}
}

// BLOG-33, BLOG-36: a protected page sends the visitor to the login form and
// the login form brings them back.
func TestProtectedPageRedirectsToLoginAndBack(t *testing.T) {
	b := newBrowser(t)
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login")

	p := b.get("/articles/add").mustRedirectTo("/users/login")
	if got := p.location().Query().Get("redirect"); got != "/articles/add" {
		p.fail("want ?redirect=/articles/add on the login redirect, got %q", got)
	}
	f := p.follow().mustStatus(200).formAt("/users/login")
	if got := f.action.Query().Get("redirect"); got != "/articles/add" {
		p.fail("the login form must post back to the current URL including ?redirect, got action %s", f.action.RequestURI())
	}
	f.set("email", a.email).set("password", a.password).submit().mustRedirectTo("/articles/add")
}

// BLOG-32: the redirect parameter is attacker-controlled; only local paths
// are followed.
func TestLoginNeverRedirectsOffSite(t *testing.T) {
	for _, target := range []string{
		"https://evil.example/x",
		"//evil.example/x",
		`/\evil.example/x`,
		`\\evil.example\x`,
		"http:evil.example",
	} {
		b := newBrowser(t)
		a := newAccount()
		b.register(a).mustRedirectTo("/users/login")
		f := b.get("/users/login?redirect=" + url.QueryEscape(target)).mustStatus(200).formAt("/users/login")
		p := f.set("email", a.email).set("password", a.password).submit()
		p.mustRedirectTo(indexPaths...)
		if strings.Contains(p.header.Get("Location"), "evil.example") {
			p.fail("login followed the external redirect target %q", target)
		}
	}
}

// BLOG-35: logout ends the session. It is a POST with a CSRF token, so that
// another site cannot log a user out with a link or an image.
func TestLogout(t *testing.T) {
	b, _ := signedIn(t)
	b.get("/articles/add").mustStatus(200)
	b.get("/articles").mustStatus(200).formAt("/users/logout").mustHave("_csrfToken").submit().mustRedirectTo("/users/login")
	b.get("/articles/add").mustRedirectTo("/users/login")
}

// A GET to the logout URL is refused and leaves the session alone.
func TestLogoutByGetIsRefused(t *testing.T) {
	b, _ := signedIn(t)
	b.get("/users/logout").mustStatus(405)
	b.get("/articles/add").mustStatus(200)
}

// A logout POST without the CSRF token is refused like any unsafe request.
func TestLogoutWithoutCsrfTokenIsRefused(t *testing.T) {
	b, _ := signedIn(t)
	b.post("/users/logout", url.Values{}).mustStatus(403)
	b.get("/articles/add").mustStatus(200)
}

// BLOG-34: the session cookie is hidden from scripts, and its value changes at
// login so a session ID planted before login is useless afterwards.
func TestSessionCookieIsHttpOnlyAndRenewedOnLogin(t *testing.T) {
	b := newBrowser(t)
	a := newAccount()
	// Following the redirect renders a flash message, so a session exists
	// before login.
	b.register(a).mustRedirectTo("/users/login").follow().mustStatus(200)
	before := b.cookies()
	b.login(a).mustRedirectTo(indexPaths...)
	after := b.cookies()

	var session []string
	for name := range after {
		if name != "csrfToken" {
			session = append(session, name)
		}
	}
	if len(session) == 0 {
		t.Fatal("logging in should leave a session cookie")
	}
	for _, name := range session {
		if old, ok := before[name]; ok && old == after[name] {
			t.Fatalf("cookie %q kept its value across login; the session ID must be renewed", name)
		}
		httpOnly := false
		for _, c := range b.seen {
			if c.Name == name {
				httpOnly = c.HttpOnly
			}
		}
		if !httpOnly {
			t.Fatalf("cookie %q should be HttpOnly", name)
		}
	}
}
