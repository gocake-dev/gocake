package acceptance

import (
	"sort"
	"strings"
	"testing"
)

// indexPaths are the two URLs of the articles index. Reverse routing may pick
// either, because both "/" and "/articles" route to Articles::index.
var indexPaths = []string{"/", "/articles"}

type account struct{ email, password string }

func newAccount() account {
	return account{email: uniq() + "@example.com", password: "correct horse " + uniq()}
}

// register submits the sign-up form and returns the response to the POST.
func (b *browser) register(a account) *page {
	b.t.Helper()
	f := b.get("/users/add").mustStatus(200).formAt("/users/add").mustHave("email", "password", "_csrfToken")
	return f.set("email", a.email).set("password", a.password).submit()
}

// login submits the login form and returns the response to the POST.
func (b *browser) login(a account) *page {
	b.t.Helper()
	f := b.get("/users/login").mustStatus(200).formAt("/users/login").mustHave("email", "password", "_csrfToken")
	return f.set("email", a.email).set("password", a.password).submit()
}

// signedIn returns a browser logged in as a freshly registered user.
func signedIn(t *testing.T) (*browser, account) {
	t.Helper()
	b := newBrowser(t)
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login")
	b.login(a).mustRedirectTo(indexPaths...)
	return b, a
}

// csrfToken fetches a valid token for hand-built requests. Logged-out browsers
// read it from the login form. A logged-in browser may be redirected away from
// the login page, as in CakePHP's tutorial, so it falls back to the add form.
func (b *browser) csrfToken() string {
	b.t.Helper()
	p, path := b.get("/users/login"), "/users/login"
	if p.status != 200 {
		p, path = b.get("/articles/add"), "/articles/add"
	}
	token := p.mustStatus(200).formAt(path).mustHave("_csrfToken").value("_csrfToken")
	if token == "" {
		b.t.Fatalf("the _csrfToken field of the form at %s is empty", path)
	}
	return token
}

func bodyFor(title string) string {
	return "Body of " + title + ". It is comfortably longer than ten characters."
}

// addArticle submits the add form and returns the response to the POST.
func (b *browser) addArticle(title, body, tags string) *page {
	b.t.Helper()
	f := b.get("/articles/add").mustStatus(200).formAt("/articles/add").mustHave("title", "body", "tag_string", "_csrfToken")
	return f.set("title", title).set("body", body).set("tag_string", tags).submit()
}

// mustAddArticle creates an article and returns the slug the index links to.
func (b *browser) mustAddArticle(title, body, tags string) string {
	b.t.Helper()
	index := b.addArticle(title, body, tags).mustRedirectTo(indexPaths...).follow().mustStatus(200)
	slug, ok := index.slugOf(title)
	if !ok {
		index.fail("the index should link to the new article %q", title)
	}
	return slug
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func indexOf(list []string, want string) int {
	for i, s := range list {
		if s == want {
			return i
		}
	}
	return -1
}

func sorted(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}

func sameSet(a, b []string) bool {
	return strings.Join(sorted(a), "\x00") == strings.Join(sorted(b), "\x00")
}

// splitTags parses a tag_string value the way the blog should.
func splitTags(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// leakMarkers must never show up in a production error page.
var leakMarkers = []string{"goroutine ", ".go:", "runtime.", "panic:", "SELECT ", "sqlite"}
