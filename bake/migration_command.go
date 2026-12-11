package bake

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
)

// reservedMigrationNames are the names a migration type cannot have in its
// package: the wiring's Source. The plugin asks for a prefix for PHP's
// reserved words instead, as PHP class names are case-insensitive; a
// camelized Go name never is a keyword.
var reservedMigrationNames = []string{"Source"}

// MigrationCommand is `cake bake migration <Name> [fields...]`, the
// Migrations plugin's BakeMigrationCommand: it writes a migration named
// <Name> to config/<--source>/<version>_<name>.go, with the action and
// table its name says (CreateUsers creates users, DropUsers drops it) and
// the columns its fields describe in the column grammar
// (migrations.ParseFields), and rewrites the package's migrations.go so
// that Source registers it. The version is the current UTC time,
// YYYYMMDDHHMMSS, moved on by a second while a migration has it.
type MigrationCommand struct {
	console.BaseCommand
	now func() time.Time
}

// NewMigrationCommand returns the command. An application adds it as
// `bake migration` (and, as the plugin does, may add it as `migrations
// create` too).
func NewMigrationCommand() *MigrationCommand { return &MigrationCommand{now: time.Now} }

// Description describes the command in the help listing.
func (c *MigrationCommand) Description() string { return "Bake migration class." }

// BuildOptionParser defines the options. The name and the fields are
// positional arguments; their number is open, so none is declared.
func (c *MigrationCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(`Create a blank or generated migration: cake bake migration <Name> [fields...].
The name's prefix says what the migration does to which table:
CreateUsers creates users, DropUsers drops it, AlterUsers and
AddRoleToUsers, RemoveRoleFromUsers, AlterRoleOnUsers change it.

Fields use the column grammar {name}:{type}{?}[{length}]:{index}:{indexName},
all but the name optional: "?" makes the column nullable, the index is
"unique", "primary" or another word for a plain index. Without a type the
name decides it (id integer, created/modified/*_at datetime, string
otherwise).

The type "references" (or "references?" for a nullable column) adds a
foreign key: {name}:references[:{table}], the table guessed from the name
(user_id references users) when it is not given.

	cake bake migration CreateUsers email:string:unique name:string?[100] created modified
	cake bake migration CreatePosts title:string user_id:references
	cake bake migration AddCategoryIdToArticles category_id:references:categories
	cake bake migration RemoveRoleFromUsers role`).
		SetEpilog("Add and Create migrations are reverted by `migrations rollback`; Alter and Remove migrations cannot be, as in the plugin.").
		AddOptions(
			console.OptionConfig{Name: "source", Short: "s", Default: "migrations", Help: "Name of the folder under config/ in which the migration should be saved."},
			console.OptionConfig{Name: "package", Help: "The Go package of the file; the folder's name by default."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing file if a migration already exists with the same name."},
		)
}

// Execute bakes the migration.
func (c *MigrationCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	all := args.Arguments()
	if len(all) == 0 {
		return console.CodeError, io.Abort("You must provide a name to bake a migration", console.CodeError)
	}
	argv := make([]string, len(all))
	for i, a := range all {
		argv[i] = fmt.Sprint(a)
	}
	name, err := MigrationName(argv[0])
	if err != nil {
		return console.CodeError, io.Abort(err.Error(), console.CodeError)
	}
	if slices.Contains(reservedMigrationNames, name) {
		prefix, err := io.Ask("Reserved keywords cannot be used for class names. What prefix would you like to use? Defaults to `Migration`.", "Migration")
		if err != nil {
			return console.CodeError, err
		}
		if name, err = MigrationName(prefix + name); err != nil {
			return console.CodeError, io.Abort(err.Error(), console.CodeError)
		}
	}
	m, err := NewMigration(name, argv[1:])
	if err != nil {
		return console.CodeError, io.Abort(err.Error(), console.CodeError)
	}
	source, _ := args.Option("source")
	if err := checkLocalDir("source", source); err != nil {
		return console.CodeError, io.Abort(err.Error(), console.CodeError)
	}
	dir := filepath.Join("config", source)
	pkg, _ := args.Option("package")
	if pkg == "" {
		if pkg, err = PackageName(dir); err != nil {
			return console.CodeError, err
		}
	}
	src, err := m.Source(pkg)
	if err != nil {
		return console.CodeError, io.Abort(err.Error(), console.CodeError)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return console.CodeError, err
	}
	same, err := c.sameName(io, args, dir, entries, m)
	if err != nil {
		return console.CodeError, err
	}
	version := c.version(dir)
	if _, err := createFile(io, filepath.Join(dir, m.File(version)), string(src), false); err != nil {
		return console.CodeError, err
	}
	// The old migration goes only once the new one is written, so a failed
	// write never leaves the application with neither.
	if err := removeMigrations(io, same); err != nil {
		return console.CodeError, err
	}
	if err := deleteGitkeep(io, dir); err != nil {
		return console.CodeError, err
	}
	w, err := MigrationsWiring(dir, pkg)
	if err != nil {
		return console.CodeError, err
	}
	if err := writeWiring(io, dir, MigrationsFile, w); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

// sameName returns the migrations of dir with m's name: none, or with
// --force the ones to delete once the new migration is written; without
// --force a name already taken is refused, as the plugin does.
func (c *MigrationCommand) sameName(io *console.ConsoleIo, args *console.Arguments, dir string, entries []os.DirEntry, m *Migration) ([]string, error) {
	var same []string
	for _, e := range entries {
		if f := migrationFile.FindStringSubmatch(e.Name()); f != nil && strings.TrimPrefix(e.Name(), f[1]) == m.fileSuffix() {
			same = append(same, filepath.Join(dir, e.Name()))
		}
	}
	if len(same) == 0 {
		return nil, nil
	}
	if force, _ := args.BooleanOption("force"); !force {
		return nil, io.Abort(fmt.Sprintf("A migration with the name `%s` already exists. Please use a different name.", m.Name), console.CodeError)
	}
	io.Info(fmt.Sprintf("A migration with the name `%s` already exists, it will be deleted.", m.Name))
	return same, nil
}

// removeMigrations deletes the migrations --force replaces. A file that
// cannot be deleted is an error: two migrations of one name would be two
// types of one name in the package.
func removeMigrations(io *console.ConsoleIo, files []string) error {
	for _, file := range files {
		io.Info(fmt.Sprintf("Deleting migration file `%s`...", file))
		if err := os.Remove(file); err != nil {
			return fmt.Errorf("%w: an error occurred while deleting `%s`: %w", ErrBake, file, err)
		}
		io.Success(fmt.Sprintf("Deleted `%s`", file))
	}
	return nil
}

// version returns the new migration's version: now in UTC, a second later
// for every version a file of dir already has.
func (c *MigrationCommand) version(dir string) int64 {
	for offset := 0; ; offset++ {
		ts := c.now().UTC().Add(time.Duration(offset) * time.Second).Format("20060102150405")
		matches, _ := filepath.Glob(filepath.Join(dir, ts+"_*.go"))
		if len(matches) == 0 {
			v, _ := strconv.ParseInt(ts, 10, 64)
			return v
		}
	}
}
