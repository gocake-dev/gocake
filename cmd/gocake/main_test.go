package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGocakeNewCLIHelpAndValidation(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"gocake", "--help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "gocake new <app-name>") {
		t.Fatalf("help: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"gocake", "new"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "missing <app-name>") {
		t.Fatalf("missing arg: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	existing := t.TempDir()
	if err := os.WriteFile(filepath.Join(existing, "keep.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"gocake", "new", existing}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "not empty") {
		t.Fatalf("non-empty dir without --force: code=%d err=%q", code, errOut.String())
	}
}

func TestGocakeNewEndToEndBuildAndTest(t *testing.T) {
	parentDir := t.TempDir()
	appDir := filepath.Join(parentDir, "demoapp")

	var out, errOut bytes.Buffer
	code := run([]string{"gocake", "new", appDir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("gocake new failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	expectedFiles := []string{
		"go.mod",
		".gitignore",
		"AGENTS.md",
		"application.go",
		"application_test.go",
		"cmd/cake/main.go",
		"config/routes.go",
		"migrations/migrations.go",
		"migrations/20260201000000_create_items.go",
		"model/item.go",
		"controller/home_controller.go",
		"controller/items_controller.go",
		"templates/layout/default.html",
		"templates/Home/index.html",
		"webroot/css/style.css",
	}
	for _, rel := range expectedFiles {
		full := filepath.Join(appDir, filepath.FromSlash(rel))
		if _, err := os.Stat(full); err != nil {
			t.Errorf("missing generated file %s: %v", rel, err)
		}
	}

	agentsData, err := os.ReadFile(filepath.Join(appDir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"scaffold.Scaffold[E]",
		"authentication",
		"cake inspect",
		"cake routes",
		"skills/gocake/SKILL.md",
		"cakehttp.DevCsrfConfig",
		"GOCAKE_DEV_COOKIE_SUFFIX",
		"webroot",
	} {
		if !strings.Contains(string(agentsData), want) {
			t.Errorf("AGENTS.md missing %q", want)
		}
	}
	assertAgentWorkflow(t, string(agentsData))

	goModRaw, err := os.ReadFile(filepath.Join(appDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goModRaw), "module demoapp") || !strings.Contains(string(goModRaw), "require github.com/gocake-dev/gocake") {
		t.Fatalf("unexpected go.mod:\n%s", goModRaw)
	}
	useCheckout(t, appDir)

	runGo := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = appDir
		cmd.Env = append(os.Environ(), "GOPROXY=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	runGo("build", "./...")
	runGo("test", "-count=1", "./...")

	appGoData, err := os.ReadFile(filepath.Join(appDir, "application.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(appGoData), `os.Getenv("APP_FULL_BASE_URL")`) || !strings.Contains(string(appGoData), `os.Getenv("APP_BASE_URL")`) {
		t.Fatalf("generated application.go should check APP_FULL_BASE_URL with APP_BASE_URL fallback:\n%s", appGoData)
	}
}

// useCheckout makes the generated application in appDir build offline
// against this checkout.
func useCheckout(t *testing.T, appDir string) {
	t.Helper()
	worktreeRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	goModPath := filepath.Join(appDir, "go.mod")
	goModRaw, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatal(err)
	}

	// Wire local replace to this worktree and copy indirect/direct module requirements
	// from the worktree's go.mod so offline build/test works without resolving third-party test graphs.
	worktreeMod, err := os.ReadFile(filepath.Join(worktreeRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var extraReqs strings.Builder
	inRequire := false
	for _, line := range strings.Split(string(worktreeMod), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "require ("):
			inRequire = true
			extraReqs.WriteString(line + "\n")
		case inRequire && trimmed == ")":
			inRequire = false
			extraReqs.WriteString(line + "\n")
		case inRequire:
			extraReqs.WriteString(line + "\n")
		case strings.HasPrefix(trimmed, "require "):
			extraReqs.WriteString(line + "\n")
		}
	}
	updatedGoMod := string(goModRaw) + "\n" + extraReqs.String() + "\nreplace github.com/gocake-dev/gocake => " + worktreeRoot + "\n"
	if err := os.WriteFile(goModPath, []byte(updatedGoMod), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed go.sum from the worktree so offline build/test verifies checksums without network.
	if sumData, err := os.ReadFile(filepath.Join(worktreeRoot, "go.sum")); err == nil {
		if werr := os.WriteFile(filepath.Join(appDir, "go.sum"), sumData, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
}

// assertAgentWorkflow checks the discovery workflow the AGENTS.md of a web
// application opens with, and its size: under 2,000 tokens.
func assertAgentWorkflow(t *testing.T, agents string) {
	t.Helper()
	start := strings.Index(agents, "## Start here")
	if start < 0 {
		t.Fatalf("AGENTS.md has no Start here section:\n%s", agents)
	}
	if first := strings.Index(agents, "\n## "); first+1 != start {
		t.Errorf("Start here must be the first section of AGENTS.md")
	}
	for _, want := range []string{
		"go run ./cmd/cake inspect --resource Items --json",
		"go run ./cmd/cake capabilities show scaffold",
		"go run ./cmd/cake inspect --summary",
		"go test ./...",
		"| CRUD | `capabilities show scaffold`, `migrations` |",
		"| JWT and ownership | `capabilities show auth`, `scaffold` |",
		"| Boolean/zero updates | `capabilities show orm` |",
		"| Webhooks and outbound HTTP | `capabilities show client` |",
		"| Validation and status codes | `capabilities show errors` |",
		"| Frontend integration | `cake inspect --openapi`, `cake inspect --ts-types` |",
		"before searching module-cache source",
		"s.Writes",
		"read-only",
		// The Authorize example denies by default.
		"authentication.IdentityFromRequest(c.(*ItemsController).Request()) == nil",
		`cakehttp.NewHTTPError(http.StatusUnauthorized, "authentication required")`,
	} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md missing %q", want)
		}
	}
	if strings.Contains(agents, "return nil // or an error") {
		t.Errorf("the Authorize example of AGENTS.md allows every caller")
	}
	if len(agents) > 4000 {
		t.Errorf("AGENTS.md is %d bytes, want at most 4000 (under 2,000 tokens)", len(agents))
	}
}
