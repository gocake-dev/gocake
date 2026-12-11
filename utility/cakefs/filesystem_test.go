package cakefs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// create builds a tree under root: a string value is a file's content,
// a map a directory (FsFixture::create).
func create(t *testing.T, root string, tree map[string]any) {
	t.Helper()
	for name, value := range tree {
		path := filepath.Join(root, name)
		switch v := value.(type) {
		case string:
			if err := os.WriteFile(path, []byte(v), 0o600); err != nil {
				t.Fatal(err)
			}
		case map[string]any:
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			create(t, path, v)
		}
	}
}

// names collects the names a sequence yields, failing on an error.
func names(t *testing.T, seq func(func(File, error) bool)) []string {
	t.Helper()
	var out []string
	for f, err := range seq {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f.Name())
	}
	return out
}

// Ports: Utility/FilesystemTest::testMkdir
//
// Commands create nested output directories in one call; CakePHP sets
// the umask to 0 so the requested mode is what every new level gets.
func TestMkdir(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tests", "first", "second", "third")
	if err := Mkdir(context.Background(), path, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"tests", "tests/first", "tests/first/second", "tests/first/second/third"} {
		info, err := os.Stat(filepath.Join(root, dir))
		if err != nil || !info.IsDir() {
			t.Fatalf("%s: not a directory (%v)", dir, err)
		}
		if got := info.Mode().Perm(); got != 0o750 {
			t.Errorf("%s: mode %o, want 750", dir, got)
		}
	}
	// An existing directory is accepted and not changed.
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Mkdir(context.Background(), path, 0o755); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o700 {
		t.Errorf("existing directory's mode changed to %o", info.Mode().Perm())
	}
}

// A file in the way is CakePHP's "Failed to create directory" exception.
func TestMkdirFileInTheWay(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{"file": "x"})
	err := Mkdir(context.Background(), filepath.Join(root, "file", "sub"), 0o755)
	if err == nil {
		t.Fatal("Mkdir below a file succeeded")
	}
	if err := Mkdir(context.Background(), filepath.Join(root, "file"), 0o755); err == nil {
		t.Fatal("Mkdir over a file succeeded")
	}
}

// Ports: Utility/FilesystemTest::testDumpFile
//
// Generated files are written with DumpFile, including empty ones and
// ones in directories that do not exist yet; rewriting a longer file
// with shorter content must not leave its tail behind.
func TestDumpFile(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(root, "foo.txt")
	if err := DumpFile(ctx, path, "bar"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "bar" {
		t.Errorf("content %q, want bar", got)
	}
	path = filepath.Join(root, "empty.txt")
	if err := DumpFile(ctx, path, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "" {
		t.Errorf("content %q (%v), want empty", got, err)
	}
	path = filepath.Join(root, "a", "b", "c.txt")
	if err := DumpFile(ctx, path, "long content"); err != nil {
		t.Fatal(err)
	}
	if err := DumpFile(ctx, path, "short"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "short" {
		t.Errorf("content %q, want short", got)
	}
}

// An existing file keeps its mode, and a directory in the way is an
// error, not a silent no-op.
func TestDumpFileModeAndErrors(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(root, "script.sh")
	create(t, root, map[string]any{"script.sh": "old", "dir": map[string]any{}})
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := DumpFile(ctx, path, "new"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o700 {
		t.Errorf("mode %o, want 700", info.Mode().Perm())
	}
	if err := DumpFile(ctx, filepath.Join(root, "dir"), "x"); err == nil {
		t.Error("DumpFile onto a directory succeeded")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := DumpFile(cancelled, filepath.Join(root, "n.txt"), "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled DumpFile: %v", err)
	}
}

// Ports: Utility/FilesystemTest::testCopyDir
//
// Plugin assets are copied into webroot with CopyDir: nested and hidden
// files come along, and existing files are overwritten.
func TestCopyDir(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "src")
	create(t, root, map[string]any{"src": map[string]any{
		"css":        map[string]any{"app.css": "body{}", "empty": map[string]any{}},
		".htaccess":  "deny",
		"robots.txt": "new",
	}})
	dest := filepath.Join(root, "dest")
	create(t, root, map[string]any{"dest": map[string]any{"robots.txt": "an older and longer text"}})
	if err := CopyDir(context.Background(), source, dest); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"css/app.css": "body{}", ".htaccess": "deny", "robots.txt": "new"} {
		if got, err := os.ReadFile(filepath.Join(dest, path)); err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", path, got, err, want)
		}
	}
	if info, err := os.Stat(filepath.Join(dest, "css", "empty")); err != nil || !info.IsDir() {
		t.Errorf("empty directory not copied: %v", err)
	}
	// A destination that does not exist yet, several levels deep.
	if err := CopyDir(context.Background(), source, filepath.Join(root, "x", "y")); err != nil {
		t.Fatal(err)
	}
	if err := CopyDir(context.Background(), filepath.Join(root, "missing"), filepath.Join(root, "z")); err == nil {
		t.Error("copying a missing source succeeded")
	}
}

// Symbolic links are followed like PHP's isDir and copy(), and a link
// back to an ancestor is an error instead of an endless copy.
func TestCopyDirLinks(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{
		"src":   map[string]any{"a.txt": "a"},
		"other": map[string]any{"b.txt": "b"},
	})
	source := filepath.Join(root, "src")
	if err := os.Symlink(filepath.Join(root, "other"), filepath.Join(source, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "a.txt"), filepath.Join(source, "linkfile")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "dest")
	if err := CopyDir(context.Background(), source, dest); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "linkdir", "b.txt")); string(got) != "b" {
		t.Errorf("linked directory content %q", got)
	}
	if info, err := os.Lstat(filepath.Join(dest, "linkfile")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("linked file not copied as a file: %v", err)
	}
	if err := os.Symlink(source, filepath.Join(source, "loop")); err != nil {
		t.Fatal(err)
	}
	if err := CopyDir(context.Background(), source, filepath.Join(root, "dest2")); err == nil {
		t.Error("copying a link cycle succeeded")
	}
}

// Ports: Utility/FilesystemTest::testDeleteDir
//
// Cache and asset clearing delete whole trees, empty directories
// included; a missing path is already deleted and a file is refused.
func TestDeleteDir(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	create(t, root, map[string]any{"Core": map[string]any{
		"AbstractFactory": map[string]any{
			"test.php":    "some text content",
			"other.php":   "Some more text content",
			"Invalid.csv": "Something else",
		},
		"AnEmptyFolder":   map[string]any{},
		"badlocation.php": "some bad content",
		".hidden":         "x",
	}})
	if err := DeleteDir(ctx, filepath.Join(root, "Core")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Core")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Core still there: %v", err)
	}
	if err := DeleteDir(ctx, filepath.Join(root, "Core")); err != nil {
		t.Errorf("deleting a missing directory: %v", err)
	}
	create(t, root, map[string]any{"file.txt": "x"})
	if err := DeleteDir(ctx, filepath.Join(root, "file.txt")); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("deleting a file: %v", err)
	}
}

// Ports: Utility/FilesystemTest::testDeleteDirWithLinks
//
// A link inside the tree is removed, never followed: its target outside
// the tree must survive.
func TestDeleteDirWithLinks(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fs_links_test")
	outside := filepath.Join(root, "outside")
	create(t, root, map[string]any{
		"fs_links_test": map[string]any{"target": map[string]any{}},
		"outside":       map[string]any{"keep.txt": "keep"},
	})
	link := filepath.Join(path, "link")
	if err := os.Symlink(filepath.Join(path, "target"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(path, "out")); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDir(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("link still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Errorf("link target outside the tree was deleted: %v", err)
	}
}

// Ports: Utility/FilesystemTest::testFindRecursive
//
// The recursive listing skips hidden directories with their contents and
// yields each directory after what it holds.
func TestFindRecursive(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{
		"file1.php": "content",
		"file2.txt": "content",
		".hidden":   map[string]any{"secret.php": "should not see this"},
		".env":      "x",
		"subdir":    map[string]any{"file3.php": "content", "deeper": map[string]any{"file4.php": "c"}},
	})
	got := names(t, FindRecursive(context.Background(), root, nil))
	want := []string{"file1.php", "file2.txt", "file4.php", "deeper", "file3.php", "subdir"}
	if !slices.Equal(got, want) {
		t.Errorf("FindRecursive = %q, want %q", got, want)
	}
	// The filter selects what is yielded, not what is entered.
	got = names(t, FindRecursive(context.Background(), root, MatchPath(regexp.MustCompile(`\.php$`))))
	if want := []string{"file1.php", "file4.php", "file3.php"}; !slices.Equal(got, want) {
		t.Errorf("filtered FindRecursive = %q, want %q", got, want)
	}
}

// Ports: Utility/FilesystemTest::testFind
//
// The plain listing stays at the top level and includes directories.
func TestFind(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{
		"file1.php": "content",
		"file2.txt": "content",
		".hidden":   "x",
		"subdir":    map[string]any{"file3.php": "should not see this (non-recursive)"},
	})
	got := names(t, Find(context.Background(), root, nil))
	if want := []string{".hidden", "file1.php", "file2.txt", "subdir"}; !slices.Equal(got, want) {
		t.Errorf("Find = %q, want %q", got, want)
	}
	for f, err := range Find(context.Background(), root, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if f.Path != filepath.Join(root, f.Name()) {
			t.Errorf("Path %q for %q", f.Path, f.Name())
		}
	}
}

// Ports: Utility/FilesystemTest::testFindWithCustomFilter
//
// A callback filter sees each entry's type and extension.
func TestFindWithCustomFilter(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{
		"file1.php": "content",
		"file2.txt": "content",
		"file3.php": "content",
		"subdir":    map[string]any{},
		"dir.php":   map[string]any{},
	})
	filter := func(f File) bool { return f.IsFile() && f.Ext() == "php" }
	got := names(t, Find(context.Background(), root, filter))
	if want := []string{"file1.php", "file3.php"}; !slices.Equal(got, want) {
		t.Errorf("Find = %q, want %q", got, want)
	}
}

// File's predicates follow links like SplFileInfo, Type does not, and
// Ext is the text after the last dot.
func TestFileInfo(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{"a.tar.gz": "x", "noext": "x", "d": map[string]any{}})
	if err := os.Symlink(filepath.Join(root, "d"), filepath.Join(root, "ld")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "broken")); err != nil {
		t.Fatal(err)
	}
	got := map[string]File{}
	for f, err := range Find(context.Background(), root, nil) {
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name()] = f
	}
	if ext := got["a.tar.gz"].Ext(); ext != "gz" {
		t.Errorf("Ext = %q", ext)
	}
	if ext := got["noext"].Ext(); ext != "" {
		t.Errorf("Ext = %q", ext)
	}
	ld := got["ld"]
	if !ld.IsDir() || !ld.IsLink() || ld.IsFile() || ld.Type()&fs.ModeSymlink == 0 {
		t.Errorf("link to a directory: dir %v link %v file %v", ld.IsDir(), ld.IsLink(), ld.IsFile())
	}
	if b := got["broken"]; b.IsDir() || b.IsFile() || !b.IsLink() {
		t.Error("broken link reported as a directory or file")
	}
	if info, err := got["noext"].Info(); err != nil || info.Size() != 1 {
		t.Errorf("Info: %v", err)
	}
}

// Errors and cancellation end the sequence with one error; breaking out
// of the loop stops the walk.
func TestFindErrors(t *testing.T) {
	root := t.TempDir()
	create(t, root, map[string]any{"a": "x", "b": "x", "sub": map[string]any{"c": "x"}})
	for _, seq := range []func(func(File, error) bool){
		Find(context.Background(), filepath.Join(root, "missing"), nil),
		FindRecursive(context.Background(), filepath.Join(root, "missing"), nil),
	} {
		var errs int
		for _, err := range seq {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("error %v, want not exist", err)
			}
			errs++
		}
		if errs != 1 {
			t.Errorf("%d errors, want 1", errs)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range FindRecursive(ctx, root, nil) {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled walk: %v", err)
		}
	}
	var n int
	for _, err := range FindRecursive(context.Background(), root, nil) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		break
	}
	if n != 1 {
		t.Errorf("break: %d iterations", n)
	}
	if err := os.Chmod(filepath.Join(root, "sub"), 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Join(root, "sub"), 0o700) }()
	var sawErr bool
	for _, err := range FindRecursive(context.Background(), root, nil) {
		if err != nil {
			sawErr = errors.Is(err, fs.ErrPermission)
		}
	}
	if !sawErr {
		t.Error("unreadable subdirectory gave no error")
	}
}
