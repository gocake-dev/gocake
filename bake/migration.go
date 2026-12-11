package bake

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/utility"
)

// The actions of a migration's name, the plugin's
// BakeMigrationCommand::detectAction.
const (
	ActionCreateTable = "create_table"
	ActionDropTable   = "drop_table"
	ActionAddField    = "add_field"
	ActionDropField   = "drop_field"
	ActionAlterField  = "alter_field"
	ActionAlterTable  = "alter_table"
)

var (
	createOrDrop = regexp.MustCompile(`^(Create|Drop)(.*)`)
	addTo        = regexp.MustCompile(`^(Add).+?(?:To)(.*)`)
	removeFrom   = regexp.MustCompile(`^(Remove).+?(?:From)(.*)`)
	alterOn      = regexp.MustCompile(`^(Alter).+?(?:On)(.*)`)
	alterTable   = regexp.MustCompile(`^(Alter)(.*)`)
)

// DetectAction returns the action a migration's name says and the table
// it acts on: CreateUsers is (ActionCreateTable, "users"),
// AddRoleToUsers (ActionAddField, "users"). A name with no action gives
// ("", "").
func DetectAction(name string) (action, table string) {
	if m := createOrDrop.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]) + "_table", utility.Underscore(m[2])
	}
	for _, r := range []struct {
		re     *regexp.Regexp
		action string
	}{{addTo, ActionAddField}, {removeFrom, ActionDropField}, {alterOn, ActionAlterField}, {alterTable, ActionAlterTable}} {
		if m := r.re.FindStringSubmatch(name); m != nil {
			return r.action, utility.Underscore(m[2])
		}
	}
	return "", ""
}

// Migration is a migration to bake: its name, and the action, table and
// columns its name and field arguments describe.
type Migration struct {
	// Name is the migration's type name ("CreateUsers").
	Name   string
	Action string
	Table  string
	// The fields of the column grammar (migrations.ParseFields).
	Fields      []migrations.ParsedField
	Indexes     []migrations.ParsedIndex
	PrimaryKey  []string
	ForeignKeys []migrations.ParsedForeignKey
}

var migrationName = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]+$`)

// MigrationName returns the type name of a migration named name,
// camelized as the plugin does ("create_users" is CreateUsers). A name
// that does not make one is an ErrBake error with the plugin's message.
func MigrationName(name string) (string, error) {
	n := utility.Camelize(name, "_")
	if !migrationName.MatchString(n) {
		return "", fmt.Errorf(`%w: the className is not correct. The className can only contain "A-Z" and "0-9" and has to start with a letter`, ErrBake)
	}
	return n, nil
}

// NewMigration reads a migration from its name and its field arguments in
// the column grammar (migrations.ParseFields). As in the plugin, fields
// need a name with an action, and a primary key cannot be added to an
// existing table.
func NewMigration(name string, fields []string) (*Migration, error) {
	n, err := MigrationName(name)
	if err != nil {
		return nil, err
	}
	m := &Migration{Name: n}
	if m.Fields, err = migrations.ParseFields(fields); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBake, err)
	}
	// ParseFields has checked the grammar, so the rest cannot fail.
	m.Indexes, _ = migrations.ParseIndexes(fields)
	m.PrimaryKey, _ = migrations.ParsePrimaryKey(fields)
	m.ForeignKeys, _ = migrations.ParseForeignKeys(fields)
	m.Action, m.Table = DetectAction(n)
	if m.Action == "" && len(m.Fields) > 0 {
		return nil, fmt.Errorf("%w: when applying fields the migration name should start with one of the following prefixes: `Create`, `Drop`, `Add`, `Remove`, `Alter`", ErrBake)
	}
	if (m.Action == ActionAlterTable || m.Action == ActionAddField) && len(m.PrimaryKey) > 0 {
		return nil, fmt.Errorf("%w: adding a primary key to an already existing table is not supported", ErrBake)
	}
	return m, nil
}

// File returns the migration's file name for version:
// 20240101120000_create_users.go.
func (m *Migration) File(version int64) string {
	return strconv.FormatInt(version, 10) + m.fileSuffix()
}

// fileSuffix is the file name after the version: _create_users.go.
func (m *Migration) fileSuffix() string { return "_" + utility.Underscore(m.Name) + ".go" }

var migrationTemplate = template.Must(template.ParseFS(templateFS, "templates/migration/*.tmpl"))

// Source returns the formatted Go source of the migration in the package
// pkg, the plugin's skeleton template in Go: a create_table migration is
// one builder chain ending in Create, a drop_table one drops the table,
// and the others change the existing table (the plugin's update()): an
// add_field or alter_table migration adds the fields, an alter_field one
// changes them, a drop_field one removes them and their indexes.
// `references` fields add their foreign keys unless the fields are
// removed.
func (m *Migration) Source(pkg string) ([]byte, error) {
	if err := checkPackage(pkg); err != nil {
		return nil, err
	}
	data := map[string]any{"Package": pkg, "Name": m.Name, "Table": m.Table, "Action": m.Action}
	data["ChangeDoc"] = comment("Change is the migration's change method: `migrations migrate` runs it, " + rollbackDoc(m.Action))
	switch m.Action {
	case "":
		data["Doc"] = "is a migration of its own."
	case ActionDropTable:
		data["Doc"] = fmt.Sprintf("drops the %s table.", m.Table)
		data["Body"] = fmt.Sprintf("return m.Table(%q, nil).Drop(ctx)", m.Table)
	case ActionCreateTable:
		data["Doc"] = fmt.Sprintf("creates the %s table.", m.Table)
		data["Body"] = m.tableCode()
	default:
		data["Doc"] = fmt.Sprintf("changes the %s table.", m.Table)
		data["Body"] = m.tableCode()
	}
	return renderWith(migrationTemplate, "migration.go.tmpl", data)
}

// rollbackDoc says what `migrations rollback` does with a baked Change of
// the action: the recording adapter inverts only creating tables, adding
// columns, indexes and foreign keys and renaming columns, so a migration
// that drops, removes or changes something cannot be rolled back.
func rollbackDoc(action string) string {
	const irreversible = "and `migrations rollback` cannot revert it: %s cannot be undone from Change alone. To make it revertible, replace Change with Up and Down."
	switch action {
	case ActionCreateTable:
		return "and `migrations rollback` reverts it by dropping the table."
	case ActionAddField, ActionAlterTable:
		return "and `migrations rollback` reverts it by removing what it adds."
	case ActionDropTable:
		return fmt.Sprintf(irreversible, "dropping a table")
	case ActionDropField:
		return fmt.Sprintf(irreversible, "removing a column or an index")
	case ActionAlterField:
		return fmt.Sprintf(irreversible, "changing a column")
	}
	return "and `migrations rollback` reverts it when it only creates tables, adds columns, indexes and foreign keys or renames columns; anything else cannot be undone from Change alone, so write Up and Down instead."
}

// tableCode is the Change body of a migration that creates or changes a
// table: the builder with every column, index and foreign key, created or
// updated. A created table with a primary key of its own has no
// automatic id (the plugin's $autoId = false and addPrimaryKey).
func (m *Migration) tableCode() string {
	tableOptions := "nil"
	if m.Action == ActionCreateTable && len(m.PrimaryKey) > 0 {
		tableOptions = `migration.Options{"id": false, "primary_key": ` + stringSlice(m.PrimaryKey) + "}"
	}
	calls := []string{fmt.Sprintf("return m.Table(%q, %s)", m.Table, tableOptions)}
	switch m.Action {
	case ActionDropField:
		for _, f := range m.Fields {
			calls = append(calls, fmt.Sprintf("RemoveColumn(%q)", f.Name))
		}
		for _, i := range m.Indexes {
			calls = append(calls, fmt.Sprintf("RemoveIndex(%s)", quoteArgs(i.Columns)))
		}
	default:
		method := "AddColumn"
		if m.Action == ActionAlterField {
			method = "ChangeColumn"
		}
		for _, f := range m.Fields {
			calls = append(calls, fmt.Sprintf("%s(%q, %s, %s)", method, f.Name, columnTypeCode(f.Type), optionsCode(f.Options)))
		}
		for _, i := range m.Indexes {
			calls = append(calls, fmt.Sprintf("AddIndex(%s, migration.Options{\"name\": %q, \"unique\": %t})", stringSlice(i.Columns), i.Name, i.Unique))
		}
		for _, fk := range m.ForeignKeys {
			calls = append(calls, fmt.Sprintf("AddForeignKey(%s, %q, %s, migration.Options{\"delete\": %q, \"update\": %q, \"name\": %q})",
				stringSlice(fk.Columns), fk.ReferencedTable, stringSlice(fk.ReferencedColumns), fk.Delete, fk.Update, fk.Name))
		}
	}
	if m.Action == ActionCreateTable {
		calls = append(calls, "Create(ctx)")
	} else {
		calls = append(calls, "Update(ctx)")
	}
	if len(calls) == 2 {
		return strings.Join(calls, ".")
	}
	return strings.Join(calls, ".\n")
}

// stringSlice writes a []string literal.
func stringSlice(items []string) string { return "[]string{" + quoteArgs(items) + "}" }

// columnTypeCode writes a column type as the migrations package's
// constant, or quoted when it has none (the adapter then refuses it, as
// the plugin's does).
func columnTypeCode(typ string) string {
	if name, ok := columnTypeConstants[typ]; ok {
		return "migration." + name
	}
	return strconv.Quote(typ)
}

var columnTypeConstants = func() map[string]string {
	names := map[string]string{
		migrations.TypeJSON: "TypeJSON", migrations.TypeJSONB: "TypeJSONB", migrations.TypeUUID: "TypeUUID",
		migrations.TypeBinaryUUID: "TypeBinaryUUID", migrations.TypeNativeUUID: "TypeNativeUUID",
		migrations.TypeCIDR: "TypeCIDR", migrations.TypeTinyInteger: "TypeTinyInteger",
		migrations.TypeSmallInteger: "TypeSmallInteger", migrations.TypeMediumInteger: "TypeMediumInteger",
		migrations.TypeBigInteger: "TypeBigInteger", migrations.TypeTinyBlob: "TypeTinyBlob",
		migrations.TypeMediumBlob: "TypeMediumBlob", migrations.TypeLongBlob: "TypeLongBlob",
	}
	for _, t := range migrations.ColumnTypes {
		if _, ok := names[t]; !ok {
			names[t] = "Type" + utility.Camelize(t, "_")
		}
	}
	return names
}()

// optionsCode writes column options, in key order, as a migration.Options
// literal.
func optionsCode(options migrations.Options) string {
	keys := make([]string, 0, len(options))
	for k := range options {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		var v string
		switch x := options[k].(type) {
		case nil:
			v = "nil"
		case string:
			v = strconv.Quote(x)
		default:
			v = fmt.Sprint(x)
		}
		parts[i] = strconv.Quote(k) + ": " + v
	}
	return "migration.Options{" + strings.Join(parts, ", ") + "}"
}

// MigrationsFile holds the wiring of a migrations package: Source, which
// registers every migration. bake rewrites it whenever it writes a
// migration.
const MigrationsFile = "migrations.go"

// migrationFile is the name of a migration's file: its version and its
// underscored name.
var migrationFile = regexp.MustCompile(`^([0-9]{14})_(\w+)\.go$`)

// MigrationsWiring reads the migrations package in dir and returns its
// migrations.go: Source, which adds every migration of the package to a
// migrations.Source under the version its file name starts with. A
// migration is the type of its file that has a Change method or Up and
// Down. As with the other wiring, everything is left to the package when
// another file of it declares Source.
func MigrationsWiring(dir, pkg string) (*Wiring, error) {
	files, err := parseDir(dir, false)
	if err != nil {
		return nil, err
	}
	w := &Wiring{}
	if file := declares(files, "Source"); file != "" {
		w.Skipped = append(w.Skipped, fmt.Sprintf("%s declares Source itself, so bake writes no %s: add the new migration there", file, MigrationsFile))
		return w, nil
	}
	type entry struct{ version, name string }
	var entries []entry
	for _, f := range files {
		m := migrationFile.FindStringSubmatch(filepath.Base(f.Path))
		if m == nil {
			continue
		}
		types := migrationTypes(f.File)
		if len(types) != 1 {
			w.Skipped = append(w.Skipped, fmt.Sprintf("%s is not registered: it should declare one migration type (with Change, or Up and Down), not %d", f.Path, len(types)))
			continue
		}
		entries = append(entries, entry{m[1], types[0]})
	}
	if len(entries) == 0 {
		return w, nil
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.version, b.version) })
	var b strings.Builder
	b.WriteString(generatedHeader)
	b.WriteString("// Package " + pkg + " holds the application's database migrations, one\n// file per migration, named after its version.\n")
	b.WriteString("package " + pkg + "\n\nimport migration \"github.com/gocake-dev/gocake/migrations\"\n\n")
	b.WriteString("// Source returns the migrations of the package.\nfunc Source() *migration.Source {\nreturn migration.NewSource()")
	for _, e := range entries {
		fmt.Fprintf(&b, ".\nAdd(%s, &%s{})", e.version, e.name)
	}
	b.WriteString("\n}\n")
	if w.Source, err = formatWiring(b.String()); err != nil {
		return nil, err
	}
	return w, nil
}

// migrationTypes returns the types of f that have a Change method, or Up
// and Down methods.
func migrationTypes(f *ast.File) []string {
	methods := map[string][]string{}
	var order []string
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
			continue
		}
		recv := fn.Recv.List[0].Type
		if star, ok := recv.(*ast.StarExpr); ok {
			recv = star.X
		}
		id, ok := recv.(*ast.Ident)
		if !ok {
			continue
		}
		if _, seen := methods[id.Name]; !seen {
			order = append(order, id.Name)
		}
		methods[id.Name] = append(methods[id.Name], fn.Name.Name)
	}
	var types []string
	for _, t := range order {
		ms := methods[t]
		if slices.Contains(ms, "Change") || (slices.Contains(ms, "Up") && slices.Contains(ms, "Down")) {
			types = append(types, t)
		}
	}
	return types
}
