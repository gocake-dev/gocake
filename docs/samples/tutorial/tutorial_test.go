package tutorial_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTutorialStandaloneModule verifies that docs/content/tutorial.md starts
// from an empty directory (`go mod init example.com/blog`), and that the blog
// application builds and migrates cleanly as an external Go module outside the
// repository tree.
func TestTutorialStandaloneModule(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(repoRoot, "docs", "content", "tutorial.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"go mod init example.com/blog",
		"go get github.com/gocake-dev/gocake@latest",
		"go run ./cmd/cake migrations migrate",
		"go run ./cmd/cake server",
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("docs/content/tutorial.md lacks %q", want)
		}
	}

	tmp := t.TempDir()
	blogSrc := filepath.Join(repoRoot, "examples", "blog")
	err = filepath.WalkDir(blogSrc, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(blogSrc, p)
		if err != nil {
			return err
		}
		if rel == "." || strings.HasPrefix(rel, "tmp") || strings.HasSuffix(rel, "_test.go") {
			if d.IsDir() && strings.HasPrefix(rel, "tmp") {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(tmp, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o750)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".go") {
			raw = []byte(strings.ReplaceAll(string(raw), "github.com/gocake-dev/gocake/examples/blog", "example.com/blog"))
		}
		return os.WriteFile(dst, raw, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}

	// Copy go.sum from repo so offline builds resolve without hitting the network.
	goMod := "module example.com/blog\n\ngo 1.27\n\nrequire github.com/gocake-dev/gocake v0.0.0\n\nreplace github.com/gocake-dev/gocake => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if sum, err := os.ReadFile(filepath.Join(repoRoot, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(tmp, "go.sum"), sum, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	runCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}

	bin := filepath.Join(tmp, "cake")
	runCmd("build", "-mod=mod", "-o", bin, "./cmd/cake")

	mig := exec.Command(bin, "migrations", "migrate")
	mig.Dir = tmp
	if out, err := mig.CombinedOutput(); err != nil {
		t.Fatalf("cake migrations migrate failed: %v\n%s", err, out)
	}
}
