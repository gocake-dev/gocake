package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTemplates(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"Posts/index.html", "Posts/view.html", "layout/default.html", "Posts/notes.txt", ".git/x.html"} {
		write(t, filepath.Join(dir, p), "x")
	}
	got, err := Templates(context.Background(), dir, "Posts/*.html")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Posts/index.html", "Posts/view.html"}; !slices.Equal(got, want) {
		t.Errorf("Templates = %q, want %q", got, want)
	}
	got, err = Templates(context.Background(), dir, "**.html")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Posts/index.html", "Posts/view.html", "layout/default.html"}; !slices.Equal(got, want) {
		t.Errorf("Templates = %q, want %q", got, want)
	}
}

func TestPublish(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "plugin", "webroot")
	target := filepath.Join(root, "app", "webroot", "plugin")
	write(t, filepath.Join(source, "css", "plugin.css"), "a{}")
	write(t, filepath.Join(target, "stale.js"), "old")
	if err := Publish(context.Background(), source, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "stale.js")); err == nil {
		t.Error("stale file survived")
	}
	if got, _ := os.ReadFile(filepath.Join(target, "css", "plugin.css")); string(got) != "a{}" {
		t.Errorf("copied css = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(target, ".published")); string(got) != source+"\n" {
		t.Errorf(".published = %q", got)
	}
}

func TestSources(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"main.go", "main_test.go", "app/app.go", "vendor/lib/lib.go", "app/testdata/x.go", ".cache/y.go", "README.md"} {
		write(t, filepath.Join(dir, p), "x")
	}
	got, err := Sources(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "app", "app.go"), filepath.Join(dir, "main.go")}
	if !slices.Equal(got, want) {
		t.Errorf("Sources = %q, want %q", got, want)
	}
}
