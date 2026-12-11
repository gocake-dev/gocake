package bake

import (
	"fmt"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// identifier is what every database name bake writes into code, HTML or a
// path must look like: a table or column name that starts with a letter
// or an underscore and has only letters, digits and underscores
// (ModelCommand's check of column names, applied to tables too). A name
// read from a schema someone else controls can hold quotes, newlines or
// "../"; it never reaches a generated file unless it matches.
var identifier = regexp.MustCompile(`^[a-zA-Z_]\w*$`)

// checkTable refuses a table name that is not an identifier.
func checkTable(table string) error {
	if !identifier.MatchString(table) {
		return fmt.Errorf("%w: unable to bake, a table name must start with a letter or underscore and cannot contain special characters, found %q", ErrBake, table)
	}
	return nil
}

// checkName refuses a model or controller name ("StockMovements") that is
// not an identifier: it becomes Go names, file names and a directory.
func checkName(name string) error {
	if !identifier.MatchString(name) {
		return fmt.Errorf("%w: %q is not a name bake can use: use letters, digits and underscores, starting with a letter", ErrBake, name)
	}
	return nil
}

// checkPrefix refuses a routing prefix ("Admin", "Admin/Reports") unless
// every "/"-separated part is an identifier: it becomes a directory, URLs
// and a comment line.
func checkPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	for p := range strings.SplitSeq(prefix, "/") {
		if !identifier.MatchString(p) {
			return fmt.Errorf("%w: the prefix %q is not a routing prefix: use names of letters, digits and underscores separated by /", ErrBake, prefix)
		}
	}
	return nil
}

// prefixOption returns the --prefix option as a routing prefix, each
// "/"-separated part camelized as BakeCommand::getPrefix does ("admin/
// reports" → "Admin/Reports"): routing.Prefix camelizes it too, so the
// controllers' registered names and the routes agree. The prefix is
// checked with checkPrefix.
func prefixOption(args *console.Arguments) (string, error) {
	prefix, _ := args.Option("prefix")
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "", nil
	}
	parts := strings.Split(prefix, "/")
	for i, p := range parts {
		parts[i] = utility.Camelize(p, "_")
	}
	prefix = strings.Join(parts, "/")
	return prefix, checkPrefix(prefix)
}

// checkPackage refuses a Go package name that is not an identifier (or is
// a keyword), which would otherwise be written into the package clause.
func checkPackage(pkg string) error {
	if !token.IsIdentifier(pkg) || pkg == "_" {
		return fmt.Errorf("%w: %q is not a Go package name", ErrBake, pkg)
	}
	return nil
}

// checkLocalDir refuses a relative directory that leaves the one it is
// relative to ("../x", an absolute path).
func checkLocalDir(option, dir string) error {
	if dir != "" && !filepath.IsLocal(dir) {
		return fmt.Errorf("%w: --%s %q must be a directory below the current one", ErrBake, option, dir)
	}
	return nil
}

// createFile refuses to write through a symlink (including a dangling one)
// before delegating to ConsoleIo.CreateFile.
func createFile(io *console.ConsoleIo, path, contents string, force bool) (bool, error) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return false, fmt.Errorf("%w: refusing to write through symlink %s", ErrBake, path)
	}
	return io.CreateFile(path, contents, force)
}
