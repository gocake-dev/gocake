package main

import (
	"context"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/view"
)

// styleTag matches the console's <info> and <comment> markup.
var styleTag = regexp.MustCompile(`</?[a-z]+>`)

// csrfField finds the hidden CSRF token of a form.
var csrfField = regexp.MustCompile(`name="_csrfToken"[^>]*value="([^"]+)"`)

// The quickstart's steps, done in-process on each database: migrate, see
// the empty list, add a task through the form (a blank title is refused
// with the validation message), complete it, and roll back. This is what
// a reader who follows the quickstart page must see, and the CSRF and
// method checks are what keep the form safe.
func TestTasksQuickstart(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		t.Setenv("DATABASE_URL", dsn)
		t.Cleanup(func() { datasource.Drop("default") })
		app := New()
		run := func(args ...string) string {
			t.Helper()
			// Each run bootstraps, as each run of the binary does.
			datasource.Drop("default")
			out := consoletest.NewStubOutput()
			code, err := console.NewCommandRunner(app, "tasks").
				Run(context.Background(), append([]string{"tasks"}, args...), console.NewConsoleIo(out, out, consoletest.NewStubInput()))
			if err != nil || code != console.CodeSuccess {
				t.Fatalf("tasks %s: code %d, error %v\n%s", strings.Join(args, " "), code, err, out.Output())
			}
			return styleTag.ReplaceAllString(out.Output(), "")
		}
		if out := run("migrations", "migrate"); !strings.Contains(out, "CreateTasks: migrated") {
			t.Fatalf("migrate said:\n%s", out)
		}

		server := httptest.NewServer(cakehttp.NewServer(app, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler)))
		defer server.Close()
		b := newBrowser(t, server.URL)

		if status, body := b.get("/"); status != http.StatusOK || !strings.Contains(body, `<li class="list-group-item">Nothing to do.</li>`) || !strings.Contains(body, "<title>Tasks: To do</title>") {
			t.Fatalf("GET /: %d\n%s", status, body)
		}

		status, body := b.get("/tasks/add")
		if status != http.StatusOK || !strings.Contains(body, `<input type="text" name="title" id="title" class="form-control" value="">`) {
			t.Fatalf("GET /tasks/add: %d\n%s", status, body)
		}
		token := b.token(body)
		status, body = b.post("/tasks/add", url.Values{"_csrfToken": {token}, "title": {""}})
		if status != http.StatusOK || !strings.Contains(body, "Give the task a title.") || !strings.Contains(body, "The task could not be added.") {
			t.Fatalf("POST /tasks/add with no title: %d\n%s", status, body)
		}
		if status, body = b.post("/tasks/add", url.Values{"_csrfToken": {token}, "title": {"Water the plants"}, "done": {"1"}}); status != http.StatusFound {
			t.Fatalf("POST /tasks/add: %d\n%s", status, body)
		}
		status, body = b.get("/")
		if status != http.StatusOK || !strings.Contains(body, "The task has been added.") || !strings.Contains(body, "Water the plants") || strings.Contains(body, "<s>") {
			t.Fatalf("GET / after adding (the form must not set done): %d\n%s", status, body)
		}

		if !strings.Contains(body, `<button type="submit" class="btn btn-sm btn-outline-success">Done</button>`) || strings.Contains(body, "onclick") {
			t.Fatalf("GET / after adding: the open task needs a Done button and no inline script\n%s", body)
		}

		if status, _ = b.get("/tasks/complete/1"); status != http.StatusMethodNotAllowed {
			t.Errorf("GET /tasks/complete/1: %d, want 405", status)
		}
		if status, _ = b.post("/tasks/complete/1", url.Values{"title": {"x"}}); status != http.StatusForbidden {
			t.Errorf("POST /tasks/complete/1 without the CSRF token: %d, want 403", status)
		}
		if status, _ = b.post("/tasks/complete/99", url.Values{"_csrfToken": {token}}); status != http.StatusNotFound {
			t.Errorf("POST /tasks/complete/99: %d, want 404", status)
		}
		if status, body = b.post("/tasks/complete/1", url.Values{"_csrfToken": {token}}); status != http.StatusFound {
			t.Fatalf("POST /tasks/complete/1: %d\n%s", status, body)
		}
		status, body = b.get("/")
		if status != http.StatusOK || !strings.Contains(body, "Well done: Water the plants") || !strings.Contains(body, "<s>Water the plants</s>") {
			t.Fatalf("GET / after completing: %d\n%s", status, body)
		}

		run("migrations", "rollback")
		if out := run("migrations", "status"); !strings.Contains(out, "down  20260201000000  CreateTasks") {
			t.Fatalf("status after rollback said:\n%s", out)
		}
	})
}

// The quickstart is in the default look: its layout links the embedded
// Bootstrap, the framework's confirm script and the application's theme
// stylesheet after Bootstrap, and the server serves all three. A broken
// link here leaves a reader with an unstyled page and no error.
func TestTasksQuickstartLinksBootstrapAndTheTheme(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///"+filepath.Join(t.TempDir(), "tasks.sqlite"))
	t.Cleanup(func() { datasource.Drop("default") })
	app := New()
	out := consoletest.NewStubOutput()
	code, err := console.NewCommandRunner(app, "tasks").
		Run(context.Background(), []string{"tasks", "migrations", "migrate"}, console.NewConsoleIo(out, out, consoletest.NewStubInput()))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("tasks migrations migrate: code %d, error %v\n%s", code, err, out.Output())
	}
	server := httptest.NewServer(cakehttp.NewServer(app, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler)))
	defer server.Close()
	b := newBrowser(t, server.URL)

	status, body := b.get("/")
	if status != http.StatusOK {
		t.Fatalf("GET /: %d\n%s", status, body)
	}
	links := []string{
		`<link rel="stylesheet" href="` + view.BootstrapCSS + `">`,
		`<link rel="stylesheet" href="/css/style.css">`,
		`<script src="` + view.BootstrapJS + `" defer></script>`,
		`<script src="` + view.ConfirmScript + `" defer></script>`,
	}
	last := -1
	for _, link := range links {
		at := strings.Index(body, link)
		if at < 0 {
			t.Fatalf("GET / does not link %s\n%s", link, body)
		}
		if at < last {
			t.Errorf("%s comes before the link above it in the list: the theme must follow Bootstrap", link)
		}
		last = at
	}

	theme, err := os.ReadFile(filepath.Join("webroot", "css", "style.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--bs-primary:", "@media (prefers-color-scheme: dark)"} {
		if !strings.Contains(string(theme), want) {
			t.Errorf("webroot/css/style.css has no %q", want)
		}
	}
	for path, want := range map[string]string{
		view.BootstrapCSS:  "Bootstrap",
		"/css/style.css":   string(theme),
		view.BootstrapJS:   "Bootstrap",
		view.ConfirmScript: "confirm",
	} {
		status, body := b.get(path)
		if status != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("GET %s: %d, want 200 with %q", path, status, want)
		}
	}
}

// browser keeps cookies across requests and does not follow redirects.
type browser struct {
	t      *testing.T
	base   string
	client *http.Client
}

func newBrowser(t *testing.T, base string) *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, base: base, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *browser) get(path string) (int, string) {
	b.t.Helper()
	return b.do(b.client.Get(b.base + path))
}

func (b *browser) post(path string, form url.Values) (int, string) {
	b.t.Helper()
	return b.do(b.client.PostForm(b.base+path, form))
}

func (b *browser) do(res *http.Response, err error) (int, string) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if cerr := res.Body.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		b.t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

// token returns the CSRF token of the form in body.
func (b *browser) token(body string) string {
	b.t.Helper()
	m := csrfField.FindStringSubmatch(body)
	if m == nil {
		b.t.Fatalf("no CSRF token in\n%s", body)
	}
	return html.UnescapeString(m[1])
}

// docs:samples holds the quickstart page's Go blocks to these files, but
// not its HTML and CSS blocks. This test does: every template of the
// application and its theme stylesheet are quoted whole on the page, so a
// reader who copies the page gets the files that TestTasksQuickstart ran.
func TestQuickstartPageQuotesTheTemplates(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "content", "quickstart.md"))
	if err != nil {
		t.Fatal(err)
	}
	err = fs.WalkDir(os.DirFS("templates"), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(filepath.Join("templates", p))
		if err != nil {
			return err
		}
		if !strings.Contains(string(page), "```html\n"+string(body)+"```\n") {
			t.Errorf("the quickstart page does not quote templates/%s as it is", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	theme, err := os.ReadFile(filepath.Join("webroot", "css", "style.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "```css\n"+string(theme)+"```\n") {
		t.Error("the quickstart page does not quote webroot/css/style.css as it is")
	}
}
