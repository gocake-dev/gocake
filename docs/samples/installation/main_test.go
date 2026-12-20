package main

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/view"
)

// The installation page creates the application's files with shell
// here-documents, which the docs:walkthrough gate runs but nothing
// compiles or tests. This test holds them to the files of this package,
// which are compiled and tested, so the page cannot drift from working
// code, and every file of the application is on the page.
func TestInstallationPageQuotesTheseFiles(t *testing.T) {
	page := filepath.Join("..", "..", "content", "installation.md")
	files := heredocs(t, page)
	err := fs.WalkDir(os.DirFS("."), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, "_test.go") {
			return err
		}
		want, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		got, ok := files[p]
		if !ok {
			t.Errorf("%s does not create %s", page, p)
		} else if got != string(want) {
			t.Errorf("%s creates %s with other content than the file here:\n%s", page, p, got)
		}
		delete(files, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for p := range files {
		t.Errorf("%s creates %s, which is not a file of docs/samples/installation", page, p)
	}
}

// styleTag matches the console's <info> and <comment> markup.
var styleTag = regexp.MustCompile(`</?[a-z]+>`)

var heredocStart = regexp.MustCompile(`^cat > (\S+) <<'EOF'$`)

// heredocs returns the files that the shell blocks of page write with
// `cat > <file> <<'EOF'`, by path.
func heredocs(t *testing.T, page string) map[string]string {
	t.Helper()
	f, err := os.Open(page)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	files := map[string]string{}
	name, body := "", []string(nil)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case name != "" && line == "EOF":
			files[name] = strings.Join(body, "\n") + "\n"
			name, body = "", nil
		case name != "":
			body = append(body, line)
		default:
			if m := heredocStart.FindStringSubmatch(line); m != nil {
				name = m[1]
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if name != "" {
		t.Fatalf("%s: the here-document of %s is not closed", page, name)
	}
	return files
}

// The page's steps, done in-process: migrate a new database, request the
// home page and see the note the migration inserted, then roll back. This
// is what a reader who follows the installation page must see.
func TestHelloMigratesAndServesTheNotes(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///"+filepath.Join(t.TempDir(), "hello.sqlite"))
	t.Cleanup(func() { datasource.Drop("default") })
	app := New()
	run := func(args ...string) string {
		t.Helper()
		// Each run bootstraps, as each run of the binary does.
		datasource.Drop("default")
		out := consoletest.NewStubOutput()
		code, err := console.NewCommandRunner(app, "hello").
			Run(context.Background(), append([]string{"hello"}, args...), console.NewConsoleIo(out, out, consoletest.NewStubInput()))
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("hello %s: code %d, error %v\n%s", strings.Join(args, " "), code, err, out.Output())
		}
		return styleTag.ReplaceAllString(out.Output(), "")
	}
	if out := run("migrations", "migrate"); !strings.Contains(out, "CreateNotes: migrated") {
		t.Fatalf("migrate said:\n%s", out)
	}

	server := httptest.NewServer(cakehttp.NewServer(app, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler)))
	defer server.Close()
	res, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if cerr := res.Body.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `<li class="list-group-item">Hello from gocake</li>`) || !strings.Contains(string(body), "<title>Notes</title>") {
		t.Fatalf("GET /: %d\n%s", res.StatusCode, body)
	}

	// The page is in the default look: it links the embedded Bootstrap,
	// then the theme stylesheet, and the server serves both.
	for _, link := range []string{
		`<link rel="stylesheet" href="` + view.BootstrapCSS + `">`,
		`<link rel="stylesheet" href="/css/style.css">`,
		`<script src="` + view.ConfirmScript + `" defer></script>`,
	} {
		if !strings.Contains(string(body), link) {
			t.Errorf("GET / does not link %s", link)
		}
	}
	if strings.Index(string(body), "/css/style.css") < strings.Index(string(body), view.BootstrapCSS) {
		t.Error("the theme stylesheet must come after Bootstrap")
	}
	for _, path := range []string{view.BootstrapCSS, "/css/style.css", view.ConfirmScript} {
		res, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %d, want 200", path, res.StatusCode)
		}
	}

	run("migrations", "rollback")
	if out := run("migrations", "status"); !strings.Contains(out, "down  20260201000000  CreateNotes") {
		t.Fatalf("status after rollback said:\n%s", out)
	}
}
