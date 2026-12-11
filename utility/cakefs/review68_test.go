package cakefs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// REV-68: methods on the zero File yielded alongside an error must not panic.
func TestZeroFileMethodsNoPanic(t *testing.T) {
	var zero File
	if zero.Name() != "" {
		t.Errorf("Name() = %q", zero.Name())
	}
	if zero.Ext() != "" {
		t.Errorf("Ext() = %q", zero.Ext())
	}
	if zero.Type() != 0 {
		t.Errorf("Type() = %v", zero.Type())
	}
	if zero.IsLink() {
		t.Error("IsLink() = true")
	}
	if zero.IsDir() {
		t.Error("IsDir() = true")
	}
	if zero.IsFile() {
		t.Error("IsFile() = true")
	}
	if _, err := zero.Info(); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("Info() err = %v, want fs.ErrInvalid", err)
	}

	// Verify the File yielded with an error from Find is also safe.
	for f, err := range Find(context.Background(), filepath.Join(t.TempDir(), "missing"), nil) {
		if err == nil {
			t.Fatal("expected error")
		}
		_ = f.Name()
		_ = f.Ext()
		_ = f.Type()
		_ = f.IsLink()
		_ = f.IsDir()
		_ = f.IsFile()
		_, _ = f.Info()
	}
}

// REV-68: Find and FindRecursive keep the directory prefix as given ("./x/a",
// not "x/a") as SPL's getPathname does.
func TestFindKeepsGivenDirectoryPrefix(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "x")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}

	want := "." + string(os.PathSeparator) + "x" + string(os.PathSeparator) + "a"
	var gotFind []string
	for f, err := range Find(context.Background(), "./x", nil) {
		if err != nil {
			t.Fatal(err)
		}
		gotFind = append(gotFind, f.Path)
	}
	if len(gotFind) != 1 || gotFind[0] != want {
		t.Errorf("Find(./x) = %v, want [%q]", gotFind, want)
	}

	var gotRec []string
	for f, err := range FindRecursive(context.Background(), "./x", nil) {
		if err != nil {
			t.Fatal(err)
		}
		gotRec = append(gotRec, f.Path)
	}
	if len(gotRec) != 1 || gotRec[0] != want {
		t.Errorf("FindRecursive(./x) = %v, want [%q]", gotRec, want)
	}
}

// REV-68: CopyDir refuses a destination equal to or inside the source.
func TestCopyDirRefusesDestinationInsideSource(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []string{src, filepath.Join(src, "sub"), filepath.Join(src, "a", "b")} {
		err := CopyDir(context.Background(), src, dst)
		if err == nil || !strings.Contains(err.Error(), "inside source") {
			t.Errorf("CopyDir(%q, %q) = %v, want inside-source error", src, dst, err)
		}
	}
}
