package cakefs

import (
	"context"
	"fmt"
	"iter"
	"os"
	"regexp"
	"slices"
	"strings"
)

// DepthOperator compares an entry's depth with the level given to
// Finder.Depth (CakePHP's Fs\Enum\DepthOperator).
type DepthOperator int

// The depth comparisons. An entry directly in a searched directory has
// depth 0.
const (
	DepthEqual DepthOperator = iota
	DepthNotEqual
	DepthLessThan
	DepthGreaterThan
	DepthLessThanOrEqual
	DepthGreaterThanOrEqual
)

// String is the operator as CakePHP writes it: "==", "!=", "<", ">",
// "<=" or ">=".
func (op DepthOperator) String() string {
	switch op {
	case DepthEqual:
		return "=="
	case DepthNotEqual:
		return "!="
	case DepthLessThan:
		return "<"
	case DepthGreaterThan:
		return ">"
	case DepthLessThanOrEqual:
		return "<="
	case DepthGreaterThanOrEqual:
		return ">="
	}
	return fmt.Sprintf("DepthOperator(%d)", int(op))
}

// compare reports whether depth op level holds. An unknown operator
// holds for nothing.
func (op DepthOperator) compare(depth, level int) bool {
	switch op {
	case DepthEqual:
		return depth == level
	case DepthNotEqual:
		return depth != level
	case DepthLessThan:
		return depth < level
	case DepthGreaterThan:
		return depth > level
	case DepthLessThanOrEqual:
		return depth <= level
	case DepthGreaterThanOrEqual:
		return depth >= level
	}
	return false
}

// finderMode is CakePHP's FinderMode: what kind of entry is yielded.
type finderMode int

const (
	modeFiles finderMode = iota
	modeDirectories
	modeAll
)

type depthRule struct {
	op    DepthOperator
	level int
}

// Finder searches directory trees with chained conditions, CakePHP's
// Fs\Finder. The zero value is ready to use: it searches recursively and
// skips hidden entries. Every condition method adds to the Finder and
// returns it; Files, Directories and All run the search with the
// conditions as they are at the time of the call.
//
// Conditions of the same kind are alternatives (Name("*.css") and
// Name("*.js") keep either), different kinds must all hold. A Finder is
// not safe for concurrent modification.
type Finder struct {
	paths           []string
	names           []string
	notNames        []string
	exclude         []string
	pathPatterns    []string
	pathRegexps     []*regexp.Regexp
	notPathPatterns []string
	notPathRegexps  []*regexp.Regexp
	globPatterns    []string
	depths          []depthRule
	filters         []func(File, string) bool
	showHidden      bool
	flat            bool
}

// In adds a directory to search. Several directories are searched one
// after the other, in the order they were added.
func (f *Finder) In(dir string) *Finder {
	f.paths = append(f.paths, dir)
	return f
}

// Name keeps the entries whose base name matches the glob pattern (see
// Matches).
func (f *Finder) Name(pattern string) *Finder {
	f.names = append(f.names, pattern)
	return f
}

// NotName drops the entries whose base name matches the glob pattern.
func (f *Finder) NotName(pattern string) *Finder {
	f.notNames = append(f.notNames, pattern)
	return f
}

// Exclude skips every directory with this base name, at any depth,
// together with everything under it. Files of that name are kept.
func (f *Finder) Exclude(name string) *Finder {
	f.exclude = append(f.exclude, name)
	return f
}

// Path keeps the files whose path, with forward slashes, contains
// substring (normalized like Normalize). Directories are not filtered by
// Path, so that the files under them can be reached.
func (f *Finder) Path(substring string) *Finder {
	f.pathPatterns = append(f.pathPatterns, Normalize(substring, false))
	return f
}

// PathRegexp keeps the files whose path, with forward slashes, matches
// re. It is an alternative to the Path substrings.
func (f *Finder) PathRegexp(re *regexp.Regexp) *Finder {
	f.pathRegexps = append(f.pathRegexps, re)
	return f
}

// NotPath drops the files whose path, with forward slashes, contains
// substring. Directories are still entered.
func (f *Finder) NotPath(substring string) *Finder {
	f.notPathPatterns = append(f.notPathPatterns, Normalize(substring, false))
	return f
}

// NotPathRegexp drops the files whose path, with forward slashes,
// matches re.
func (f *Finder) NotPathRegexp(re *regexp.Regexp) *Finder {
	f.notPathRegexps = append(f.notPathRegexps, re)
	return f
}

// Pattern keeps the entries whose path relative to the searched
// directory matches the glob pattern (see Matches): "src/**/*.go".
func (f *Finder) Pattern(glob string) *Finder {
	f.globPatterns = append(f.globPatterns, glob)
	return f
}

// Filter keeps the entries for which keep returns true. keep gets the
// entry and its forward-slash path relative to the searched directory.
// All filters must keep an entry; they run after every other condition.
func (f *Finder) Filter(keep func(file File, relativePath string) bool) *Finder {
	f.filters = append(f.filters, keep)
	return f
}

// Depth keeps the entries whose depth compares with level by op; an
// entry directly in a searched directory has depth 0. Several Depth
// conditions must all hold, so two of them make a range. Directories
// are entered whatever their depth.
func (f *Finder) Depth(level int, op DepthOperator) *Finder {
	f.depths = append(f.depths, depthRule{op: op, level: level})
	return f
}

// IgnoreHiddenFiles chooses whether entries whose name starts with a
// dot are skipped, with everything under them. They are by default.
func (f *Finder) IgnoreHiddenFiles(ignore bool) *Finder {
	f.showHidden = !ignore
	return f
}

// Recursive chooses whether subdirectories are searched. They are by
// default; without, only the entries directly in each searched directory
// are yielded.
func (f *Finder) Recursive(recursive bool) *Finder {
	f.flat = !recursive
	return f
}

// Files yields the regular files (following symbolic links) that meet
// the conditions, in name order within each directory. A directory that
// cannot be read, or a done ctx, is yielded once as an error with a
// zero File and ends the sequence.
func (f *Finder) Files(ctx context.Context) iter.Seq2[File, error] {
	return f.search(ctx, modeFiles)
}

// Directories yields the directories (following symbolic links) that
// meet the conditions, each before its contents. Errors are yielded as
// in Files.
func (f *Finder) Directories(ctx context.Context) iter.Seq2[File, error] {
	return f.search(ctx, modeDirectories)
}

// All yields the files, directories and other entries that meet the
// conditions, each directory before its contents. Errors are yielded as
// in Files.
func (f *Finder) All(ctx context.Context) iter.Seq2[File, error] {
	return f.search(ctx, modeAll)
}

// search snapshots the conditions and returns the walk over every
// searched directory.
func (f *Finder) search(ctx context.Context, mode finderMode) iter.Seq2[File, error] {
	w := &walk{ctx: ctx, mode: mode, f: *f}
	w.f.paths = slices.Clone(f.paths)
	w.f.names = slices.Clone(f.names)
	w.f.notNames = slices.Clone(f.notNames)
	w.f.exclude = slices.Clone(f.exclude)
	w.f.pathPatterns = slices.Clone(f.pathPatterns)
	w.f.pathRegexps = slices.Clone(f.pathRegexps)
	w.f.notPathPatterns = slices.Clone(f.notPathPatterns)
	w.f.notPathRegexps = slices.Clone(f.notPathRegexps)
	w.f.globPatterns = slices.Clone(f.globPatterns)
	w.f.depths = slices.Clone(f.depths)
	w.f.filters = slices.Clone(f.filters)
	w.nameRes = compileGlobs(w.f.names)
	w.notNameRes = compileGlobs(w.f.notNames)
	w.globRes = compileGlobs(w.f.globPatterns)
	return func(yield func(File, error) bool) {
		for _, base := range w.f.paths {
			if !w.dir(base, base, 0, yield) {
				return
			}
		}
	}
}

// walk is one run of a Finder over its directories.
type walk struct {
	ctx        context.Context
	mode       finderMode
	f          Finder
	nameRes    []*regexp.Regexp
	notNameRes []*regexp.Regexp
	globRes    []*regexp.Regexp
}

// dir yields what meets the conditions in dir, whose entries are at
// depth, and reports whether to go on.
func (w *walk) dir(base, dir string, depth int, yield func(File, error) bool) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		yield(File{}, fmt.Errorf("cakefs: find in `%s`: %w", dir, err))
		return false
	}
	prefix := strings.TrimRightFunc(dir, isSeparator) + string(os.PathSeparator)
	for _, entry := range entries {
		if err := w.ctx.Err(); err != nil {
			yield(File{}, err)
			return false
		}
		file := File{Path: prefix + entry.Name(), entry: entry}
		if !w.enter(file) {
			continue
		}
		// Like RecursiveDirectoryIterator, a symbolic link to a
		// directory is not entered.
		descend := entry.IsDir() && !w.f.flat
		// Files mode lists leaves only: a directory is never yielded,
		// even when it is not entered.
		self := w.mode != modeFiles || !entry.IsDir()
		if self && w.keep(base, file, depth) && !yield(file, nil) {
			return false
		}
		if descend && !w.dir(base, file.Path, depth+1, yield) {
			return false
		}
	}
	return true
}

// isSeparator reports whether r is a path separator ("/", and "\\" on
// Windows).
func isSeparator(r rune) bool { return r == '/' || r == os.PathSeparator }

// enter applies the conditions that are checked while walking: an entry
// they reject is neither yielded nor entered.
func (w *walk) enter(file File) bool {
	name := file.Name()
	if !w.f.showHidden && strings.HasPrefix(name, ".") {
		return false
	}
	if len(w.f.exclude) > 0 && file.IsDir() && slices.Contains(w.f.exclude, name) {
		return false
	}
	if file.IsDir() {
		return true
	}
	path := Normalize(file.Path, false)
	if (len(w.f.notPathPatterns) > 0 || len(w.f.notPathRegexps) > 0) &&
		containsPath(path, w.f.notPathPatterns, w.f.notPathRegexps) {
		return false
	}
	if (len(w.f.pathPatterns) > 0 || len(w.f.pathRegexps) > 0) &&
		!containsPath(path, w.f.pathPatterns, w.f.pathRegexps) {
		return false
	}
	return true
}

// containsPath reports whether path contains one of substrings or
// matches one of regexps.
func containsPath(path string, substrings []string, regexps []*regexp.Regexp) bool {
	for _, s := range substrings {
		if strings.Contains(path, s) {
			return true
		}
	}
	for _, re := range regexps {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// keep applies the conditions on what is yielded, in CakePHP's order:
// kind, names, depth, globs, then the callbacks.
func (w *walk) keep(base string, file File, depth int) bool {
	switch w.mode {
	case modeFiles:
		if !file.IsFile() {
			return false
		}
	case modeDirectories:
		if !file.IsDir() {
			return false
		}
	case modeAll:
	}
	if len(w.nameRes) > 0 && !matchesAnyCompiled(w.nameRes, file.Name()) {
		return false
	}
	if len(w.notNameRes) > 0 && matchesAnyCompiled(w.notNameRes, file.Name()) {
		return false
	}
	for _, rule := range w.f.depths {
		if !rule.op.compare(depth, rule.level) {
			return false
		}
	}
	if len(w.globRes) == 0 && len(w.f.filters) == 0 {
		return true
	}
	relative := MakeRelative(file.Path, base)
	if len(w.globRes) > 0 && !matchesAnyCompiled(w.globRes, relative) {
		return false
	}
	for _, keep := range w.f.filters {
		if !keep(file, relative) {
			return false
		}
	}
	return true
}

func compileGlobs(patterns []string) []*regexp.Regexp {
	if len(patterns) == 0 {
		return nil
	}
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = compileGlob(p)
	}
	return out
}

// matchesAnyCompiled reports whether name matches one of the precompiled glob patterns.
func matchesAnyCompiled(patterns []*regexp.Regexp, name string) bool {
	for _, re := range patterns {
		if matchGlob(re, name) {
			return true
		}
	}
	return false
}
