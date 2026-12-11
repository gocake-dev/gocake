// Package cakefs ports CakePHP's Cake\Utility\Filesystem and
// Cake\Utility\Fs: listing directories, writing files and copying or
// deleting trees, and the slash-only path helpers Normalize, MakeRelative,
// Join and Matches.
//
// Paths are operating-system paths for the functions that touch the
// disk and forward-slash strings for the path helpers.
package cakefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ErrNotDirectory is returned by DeleteDir for a path that exists but is
// not a directory.
var ErrNotDirectory = errors.New("cakefs: not a directory")

// File is one entry found by Find or FindRecursive: CakePHP's SplFileInfo
// with the pathname as key.
type File struct {
	// Path is the directory given to Find joined with the entry's
	// relative path.
	Path  string
	entry fs.DirEntry
}

// Name is the base name of the entry (SplFileInfo::getFilename).
func (f File) Name() string {
	if f.entry == nil {
		return ""
	}
	return f.entry.Name()
}

// Ext is the part of the name after its last dot, without the dot, or ""
// (SplFileInfo::getExtension).
func (f File) Ext() string {
	if f.entry == nil {
		return ""
	}
	name := f.entry.Name()
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return ""
}

// Type is the entry's type bits as read from the directory, without
// following a symbolic link (SplFileInfo::getType).
func (f File) Type() fs.FileMode {
	if f.entry == nil {
		return 0
	}
	return f.entry.Type()
}

// IsLink reports whether the entry is a symbolic link.
func (f File) IsLink() bool {
	if f.entry == nil {
		return false
	}
	return f.entry.Type()&fs.ModeSymlink != 0
}

// IsDir reports whether the entry is a directory, following a symbolic
// link like SplFileInfo::isDir.
func (f File) IsDir() bool {
	if f.entry == nil {
		return false
	}
	if !f.IsLink() {
		return f.entry.IsDir()
	}
	info, err := os.Stat(f.Path)
	return err == nil && info.IsDir()
}

// IsFile reports whether the entry is a regular file, following a
// symbolic link like SplFileInfo::isFile.
func (f File) IsFile() bool {
	if f.entry == nil {
		return false
	}
	if !f.IsLink() {
		return f.entry.Type().IsRegular()
	}
	info, err := os.Stat(f.Path)
	return err == nil && info.Mode().IsRegular()
}

// Info returns the entry's FileInfo, not following a symbolic link.
func (f File) Info() (fs.FileInfo, error) {
	if f.entry == nil {
		return nil, fs.ErrInvalid
	}
	return f.entry.Info()
}

// Filter selects the entries Find and FindRecursive yield; nil yields
// all. CakePHP's callback filter.
type Filter func(File) bool

// MatchPath is CakePHP's string filter (a RegexIterator over the
// entries): it keeps the entries whose Path re matches.
func MatchPath(re *regexp.Regexp) Filter {
	return func(f File) bool { return re.MatchString(f.Path) }
}

// Find yields the entries of dir, not descending into subdirectories,
// in name order. "." and ".." are never yielded; hidden entries are.
// An error (dir cannot be read, ctx is done) is yielded once with a
// zero File, and the sequence ends.
func Find(ctx context.Context, dir string, filter Filter) iter.Seq2[File, error] {
	return func(yield func(File, error) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			yield(File{}, fmt.Errorf("cakefs: find in `%s`: %w", dir, err))
			return
		}
		prefix := dirPrefix(dir)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				yield(File{}, err)
				return
			}
			f := File{Path: prefix + entry.Name(), entry: entry}
			if filter != nil && !filter(f) {
				continue
			}
			if !yield(f, nil) {
				return
			}
		}
	}
}

// FindRecursive yields the entries below dir, each directory after its
// contents (CakePHP's CHILD_FIRST), in name order. Entries whose name
// starts with a dot are skipped together with everything under them.
// Symbolic links are yielded but not followed. The filter chooses what
// is yielded, not what is descended into. Errors end the sequence as in
// Find.
func FindRecursive(ctx context.Context, dir string, filter Filter) iter.Seq2[File, error] {
	return func(yield func(File, error) bool) {
		findTree(ctx, dir, filter, yield)
	}
}

// findTree yields the tree below dir and reports whether to go on.
func findTree(ctx context.Context, dir string, filter Filter, yield func(File, error) bool) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		yield(File{}, fmt.Errorf("cakefs: find in `%s`: %w", dir, err))
		return false
	}
	prefix := dirPrefix(dir)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			yield(File{}, err)
			return false
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		f := File{Path: prefix + entry.Name(), entry: entry}
		if entry.IsDir() && !findTree(ctx, f.Path, filter, yield) {
			return false
		}
		if filter != nil && !filter(f) {
			continue
		}
		if !yield(f, nil) {
			return false
		}
	}
	return true
}

// DumpFile writes content to filename, creating its missing parent
// directories (mode 0777 less the umask) first. On Unix the file is
// written under an exclusive flock(2), like PHP's LOCK_EX; a new file
// gets mode 0666 less the umask, an existing one keeps its mode.
func DumpFile(ctx context.Context, filename, content string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(filename)
	if err := os.MkdirAll(dir, 0o777); err != nil { //nolint:gosec // parent directories follow the user's umask, like CakePHP's
		return fmt.Errorf("cakefs: failed dumping content to file `%s`: %w", filename, err)
	}
	if err := writeLocked(filename, content); err != nil {
		return fmt.Errorf("cakefs: failed dumping content to file `%s`: %w", filename, err)
	}
	return nil
}

// writeLocked opens filename without truncating it, takes the lock, and
// then truncates and writes, so a reader holding a shared lock never
// sees the file emptied.
func writeLocked(filename, content string) (err error) {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE, 0o666) //nolint:gosec // new files follow the user's umask, like CakePHP's
	if err != nil {
		return err
	}
	defer func() {
		if cerr := file.Close(); err == nil {
			err = cerr
		}
	}()
	if err := lockFile(file); err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err = io.WriteString(file, content)
	return err
}

// Mkdir creates dir and its missing parents, each with exactly mode
// (CakePHP sets umask 0 around mkdir, so the umask does not apply). An
// existing directory is left as it is.
func Mkdir(ctx context.Context, dir string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return nil
	}
	if err := mkdirExact(dir, mode.Perm()); err != nil {
		return fmt.Errorf("cakefs: failed to create directory `%s`: %w", dir, err)
	}
	return nil
}

// mkdirExact creates dir's missing ancestors and dir with mode, setting
// the mode explicitly after each mkdir so that the umask is undone.
func mkdirExact(dir string, mode fs.FileMode) error {
	info, err := os.Stat(dir)
	if err == nil {
		if info.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: dir, Err: ErrNotDirectory}
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := mkdirExact(parent, mode); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, mode); err != nil {
		if info, serr := os.Lstat(dir); serr == nil && info.IsDir() {
			return nil // created meanwhile by someone else
		}
		return err
	}
	return os.Chmod(dir, mode)
}

// DeleteDir removes path and everything below it; symbolic links are
// removed, not followed. A path that does not exist is not an error; one
// that is not a directory is ErrNotDirectory.
func DeleteDir(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cakefs: delete `%s`: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: `%s`", ErrNotDirectory, path)
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("cakefs: delete `%s`: %w", path, err)
	}
	return nil
}

// dirPrefix returns dir with trailing separators stripped plus one OS path
// separator, keeping a leading "./" as SPL's DirectoryIterator::getPathname does.
func dirPrefix(dir string) string {
	return strings.TrimRightFunc(dir, isSeparator) + string(os.PathSeparator)
}

// CopyDir copies the tree below source into destination, creating
// destination (mode 0777 less the umask) if needed. Hidden entries are
// copied, existing files overwritten, and symbolic links followed: a
// link to a directory is copied as a directory, one to a file as a file.
// A destination equal to or inside source, or a link back to a directory
// being copied, is an error rather than an endless copy. The first error
// stops the copy.
func CopyDir(ctx context.Context, source, destination string) error {
	if inside, err := isPathInside(destination, source); err != nil {
		return fmt.Errorf("cakefs: copy `%s`: %w", source, err)
	} else if inside {
		return fmt.Errorf("cakefs: copy `%s`: destination `%s` is inside source", source, destination)
	}
	return copyTree(ctx, source, destination, nil)
}

// isPathInside reports whether target is equal to or below base, resolving
// symlinks along existing path components.
func isPathInside(target, base string) (bool, error) {
	realBase, err := resolvePath(base)
	if err != nil {
		return false, nil // let copyTree report missing/invalid source
	}
	realTarget, err := resolvePath(target)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(realBase, realTarget)
	if err != nil {
		return false, nil
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))), nil
}

// resolvePath returns an absolute path with symlinks resolved for the deepest
// existing prefix of p, appending any non-existent trailing segments.
func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
	}
}

// copyTree copies source into destination; ancestors are the source
// directories being copied, for the cycle check.
func copyTree(ctx context.Context, source, destination string, ancestors []fs.FileInfo) error {
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("cakefs: copy `%s`: %w", source, err)
	}
	for _, ancestor := range ancestors {
		if os.SameFile(ancestor, sourceInfo) {
			return fmt.Errorf("cakefs: copy `%s`: symbolic link cycle", source)
		}
	}
	ancestors = append(ancestors, sourceInfo)
	if err := os.MkdirAll(destination, 0o777); err != nil { //nolint:gosec // copied directories follow the user's umask, like CakePHP's
		return fmt.Errorf("cakefs: copy to `%s`: %w", destination, err)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return fmt.Errorf("cakefs: copy `%s`: %w", source, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := File{Path: filepath.Join(source, entry.Name()), entry: entry}
		target := filepath.Join(destination, entry.Name())
		if f.IsDir() {
			if err := copyTree(ctx, f.Path, target, ancestors); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(f.Path, target); err != nil {
			return fmt.Errorf("cakefs: copy `%s`: %w", f.Path, err)
		}
	}
	return nil
}

// copyFile copies the contents of source over target, as PHP's copy():
// a new target gets mode 0666 less the umask.
func copyFile(source, target string) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666) //nolint:gosec // copied files follow the user's umask, like PHP's copy()
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, in)
	return err
}
