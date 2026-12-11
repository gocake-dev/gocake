package cakefs

import (
	"context"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// finderTree is FinderTest's fixture: an application layout with a
// hidden file in webroot.
var finderTree = map[string]any{
	"src": map[string]any{
		"Controller": map[string]any{
			"AppController.php":   "<?php",
			"UsersController.php": "<?php",
		},
		"Model": map[string]any{
			"Entity": map[string]any{"User.php": "<?php"},
			"Table":  map[string]any{"UsersTable.php": "<?php"},
		},
		"View": map[string]any{"layout.php": "<?php"},
	},
	"tests": map[string]any{
		"TestCase": map[string]any{
			"Controller": map[string]any{"UsersControllerTest.php": "<?php"},
		},
	},
	"webroot": map[string]any{
		".htaccess": "rules",
		"index.php": "<?php",
		"css":       map[string]any{"style.css": "body {}"},
		"js":        map[string]any{"app.js": "console.log();"},
	},
}

// finderRoot builds finderTree in a temporary directory and returns it.
func finderRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	create(t, root, finderTree)
	return root
}

// collect gathers what a search yields, failing on an error.
func collect(t *testing.T, seq iter.Seq2[File, error]) []File {
	t.Helper()
	var out []File
	for f, err := range seq {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

func fileNames(files []File) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Name()
	}
	slices.Sort(out)
	return out
}

func joinedPaths(files []File) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = filepath.ToSlash(f.Path)
	}
	return strings.Join(out, ",")
}

func wantNames(t *testing.T, files []File, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := fileNames(files); !slices.Equal(got, want) {
		t.Errorf("names = %q, want %q", got, want)
	}
}

func wantIn(t *testing.T, s, sub string, in bool) {
	t.Helper()
	if strings.Contains(s, sub) != in {
		t.Errorf("%q contains %q = %v, want %v", s, sub, !in, in)
	}
}

// Ports: Utility/Fs/FinderTest::testBasicFind, Utility/Fs/FinderTest::testMultiplePaths, Utility/Fs/FinderTest::testMultipleInPaths, Utility/Fs/FinderTest::testChaining, Utility/Fs/FinderTest::testEmptyDirectory
//
// The Finder is how bake, the asset commands and plugin loading walk an
// application tree: a plain search lists every file below each
// directory given, one directory after the other.
func TestFinderBasics(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	files := collect(t, new(Finder).In(src).Files(ctx))
	wantNames(t, files, "AppController.php", "UsersController.php", "User.php", "UsersTable.php", "layout.php")
	if !strings.HasPrefix(files[0].Path, src+string(os.PathSeparator)) {
		t.Errorf("Path = %q, want it under %q", files[0].Path, src)
	}

	files = collect(t, new(Finder).In(src).In(filepath.Join(root, "tests")).Files(ctx))
	if len(files) != 6 {
		t.Errorf("two directories: %d files, want 6", len(files))
	}
	files = collect(t, new(Finder).In(filepath.Join(src, "Controller")).In(filepath.Join(src, "View")).Name("*.php").Files(ctx))
	wantNames(t, files, "AppController.php", "UsersController.php", "layout.php")

	f := new(Finder)
	if f.In(src).Name("*.php").Exclude("View").Depth(3, DepthLessThan) != f {
		t.Error("the condition methods do not return the Finder")
	}

	if err := os.Mkdir(filepath.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if files := collect(t, new(Finder).In(filepath.Join(root, "empty")).Files(ctx)); len(files) != 0 {
		t.Errorf("empty directory: %d files", len(files))
	}
}

// Ports: Utility/Fs/FinderTest::testNamePattern, Utility/Fs/FinderTest::testGlobPatternSimpleWildcard, Utility/Fs/FinderTest::testGlobPatternRecursiveWildcard, Utility/Fs/FinderTest::testGlobPatternWithPath, Utility/Fs/FinderTest::testGlobPatternMultipleExtensions, Utility/Fs/FinderTest::testMultipleNamePatterns
//
// Name matches the base name only, at any depth, and several names are
// alternatives: how a command picks templates or assets by extension.
func TestFinderName(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	webroot := filepath.Join(root, "webroot")
	wantNames(t, collect(t, new(Finder).In(src).Name("*Controller.php").Files(ctx)), "AppController.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(root).Name("*.css").Files(ctx)), "style.css")
	if files := collect(t, new(Finder).In(src).Name("*.php").Files(ctx)); len(files) != 5 {
		t.Errorf("*.php: %d files, want 5", len(files))
	}
	wantNames(t, collect(t, new(Finder).In(src).Name("User*.php").Files(ctx)), "User.php", "UsersTable.php", "UsersController.php")
	for _, ext := range []string{"js", "css"} {
		files := collect(t, new(Finder).In(webroot).Name("*."+ext).Files(ctx))
		if len(files) != 1 || files[0].Ext() != ext {
			t.Errorf("*.%s: %v", ext, fileNames(files))
		}
	}
	wantNames(t, collect(t, new(Finder).In(webroot).Name("*.css").Name("*.js").Files(ctx)), "style.css", "app.js")
}

// Ports: Utility/Fs/FinderTest::testNotName, Utility/Fs/FinderTest::testNotNameMultiple, Utility/Fs/FinderTest::testNameWithNotName, Utility/Fs/FinderTest::testConflictingNameFilters
//
// NotName removes what Name let through, so the two combine into
// "every PHP file except the controllers".
func TestFinderNotName(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	wantNames(t, collect(t, new(Finder).In(src).Name("*.php").NotName("*Controller.php").Files(ctx)), "User.php", "UsersTable.php", "layout.php")
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "webroot")).Name("*.*").NotName("*.php").NotName(".htaccess").Files(ctx)), "style.css", "app.js")
	wantNames(t, collect(t, new(Finder).In(src).Name("User*.php").NotName("*Table.php").Files(ctx)), "User.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(src).Name("*Controller.php").NotName("*Controller.php").Files(ctx)))
}

// Ports: Utility/Fs/FinderTest::testExclude, Utility/Fs/FinderTest::testExcludeMultiple, Utility/Fs/FinderTest::testExcludeNestedDirectory, Utility/Fs/FinderTest::testGlobPatternWithExclude, Utility/Fs/FinderTest::testPatternWithExclude, Utility/Fs/FinderTest::testDirectoriesWithExclude
//
// Exclude prunes a directory by name wherever it appears, so a vendor
// tree is never even read.
func TestFinderExclude(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	paths := joinedPaths(collect(t, new(Finder).In(root).Exclude("tests").Exclude("webroot").Files(ctx)))
	wantIn(t, paths, "TestCase", false)
	wantIn(t, paths, "webroot", false)
	wantIn(t, paths, "src", true)

	paths = joinedPaths(collect(t, new(Finder).In(root).Name("*.php").Exclude("tests").Exclude("webroot").Exclude("View").Files(ctx)))
	wantIn(t, paths, "tests", false)
	wantIn(t, paths, "webroot", false)
	wantIn(t, paths, "View", false)
	wantIn(t, paths, "Controller", true)

	nested := t.TempDir()
	create(t, nested, map[string]any{"project": map[string]any{"src": map[string]any{
		"file1.php": "<?php",
		"vendor": map[string]any{
			"package1": map[string]any{"file2.php": "<?php", "src": map[string]any{"deep.php": "<?php"}},
			"package2": map[string]any{"file3.php": "<?php"},
		},
	}}})
	// An unreadable directory under vendor shows that it is not entered.
	locked := filepath.Join(nested, "project", "src", "vendor", "package2")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	wantNames(t, collect(t, new(Finder).In(filepath.Join(nested, "project")).Exclude("vendor").Files(ctx)), "file1.php")

	for _, f := range []*Finder{
		new(Finder).In(src).Name("*.php").Exclude("Controller"),
		new(Finder).In(root).Pattern("src/**/*.php").Exclude("Controller"),
	} {
		paths = joinedPaths(collect(t, f.Files(ctx)))
		wantIn(t, paths, "Controller", false)
		wantIn(t, paths, "Model", true)
	}

	wantNames(t, collect(t, new(Finder).In(src).Exclude("Model").Directories(ctx)), "Controller", "View")
}

// Ports: Utility/Fs/FinderTest::testPath, Utility/Fs/FinderTest::testNotPath, Utility/Fs/FinderTest::testComplexFiltering, Utility/Fs/FinderTest::testMultiplePathPatternsOr, Utility/Fs/FinderTest::testGlobPatternSpecificDirectory, Utility/Fs/FinderTest::testNameAndPathCombination
//
// Path and NotPath look for a substring anywhere in a file's path; they
// never stop the walk at a directory, so deeper matches are found.
func TestFinderPath(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	paths := joinedPaths(collect(t, new(Finder).In(root).Path("Controller").Files(ctx)))
	wantIn(t, paths, "Controller", true)
	wantIn(t, paths, "Model", false)

	paths = joinedPaths(collect(t, new(Finder).In(src).NotPath("Controller").Files(ctx)))
	wantIn(t, paths, "Controller", false)
	wantIn(t, paths, "Model", true)

	wantNames(t, collect(t, new(Finder).In(src).Name("*.php").Path("Model").NotPath("Entity").Files(ctx)), "UsersTable.php")
	wantNames(t, collect(t, new(Finder).In(src).Path("Controller").Path("Entity").Files(ctx)), "AppController.php", "UsersController.php", "User.php")
	wantNames(t, collect(t, new(Finder).In(src).Path("Controller").Name("*Controller.php").Files(ctx)), "AppController.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(root).Name("User*.php").Path("Table").Files(ctx)), "UsersTable.php")

	// Substrings are matched against the path with forward slashes.
	wantNames(t, collect(t, new(Finder).In(root).Path(`Model\Table`).Files(ctx)), "UsersTable.php")
}

// Ports: Utility/Fs/FinderTest::testRegexPathPattern, Utility/Fs/FinderTest::testRegexPathPatternWithDelimiters
//
// CakePHP takes a path condition starting with a delimiter as a PCRE
// pattern; gocake takes a compiled regexp (specs/cakefs.md).
func TestFinderPathRegexp(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	paths := joinedPaths(collect(t, new(Finder).In(root).PathRegexp(regexp.MustCompile(`Controller`)).Files(ctx)))
	wantIn(t, paths, "UsersController.php", true)
	wantIn(t, paths, "Model", false)
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "src")).PathRegexp(regexp.MustCompile(`Model/(Entity|Table)`)).Files(ctx)), "User.php", "UsersTable.php")
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "src")).NotPathRegexp(regexp.MustCompile(`Model/`)).Files(ctx)), "AppController.php", "UsersController.php", "layout.php")
}

// Ports: Utility/Fs/FinderTest::testPatternMethod, Utility/Fs/FinderTest::testPatternMethodControllers, Utility/Fs/FinderTest::testPatternMethodMultiple, Utility/Fs/FinderTest::testPatternMethodCssFiles, Utility/Fs/FinderTest::testMultiplePatterns, Utility/Fs/FinderTest::testNoMatches
//
// Pattern globs the path relative to the searched directory, so one
// condition selects a subtree and a file name at once.
func TestFinderPattern(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	if files := collect(t, new(Finder).In(root).Pattern("src/**/*.php").Files(ctx)); len(files) != 5 {
		t.Errorf("src/**/*.php: %v", fileNames(files))
	}
	wantNames(t, collect(t, new(Finder).In(root).Pattern("src/Controller/*.php").Files(ctx)), "AppController.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(root).Pattern("src/**/*Controller.php").Files(ctx)), "AppController.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(root).Pattern("webroot/**/*.css").Files(ctx)), "style.css")
	wantNames(t, collect(t, new(Finder).In(root).Pattern("**/*.css").Pattern("**/*.js").Files(ctx)), "style.css", "app.js")
	wantNames(t, collect(t, new(Finder).In(root).Pattern("**/*.nonexistent").Files(ctx)))
}

// Ports: Utility/Fs/FinderTest::testPatternWithDepth, Utility/Fs/FinderTest::testPatternWithMultipleInPaths, Utility/Fs/FinderTest::testDepthZero, Utility/Fs/FinderTest::testDepth
//
// Pattern is relative to each searched directory in turn, and combines
// with Depth.
func TestFinderPatternAndDepth(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	wantNames(t, collect(t, new(Finder).In(src).Pattern("**/*.php").Depth(1, DepthEqual).Files(ctx)), "AppController.php", "UsersController.php", "layout.php")
	wantNames(t, collect(t, new(Finder).In(src).In(filepath.Join(root, "tests")).Pattern("**/*Controller*.php").Files(ctx)),
		"AppController.php", "UsersController.php", "UsersControllerTest.php")
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "webroot")).Depth(0, DepthEqual).Files(ctx)), "index.php")
	if files := collect(t, new(Finder).In(src).Depth(3, DepthLessThan).Files(ctx)); len(files) != 5 {
		t.Errorf("depth < 3: %v", fileNames(files))
	}
	wantNames(t, collect(t, new(Finder).In(src).Depth(1, DepthEqual).Files(ctx)), "AppController.php", "UsersController.php", "layout.php")
}

// Ports: Utility/Fs/FinderTest::testDepthNotEqual, Utility/Fs/FinderTest::testDepthGreaterThan, Utility/Fs/FinderTest::testDepthLessThanOrEqual, Utility/Fs/FinderTest::testDepthGreaterThanOrEqual, Utility/Fs/FinderTest::testDepthRangeQuery
//
// Each operator compares the depth below the searched directory; two
// Depth conditions make a range.
func TestFinderDepthOperators(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	create(t, root, finderTree)
	src := filepath.Join(root, "src")
	if err := os.WriteFile(filepath.Join(src, "top.php"), []byte("<?php"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := []string{"AppController.php", "UsersController.php", "User.php", "UsersTable.php", "layout.php"}
	for _, op := range []DepthOperator{DepthNotEqual, DepthGreaterThan} {
		wantNames(t, collect(t, new(Finder).In(src).Depth(0, op).Files(ctx)), all...)
	}
	wantNames(t, collect(t, new(Finder).In(src).Depth(1, DepthLessThanOrEqual).Files(ctx)), "top.php", "AppController.php", "UsersController.php", "layout.php")
	wantNames(t, collect(t, new(Finder).In(src).Depth(1, DepthGreaterThanOrEqual).Files(ctx)), all...)
	wantNames(t, collect(t, new(Finder).In(src).Depth(0, DepthGreaterThan).Depth(2, DepthLessThan).Files(ctx)), "AppController.php", "UsersController.php", "layout.php")

	for op, s := range map[DepthOperator]string{DepthEqual: "==", DepthNotEqual: "!=", DepthLessThan: "<", DepthGreaterThan: ">", DepthLessThanOrEqual: "<=", DepthGreaterThanOrEqual: ">="} {
		if op.String() != s {
			t.Errorf("%d.String() = %q, want %q", int(op), op.String(), s)
		}
	}
}

// Ports: Utility/Fs/FinderTest::testIgnoreHiddenFiles, Utility/Fs/FinderTest::testIgnoreHiddenFilesByDefault, Utility/Fs/FinderTest::testIgnoreHiddenFilesFalse, Utility/Fs/FinderTest::testNonRecursiveIgnoresHiddenFiles
//
// Dot files such as .htaccess and .git are skipped unless asked for, so
// a search never wanders into version-control metadata by accident.
func TestFinderHiddenFiles(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	webroot := filepath.Join(root, "webroot")
	wantNames(t, collect(t, new(Finder).In(webroot).IgnoreHiddenFiles(false).Files(ctx)), ".htaccess", "index.php", "style.css", "app.js")
	wantNames(t, collect(t, new(Finder).In(webroot).Files(ctx)), "index.php", "style.css", "app.js")
	wantNames(t, collect(t, new(Finder).In(webroot).IgnoreHiddenFiles(false).Recursive(false).Files(ctx)), ".htaccess", "index.php")

	test := t.TempDir()
	create(t, test, map[string]any{"visible.txt": "content", ".hidden": "hidden content"})
	wantNames(t, collect(t, new(Finder).In(test).Recursive(false).Files(ctx)), "visible.txt")
}

// Ports: Utility/Fs/FinderTest::testRecursiveFalse, Utility/Fs/FinderTest::testNonRecursiveWithFiles, Utility/Fs/FinderTest::testNonRecursiveWithNameFilter, Utility/Fs/FinderTest::testNonRecursiveMultipleDirectories, Utility/Fs/FinderTest::testDirectoriesNonRecursive, Utility/Fs/FinderTest::testDirectoriesWithNamePattern
//
// Recursive(false) lists only what is directly in each directory.
func TestFinderNonRecursive(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	wantNames(t, collect(t, new(Finder).In(src).Recursive(false).Files(ctx)))

	test := t.TempDir()
	create(t, test, map[string]any{
		"top.php": "<?php", "another.php": "<?php", "ignore.txt": "text",
		"subdir": map[string]any{"deep.php": "<?php"},
		"dir1":   map[string]any{"a.txt": "content"},
		"dir2":   map[string]any{"b.txt": "content"},
	})
	wantNames(t, collect(t, new(Finder).In(test).Recursive(false).Files(ctx)), "top.php", "another.php", "ignore.txt")
	wantNames(t, collect(t, new(Finder).In(test).Recursive(false).Name("*.php").Files(ctx)), "top.php", "another.php")
	wantNames(t, collect(t, new(Finder).In(filepath.Join(test, "dir1")).In(filepath.Join(test, "dir2")).Recursive(false).Files(ctx)), "a.txt", "b.txt")

	wantNames(t, collect(t, new(Finder).In(src).Recursive(false).Directories(ctx)), "Controller", "Model", "View")
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "tests")).Name("*Case").Recursive(false).Directories(ctx)), "TestCase")
}

// Ports: Utility/Fs/FinderTest::testDirectories, Utility/Fs/FinderTest::testDirectoriesWithDepth, Utility/Fs/FinderTest::testAllMode, Utility/Fs/FinderTest::testAllModeRecursive
//
// Directories and All yield directories before their contents, which
// is the order a copy or a listing needs.
func TestFinderDirectoriesAndAll(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	dirs := collect(t, new(Finder).In(src).Directories(ctx))
	var order []string
	for _, d := range dirs {
		order = append(order, d.Name())
	}
	if want := []string{"Controller", "Model", "Entity", "Table", "View"}; !slices.Equal(order, want) {
		t.Errorf("Directories = %q, want %q", order, want)
	}
	wantNames(t, collect(t, new(Finder).In(src).Depth(0, DepthEqual).Directories(ctx)), "Controller", "Model", "View")

	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("#"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantNames(t, collect(t, new(Finder).In(src).Depth(0, DepthEqual).All(ctx)), "Controller", "Model", "View", "README.md")
	items := collect(t, new(Finder).In(filepath.Join(src, "Model")).All(ctx))
	var names []string
	for _, f := range items {
		names = append(names, map[bool]string{true: "dir ", false: "file "}[f.IsDir()]+f.Name())
	}
	if want := []string{"dir Entity", "file User.php", "dir Table", "file UsersTable.php"}; !slices.Equal(names, want) {
		t.Errorf("All = %q, want %q", names, want)
	}
}

// Ports: Utility/Fs/FinderTest::testFilterSingleCallback, Utility/Fs/FinderTest::testFilterMultipleCallbacks, Utility/Fs/FinderTest::testFilterWithRelativePath, Utility/Fs/FinderTest::testFilterWithOtherFilters, Utility/Fs/FinderTest::testFilterNoMatches
//
// A callback sees the entry and its path relative to the searched
// directory, and runs after the other conditions.
func TestFinderFilter(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	src := filepath.Join(root, "src")
	contains := func(s string) func(File, string) bool {
		return func(f File, _ string) bool { return strings.Contains(f.Name(), s) }
	}
	wantNames(t, collect(t, new(Finder).In(src).Filter(contains("Controller")).Files(ctx)), "AppController.php", "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(src).Filter(contains("User")).Filter(func(f File, _ string) bool {
		return !strings.Contains(f.Name(), "Table")
	}).Files(ctx)), "User.php", "UsersController.php")

	var relative []string
	files := collect(t, new(Finder).In(root).Filter(func(_ File, rel string) bool {
		relative = append(relative, rel)
		return strings.HasPrefix(rel, "src")
	}).Files(ctx))
	if len(files) != 5 || !slices.Contains(relative, "src/Model/Entity/User.php") || !slices.Contains(relative, "webroot/index.php") {
		t.Errorf("files %q, relative paths seen %q", fileNames(files), relative)
	}

	wantNames(t, collect(t, new(Finder).In(src).Name("*Controller.php").Filter(func(f File, _ string) bool {
		return len(f.Name()) > 18
	}).Files(ctx)), "UsersController.php")
	wantNames(t, collect(t, new(Finder).In(src).Filter(contains("NonExistent")).Files(ctx)))
}

// A directory that cannot be read and a cancelled context end the search
// with one error, as Find does; PHP throws UnexpectedValueException.
func TestFinderErrors(t *testing.T) {
	root := finderRoot(t)
	var errs []error
	for _, err := range new(Finder).In(filepath.Join(root, "missing")).In(root).Files(context.Background()) {
		errs = append(errs, err)
	}
	if len(errs) != 1 || !errors.Is(errs[0], os.ErrNotExist) {
		t.Errorf("missing directory: %v", errs)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	errs = nil
	for _, err := range new(Finder).In(root).All(ctx) {
		errs = append(errs, err)
	}
	if len(errs) != 1 || !errors.Is(errs[0], context.Canceled) {
		t.Errorf("cancelled: %v", errs)
	}

	// The conditions are those at the time Files is called.
	f := new(Finder).In(filepath.Join(root, "webroot")).Name("*.css")
	seq := f.Files(context.Background())
	f.Name("*.js")
	wantNames(t, collect(t, seq), "style.css")
}

// A symbolic link to a directory is listed (and counts as a directory)
// but not entered, like RecursiveDirectoryIterator without
// FOLLOW_SYMLINKS.
func TestFinderLinks(t *testing.T) {
	ctx := context.Background()
	root := finderRoot(t)
	link := filepath.Join(root, "src", "Linked")
	if err := os.Symlink(filepath.Join(root, "webroot"), link); err != nil {
		t.Fatal("symbolic link:", err)
	}
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "src")).Depth(0, DepthEqual).Directories(ctx)), "Controller", "Linked", "Model", "View")
	wantIn(t, joinedPaths(collect(t, new(Finder).In(filepath.Join(root, "src")).Files(ctx))), "index.php", false)
}
