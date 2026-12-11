package acceptance

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"
)

// BLOG-01, BLOG-02: "/" is the articles index, rendered inside the layout.
func TestHomePageShowsTheArticlesIndex(t *testing.T) {
	p := newBrowser(t).get("/").mustStatus(200)
	if ct := p.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		p.fail("want an HTML response, got Content-Type %q", ct)
	}
	if !p.hasHeading("Articles") {
		p.fail("want a heading that reads exactly \"Articles\"")
	}
	if p.title() == "" {
		p.fail("the layout should give the page a <title>")
	}
}

// BLOG-02: the fallback route /articles reaches the same action.
func TestArticlesIndexAtItsOwnURL(t *testing.T) {
	p := newBrowser(t).get("/articles").mustStatus(200)
	if !p.hasHeading("Articles") {
		p.fail("want a heading that reads exactly \"Articles\"")
	}
}

// BLOG-01, BLOG-42: the layout links the stylesheet and the asset middleware
// serves it from webroot/ with the right type.
func TestStylesheetIsLinkedAndServed(t *testing.T) {
	b := newBrowser(t)
	p := b.get("/articles").mustStatus(200)
	linked := false
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "link") {
			rel, _ := attr(n, "rel")
			href, _ := attr(n, "href")
			if u, err := p.url.Parse(href); err == nil && strings.Contains(rel, "stylesheet") && u.Path == "/css/style.css" {
				linked = true
			}
		}
		return true
	})
	if !linked {
		p.fail("the layout should link the stylesheet /css/style.css")
	}
	css := b.get("/css/style.css").mustStatus(200)
	if ct := css.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		css.fail("want Content-Type text/css, got %q", ct)
	}
	if strings.TrimSpace(css.body) == "" {
		css.fail("the stylesheet is empty")
	}
}

// BLOG-42: no spelling of "..", encoded or not, reads files outside webroot/.
func TestStaticFilesCannotEscapeWebroot(t *testing.T) {
	b := newBrowser(t)
	for _, target := range []string{
		"/css/..%2f..%2f..%2f..%2fgo.mod",
		"/..%2f..%2fgo.mod",
		"/css/%2e%2e/%2e%2e/%2e%2e/%2e%2e/go.mod",
		"/css/..%5c..%5c..%5c..%5cgo.mod",
		"/css/../../../../go.mod",
	} {
		p := b.get(target)
		if p.status == http.StatusOK || strings.Contains(p.body, "module gocake") {
			p.fail("a path that escapes webroot/ must not be served")
		}
	}
}

// BLOG-41: unknown routes and missing controllers are 404s that reveal nothing.
func TestUnknownRoutesAre404(t *testing.T) {
	b := newBrowser(t)
	for _, target := range []string{"/no-such-controller-" + uniq(), "/no/such/route/at/all"} {
		b.get(target).mustStatus(404).mustNotContainRaw(leakMarkers...)
	}
}

// BLOG-41: a controller without the requested action is a 404, not a 500.
func TestMissingActionIs404(t *testing.T) {
	b, _ := signedIn(t)
	b.get("/articles/no-such-action-" + uniq()).mustStatus(404).mustNotContainRaw(leakMarkers...)
}

// BLOG-41: methods that controllers inherit from the framework are not
// actions. With reflection-based dispatch this is the check that keeps
// lifecycle hooks and helpers from being callable over HTTP.
func TestFrameworkMethodsAreNotActions(t *testing.T) {
	b, _ := signedIn(t)
	for _, name := range []string{"initialize", "before-filter", "before-render", "redirect", "render", "set", "paginate", "context"} {
		b.get("/articles/" + name).mustStatus(404)
	}
}

// BLOG-01: the navigation bar follows the login state, which proves the
// identity reaches the view layer.
func TestNavigationReflectsLoginState(t *testing.T) {
	out := newBrowser(t).get("/articles").mustStatus(200)
	if !out.hasLinkTo("/users/login") {
		out.fail("logged out, the layout should link to /users/login")
	}
	if out.hasFormAt("/users/logout") {
		out.fail("logged out, the layout should not offer a logout form")
	}

	b, _ := signedIn(t)
	in := b.get("/articles").mustStatus(200)
	if !in.hasFormAt("/users/logout") || !in.hasLinkTo("/articles/add") {
		in.fail("logged in, the layout should have a logout form posting to /users/logout and a link to /articles/add")
	}
	if in.hasLinkTo("/users/logout") {
		in.fail("logout must be a form, not a link: a GET must not end the session")
	}
	if in.hasLinkTo("/users/login") {
		in.fail("logged in, the layout should not link to /users/login")
	}
}

// BLOG-43: Go serves requests concurrently, which PHP never did. Reads and
// writes running side by side must all succeed.
func TestConcurrentRequests(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	slug := b.mustAddArticle("Concurrent reads "+u, bodyFor(u), "")

	// Writers each get their own session and a prepared form.
	var writes []*form
	for i := 0; i < 4; i++ {
		w, _ := signedIn(t)
		title := "Concurrent write " + itoa(i) + " " + u
		writes = append(writes, w.get("/articles/add").mustStatus(200).formAt("/articles/add").
			set("title", title).set("body", bodyFor(title)).set("tag_string", "race"+u))
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		problems []string
	)
	note := func(s string) {
		mu.Lock()
		problems = append(problems, s)
		mu.Unlock()
	}
	client := &http.Client{Timeout: 30 * time.Second}
	targets := []string{"/articles", "/articles/view/" + slug, "/articles.json", "/", "/users/login"}
	for i := 0; i < 40; i++ {
		target := targets[i%len(targets)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Get(baseURL + target)
			if err != nil {
				note("GET " + target + ": " + err.Error())
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				note("GET " + target + " -> " + itoa(resp.StatusCode))
			}
		}()
	}
	for _, f := range writes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p := f.submit(); !p.isRedirect() {
				note(p.describe())
			}
		}()
	}
	wg.Wait()
	if len(problems) > 0 {
		t.Fatalf("%d of the concurrent requests failed:\n%s", len(problems), strings.Join(problems, "\n"))
	}

	// All four writers used one new tag; it must exist exactly once.
	tagged := b.get("/articles/tagged/race" + u).mustStatus(200)
	if got := len(tagged.articleSlugs()); got != len(writes) {
		tagged.fail("want %d articles under the shared tag, got %d", len(writes), got)
	}
}

// Process contract: `cake routes` lists the route table.
func TestRoutesCommand(t *testing.T) {
	if cakeBin == "" {
		t.Skip("running against an external server")
	}
	out, err := command(appDir, appEnv, time.Minute, cakeBin, "routes")
	if err != nil {
		t.Fatalf("`cake routes` failed: %v\n%s", err, out)
	}
	for _, want := range []string{"/articles/tagged", "Articles", "tagged"} {
		if !strings.Contains(out, want) {
			t.Fatalf("`cake routes` output should mention %q:\n%s", want, out)
		}
	}
}
