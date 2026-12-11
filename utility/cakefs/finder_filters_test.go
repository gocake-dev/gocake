package cakefs

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// CakePHP's Fs\Iterator classes are the Finder's building blocks and
// are tested one by one over a directory iterator. gocake keeps them
// inside the Finder (specs/cakefs.md), so these cases run each filter
// through the Finder condition that applies it.

// filterTree is FilterIteratorTest's fixture: hidden entries and two
// directories to exclude.
var filterTree = map[string]any{
	"visible.txt": "content",
	".hidden":     "hidden content",
	"file.php":    "<?php",
	"src": map[string]any{
		"Controller.php": "<?php",
		".git":           map[string]any{"config": "git config"},
		"vendor":         map[string]any{"package.php": "<?php"},
		"tests":          map[string]any{"Test.php": "<?php"},
	},
}

// patternTree is PatternFilterIteratorTest's fixture.
var patternTree = map[string]any{
	"src": map[string]any{
		"Controller": map[string]any{"AppController.php": "<?php", "UsersController.php": "<?php"},
		"Model":      map[string]any{"User.php": "<?php", "Post.php": "<?php"},
		"View":       map[string]any{"index.ctp": "<h1>Hello</h1>", "layout.ctp": "<html></html>"},
	},
	"tests": map[string]any{
		"TestCase": map[string]any{"UserTest.php": "<?php", "PostTest.php": "<?php"},
	},
	"README.md":     "# Project",
	"composer.json": "{}",
}

func tree(t *testing.T, layout map[string]any) string {
	t.Helper()
	root := t.TempDir()
	create(t, root, layout)
	return root
}

// Ports: Utility/Fs/Iterator/FilterIteratorTest::testHiddenFileFilterIterator, Utility/Fs/Iterator/FilterIteratorTest::testFileTypeFilterIteratorFiles, Utility/Fs/Iterator/FilterIteratorTest::testFileTypeFilterIteratorDirectories, Utility/Fs/Iterator/FilterIteratorTest::testFileTypeFilterIteratorAll
//
// The hidden-file filter drops dot entries and what is under them; the
// file-type filter is the difference between Files, Directories and All.
func TestFinderHiddenAndTypeFilters(t *testing.T) {
	ctx := context.Background()
	root := tree(t, filterTree)
	wantNames(t, collect(t, new(Finder).In(root).Files(ctx)), "visible.txt", "file.php", "Controller.php", "package.php", "Test.php")
	src := filepath.Join(root, "src")
	flat := func() *Finder { return new(Finder).In(src).Recursive(false).IgnoreHiddenFiles(false) }
	wantNames(t, collect(t, flat().Files(ctx)), "Controller.php")
	wantNames(t, collect(t, flat().Directories(ctx)), ".git", "vendor", "tests")
	wantNames(t, collect(t, flat().All(ctx)), "Controller.php", ".git", "vendor", "tests")
}

// Ports: Utility/Fs/Iterator/FilterIteratorTest::testExcludeDirectoryFilterIterator, Utility/Fs/Iterator/FilterIteratorTest::testExcludeDirectoryFilterIteratorFilesPass, Utility/Fs/Iterator/FilterIteratorTest::testCombineFilters, Utility/Fs/Iterator/FilterIteratorTest::testCallbackFilterIterator
//
// Exclude prunes directories only, combines with the hidden filter, and
// a callback filter sees every entry the walk reaches.
func TestFinderExcludeAndCallbackFilters(t *testing.T) {
	ctx := context.Background()
	root := tree(t, filterTree)
	src := filepath.Join(root, "src")
	wantNames(t, collect(t, new(Finder).In(src).IgnoreHiddenFiles(false).Exclude("vendor").Exclude("tests").Files(ctx)), "Controller.php", "config")
	wantNames(t, collect(t, new(Finder).In(src).Exclude("Controller.php").Files(ctx)), "Controller.php", "package.php", "Test.php")
	wantNames(t, collect(t, new(Finder).In(root).Exclude("vendor").Files(ctx)), "visible.txt", "file.php", "Controller.php", "Test.php")
	isPHP := func(f File, _ string) bool { return strings.HasSuffix(f.Name(), ".php") }
	wantNames(t, collect(t, new(Finder).In(root).IgnoreHiddenFiles(false).Filter(isPHP).Files(ctx)), "file.php", "Controller.php", "package.php", "Test.php")
}

// Ports: Utility/Fs/Iterator/PatternFilterIteratorTest::testFilenameFilterSimplePattern, Utility/Fs/Iterator/PatternFilterIteratorTest::testFilenameFilterMultiplePatterns, Utility/Fs/Iterator/PatternFilterIteratorTest::testFilenameFilterNegatedSinglePattern, Utility/Fs/Iterator/PatternFilterIteratorTest::testFilenameFilterNegatedMultiplePatterns, Utility/Fs/Iterator/PatternFilterIteratorTest::testGlobFilterSimplePattern, Utility/Fs/Iterator/PatternFilterIteratorTest::testGlobFilterMultiplePatterns
//
// Name globs the base name, Pattern the path relative to the searched
// directory; NotName is the negated name filter.
func TestFinderNameAndGlobFilters(t *testing.T) {
	ctx := context.Background()
	root := tree(t, patternTree)
	php := []string{"AppController.php", "UsersController.php", "User.php", "Post.php", "UserTest.php", "PostTest.php"}
	wantNames(t, collect(t, new(Finder).In(root).Name("*.php").Files(ctx)), php...)
	wantNames(t, collect(t, new(Finder).In(root).Name("*.md").Name("*.json").Files(ctx)), "README.md", "composer.json")
	wantNames(t, collect(t, new(Finder).In(root).NotName("*Test.php").Files(ctx)),
		"AppController.php", "UsersController.php", "User.php", "Post.php", "index.ctp", "layout.ctp", "README.md", "composer.json")
	wantNames(t, collect(t, new(Finder).In(root).NotName("*.md").NotName("*.json").Files(ctx)), append(php, "index.ctp", "layout.ctp")...)
	wantNames(t, collect(t, new(Finder).In(root).Pattern("src/**/*.php").Files(ctx)), "AppController.php", "UsersController.php", "User.php", "Post.php")
	wantNames(t, collect(t, new(Finder).In(root).Pattern("**/*Test.php").Pattern("*.md").Files(ctx)), "UserTest.php", "PostTest.php", "README.md")
}

// Ports: Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterEqual, Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterGreaterThan, Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterLessThanOrEqual, Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterNotEqual, Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterLessThan, Utility/Fs/Iterator/PatternFilterIteratorTest::testDepthFilterGreaterThanOrEqual
//
// The depth filter compares the depth below the searched directory with
// each operator.
func TestFinderDepthFilter(t *testing.T) {
	ctx := context.Background()
	root := tree(t, patternTree)
	top := []string{"README.md", "composer.json"}
	deep := []string{"AppController.php", "UsersController.php", "User.php", "Post.php", "index.ctp", "layout.ctp", "UserTest.php", "PostTest.php"}
	for _, c := range []struct {
		level int
		op    DepthOperator
		want  []string
	}{
		{0, DepthEqual, top},
		{1, DepthGreaterThan, deep},
		{0, DepthLessThanOrEqual, top},
		{0, DepthNotEqual, deep},
		{1, DepthLessThan, top},
		{2, DepthGreaterThanOrEqual, deep},
	} {
		wantNames(t, collect(t, new(Finder).In(root).Depth(c.level, c.op).Files(ctx)), c.want...)
	}
}

// Ports: Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterRegex, Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterSinglePattern, Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterMultiplePatterns, Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterMixedPatterns, Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterNegatedSinglePattern, Utility/Fs/Iterator/PatternFilterIteratorTest::testContainsPathFilterNegatedAllowsDirectoryTraversal
//
// The path filter keeps files by substring or regexp, any one of them
// sufficing, and never stops the walk at a directory, negated or not.
func TestFinderContainsPathFilter(t *testing.T) {
	ctx := context.Background()
	root := tree(t, patternTree)
	controllersAndTests := []string{"AppController.php", "UsersController.php", "UserTest.php", "PostTest.php"}
	wantNames(t, collect(t, new(Finder).In(root).
		PathRegexp(regexp.MustCompile(`Controller\.php$`)).PathRegexp(regexp.MustCompile(`Test\.php$`)).Files(ctx)), controllersAndTests...)
	wantNames(t, collect(t, new(Finder).In(root).Path("Model").Files(ctx)), "User.php", "Post.php")
	wantNames(t, collect(t, new(Finder).In(root).Path("Controller").Path("TestCase").Files(ctx)), controllersAndTests...)
	wantNames(t, collect(t, new(Finder).In(root).Path("TestCase").PathRegexp(regexp.MustCompile(`Controller\.php$`)).Files(ctx)), controllersAndTests...)
	wantNames(t, collect(t, new(Finder).In(root).NotPath("Controller").Files(ctx)),
		"User.php", "Post.php", "index.ctp", "layout.ctp", "UserTest.php", "PostTest.php", "README.md", "composer.json")
	// Directories pass the negated filter, so files under src are found.
	wantNames(t, collect(t, new(Finder).In(filepath.Join(root, "src")).NotPath("Controller").Name("User.php").Files(ctx)), "User.php")
}
