package bake

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/utility"
)

// migrationApp registers bake migration under both names the plugin gives
// it, with a fixed clock.
type migrationApp struct{ now func() time.Time }

func (a migrationApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	cmd := NewMigrationCommand()
	cmd.now = a.now
	alias := NewMigrationCommand()
	alias.now = a.now
	return commands.Add("bake migration", cmd).Add("migrations create", alias)
}

var bakeClock = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// runBakeMigration runs `cake <argv>` in the current directory with the
// answers as standard input and returns the exit code and the output.
func runBakeMigration(t *testing.T, answers []string, argv ...string) (int, string) {
	t.Helper()
	return runBakeMigrationAt(t, bakeClock, answers, argv...)
}

// runBakeMigrationAt is runBakeMigration with the clock at at.
func runBakeMigrationAt(t *testing.T, at time.Time, answers []string, argv ...string) (int, string) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput(answers...))
	code, err := console.NewCommandRunner(migrationApp{now: func() time.Time { return at }}, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatal(err)
	}
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n")
}

// bakedMigration returns the source of the one migration file named
// *_<file>.go under config/migrations.
func bakedMigration(t *testing.T, file string) (string, string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("config", "migrations", "*_"+file+".go"))
	if err != nil || len(files) != 1 {
		t.Fatalf("migration files *_%s.go: %v %v", file, files, err)
	}
	src, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return files[0], string(src)
}

func contains(t *testing.T, src string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(src, want) {
			t.Errorf("source lacks %q:\n%s", want, src)
		}
	}
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testDetectAction
//
// The migration's name is the whole specification of what it does to
// which table, so the prefix and the table must be read exactly as the
// plugin reads them.
func TestDetectAction(t *testing.T) {
	cases := map[string][2]string{
		"CreateGroups": {"create_table", "groups"}, "CreateUsers": {"create_table", "users"},
		"CreateGroupsUsers": {"create_table", "groups_users"}, "CreateArticlesI18n": {"create_table", "articles_i18n"},
		"DropGroups": {"drop_table", "groups"}, "DropUsers": {"drop_table", "users"},
		"DropGroupsUsers": {"drop_table", "groups_users"}, "DropArticlesI18n": {"drop_table", "articles_i18n"},
		"AddFieldToGroups": {"add_field", "groups"}, "AddFieldToUsers": {"add_field", "users"},
		"AddFieldToGroupsUsers": {"add_field", "groups_users"}, "AddThingToGroups": {"add_field", "groups"},
		"AddTokenToGroups": {"add_field", "groups"}, "AddAnotherFieldToUsers": {"add_field", "users"},
		"AddSomeFieldToGroupsUsers": {"add_field", "groups_users"}, "AddSomeFieldToTodos": {"add_field", "todos"},
		"AddSomeFieldToArticlesI18n": {"add_field", "articles_i18n"},
		"RemoveFieldsFromGroups":     {"drop_field", "groups"}, "RemoveFieldsFromUsers": {"drop_field", "users"},
		"RemoveFieldsFromGroupsUsers": {"drop_field", "groups_users"}, "RemoveThingFromGroups": {"drop_field", "groups"},
		"RemoveAnotherFieldFromUsers": {"drop_field", "users"}, "RemoveSomeFieldFromGroupsUsers": {"drop_field", "groups_users"},
		"RemoveSomeFieldFromFromages": {"drop_field", "fromages"}, "RemoveFromageFromFromages": {"drop_field", "fromages"},
		"RemoveFromageFromArticlesI18n": {"drop_field", "articles_i18n"},
		"AlterGroups":                   {"alter_table", "groups"}, "AlterUsers": {"alter_table", "users"},
		"AlterGroupsUsers": {"alter_table", "groups_users"}, "AlterArticlesI18n": {"alter_table", "articles_i18n"},
		"ReaddColumnsToTable": {"", ""},
		"AlterFieldOnGroups":  {"alter_field", "groups"}, "AlterFieldOnUsers": {"alter_field", "users"},
		"AlterFieldOnGroupsUsers": {"alter_field", "groups_users"}, "AlterFieldOnTodos": {"alter_field", "todos"},
		"AlterFieldOnArticlesI18n": {"alter_field", "articles_i18n"},
	}
	for name, want := range cases {
		if action, table := DetectAction(name); action != want[0] || table != want[1] {
			t.Errorf("DetectAction(%q) = %q, %q, want %q, %q", name, action, table, want[0], want[1])
		}
	}
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testCreate, Migrations/Command/BakeMigrationCommandTest::testNoContents, Migrations/Command/BakeMigrationCommandTest::testCreateDropMigration
//
// A Create migration creates its table with the fields' columns, typed
// and sized as the grammar says, an explicit primary key replacing the
// automatic id; a Drop migration drops the table; a name with no action
// gives a migration to write by hand. Each is registered by the
// regenerated migrations.go.
func TestBakeMigrationWritesMigrations(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, out := runBakeMigration(t, nil, "bake", "migration", "NoContents"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	file, src := bakedMigration(t, "no_contents")
	if filepath.Base(file) != "20260304050607_no_contents.go" {
		t.Errorf("file %s, want the clock's UTC time as its version", file)
	}
	contains(t, src, "package migrations", "type NoContents struct{ migration.BaseMigration }",
		"func (m *NoContents) Change(ctx context.Context) error {\n\treturn nil\n}")

	cases := []struct {
		name  string
		args  []string
		wants []string
	}{
		{"CreateUsers", []string{"name"}, []string{`return m.Table("users", nil).`,
			`AddColumn("name", migration.TypeString, migration.Options{"default": nil, "limit": 255, "null": false}).`, "Create(ctx)"}},
		{"CreatePosts", []string{"name", "created", "modified"}, []string{
			`AddColumn("created", migration.TypeDatetime, migration.Options{"default": nil, "null": false}).`,
			`AddColumn("modified", migration.TypeDatetime, migration.Options{"default": nil, "null": false}).`}},
		{"CreateGroups", []string{"id:integer:primary_key", "name", "created", "modified"}, []string{
			`m.Table("groups", migration.Options{"id": false, "primary_key": []string{"id"}}).`,
			`AddColumn("id", migration.TypeInteger, migration.Options{"autoIncrement": true, "default": nil, "limit": 11, "null": false}).`}},
		{"CreateTokens", []string{"id:uuid:primary_key", "name", "created", "modified"}, []string{
			`m.Table("tokens", migration.Options{"id": false, "primary_key": []string{"id"}}).`,
			`AddColumn("id", migration.TypeUUID, migration.Options{"default": nil, "null": false}).`}},
		{"CreateCounters", []string{"name:string[128]", "counter:integer[8]", "price:decimal?[8,2]", "email:string:unique"}, []string{
			`AddColumn("name", migration.TypeString, migration.Options{"default": nil, "limit": 128, "null": false}).`,
			`AddColumn("counter", migration.TypeInteger, migration.Options{"default": nil, "limit": 8, "null": false}).`,
			`AddColumn("price", migration.TypeDecimal, migration.Options{"default": nil, "null": true, "precision": 8, "scale": 2}).`,
			`AddIndex([]string{"email"}, migration.Options{"name": "UNIQUE_EMAIL", "unique": true}).`}},
		{"DropUsers", nil, []string{"// DropUsers drops the users table.", `return m.Table("users", nil).Drop(ctx)`}},
	}
	for _, c := range cases {
		if code, out := runBakeMigration(t, nil, append([]string{"bake", "migration", c.name}, c.args...)...); code != console.CodeSuccess {
			t.Fatalf("%s: exit %d\n%s", c.name, code, out)
		}
		_, src := bakedMigration(t, utility.Underscore(c.name))
		contains(t, src, c.wants...)
	}
	wiring, err := os.ReadFile(filepath.Join("config", "migrations", MigrationsFile))
	if err != nil {
		t.Fatal(err)
	}
	// Every migration of the same second got the next free version.
	contains(t, string(wiring), generatedHeader, "Add(20260304050607, &NoContents{})", "Add(20260304050608, &CreateUsers{})",
		"Add(20260304050613, &DropUsers{})")
}

// The help is the user's guide to the field grammar: it must describe the
// foreign keys and Add/Remove/Alter fields bake writes, not claim they are
// refused (review 100 found the help left behind by SCAF-04e3b4).
func TestBakeMigrationHelpDescribesReferences(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out := runBakeMigration(t, nil, "bake", "migration", "--help")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d: %s", code, out)
	}
	contains(t, out, "user_id:references", "category_id:references:categories", "RemoveRoleFromUsers")
	if strings.Contains(out, "refused") {
		t.Errorf("help still says fields are refused:\n%s", out)
	}
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testCreateWithReferences, Migrations/Command/BakeMigrationCommandTest::testCreateWithReferencesCustomTable, Migrations/Command/BakeMigrationCommandTest::testAddFieldWithReference
//
// A `references` field is an integer column with a foreign key to the
// table its name implies (or the one it names), cascading on update and
// delete; and the names that change an existing table write the plugin's
// update(): Add and Alter add the fields, AlterXOnY changes them, Remove
// removes them and their indexes (and so adds no keys).
func TestBakeMigrationReferencesAndChanges(t *testing.T) {
	t.Chdir(t.TempDir())
	cases := []struct {
		name  string
		args  []string
		wants []string
	}{
		{"CreatePosts", []string{"title:string", "user_id:references"}, []string{
			`return m.Table("posts", nil).`,
			`AddColumn("title", migration.TypeString, migration.Options{"default": nil, "limit": 255, "null": false}).`,
			`AddColumn("user_id", migration.TypeInteger, migration.Options{"default": nil, "limit": 11, "null": false}).`,
			`AddForeignKey([]string{"user_id"}, "users", []string{"id"}, migration.Options{"delete": "CASCADE", "update": "CASCADE", "name": "fk_user_id"}).`,
			"Create(ctx)"}},
		{"CreateArticles", []string{"title:string", "author_id:references:authors"}, []string{
			`AddColumn("author_id", migration.TypeInteger, migration.Options{"default": nil, "limit": 11, "null": false}).`,
			`AddForeignKey([]string{"author_id"}, "authors", []string{"id"}, migration.Options{"delete": "CASCADE", "update": "CASCADE", "name": "fk_author_id"}).`}},
		{"AddCategoryIdToProducts", []string{"category_id:references"}, []string{
			"// AddCategoryIdToProducts changes the products table.",
			`return m.Table("products", nil).`,
			`AddColumn("category_id", migration.TypeInteger, migration.Options{"default": nil, "limit": 11, "null": false}).`,
			`AddForeignKey([]string{"category_id"}, "categories", []string{"id"}, migration.Options{"delete": "CASCADE", "update": "CASCADE", "name": "fk_category_id"}).`,
			"Update(ctx)"}},
		{"AlterUsers", []string{"nickname:string?[64]:unique"}, []string{
			`AddColumn("nickname", migration.TypeString, migration.Options{"default": nil, "limit": 64, "null": true}).`,
			`AddIndex([]string{"nickname"}, migration.Options{"name": "UNIQUE_NICKNAME", "unique": true}).`,
			"Update(ctx)"}},
		{"AlterRoleOnUsers", []string{"role:string[32]"}, []string{
			`ChangeColumn("role", migration.TypeString, migration.Options{"default": nil, "limit": 32, "null": false}).`,
			"Update(ctx)"}},
		{"RemoveRoleFromUsers", []string{"role:string:index", "group_id:references"}, []string{
			`RemoveColumn("role").`, `RemoveColumn("group_id").`, `RemoveIndex("role").`, "Update(ctx)"}},
	}
	for _, c := range cases {
		if code, out := runBakeMigration(t, nil, append([]string{"bake", "migration", c.name}, c.args...)...); code != console.CodeSuccess {
			t.Fatalf("%s: exit %d\n%s", c.name, code, out)
		}
		_, src := bakedMigration(t, utility.Underscore(c.name))
		contains(t, src, c.wants...)
		if strings.HasPrefix(c.name, "Remove") && strings.Contains(src, "AddForeignKey") {
			t.Errorf("%s adds a foreign key:\n%s", c.name, src)
		}
		if strings.HasPrefix(c.name, "Alter") && strings.Contains(src, "AddForeignKey") {
			t.Errorf("%s adds a foreign key it was not asked for:\n%s", c.name, src)
		}
	}
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testCreateDuplicateName, Migrations/Command/BakeMigrationCommandTest::testCreateDuplicateNameWithForce
//
// Two migrations of one name would be two types of one name in a package;
// bake refuses the second unless --force, which replaces the first by a
// migration with a new version.
func TestBakeMigrationDuplicateName(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, out := runBakeMigration(t, nil, "bake", "migration", "CreateUsers"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	first, _ := bakedMigration(t, "create_users")
	code, out := runBakeMigration(t, nil, "bake", "migration", "CreateUsers")
	if code != console.CodeError || !strings.Contains(out, "A migration with the name `CreateUsers` already exists. Please use a different name.") {
		t.Fatalf("duplicate: exit %d\n%s", code, out)
	}
	// A second later, as the plugin's test sleeps for one.
	code, out = runBakeMigrationAt(t, bakeClock.Add(time.Second), nil, "bake", "migration", "CreateUsers", "--force")
	if code != console.CodeSuccess || !strings.Contains(out, "it will be deleted") {
		t.Fatalf("--force: exit %d\n%s", code, out)
	}
	second, _ := bakedMigration(t, "create_users")
	if second == first {
		t.Errorf("--force kept the version: %s", second)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("the first migration was not deleted: %v", err)
	}
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testAddPrimaryKeyToExistingTable, Migrations/Command/BakeMigrationCommandTest::testAddPrimaryKeyToExistingUsersTable, Migrations/Command/BakeMigrationCommandTest::testActionWithoutValidPrefix
//
// Fields that cannot mean anything for the name's action are refused
// before a file is written: a primary key for an existing table, or fields
// for a name with no action.
func TestBakeMigrationRefusesFields(t *testing.T) {
	t.Chdir(t.TempDir())
	cases := map[string][]string{
		"Adding a primary key to an already existing table is not supported.":                                                                  {"AddPkToUsers", "somefield:primary_key"},
		"adding a primary key to an already existing table is not supported":                                                                   {"AlterUsers", "somefield:primary_key"},
		"When applying fields the migration name should start with one of the following prefixes: `Create`, `Drop`, `Add`, `Remove`, `Alter`.": {"SleepUsers", "name:string"},
		"invalid field \"name:string:a:b:c\"":                                                                                                  {"CreateUsers", "name:string:a:b:c"},
		"The className is not correct":                                                                                                         {"1Users"},
	}
	for want, args := range cases {
		code, out := runBakeMigration(t, nil, append([]string{"bake", "migration"}, args...)...)
		if code != console.CodeError || !strings.Contains(strings.ToLower(out), strings.ToLower(strings.TrimSuffix(want, "."))) {
			t.Errorf("%q: exit %d, want %q\n%s", args, code, want, out)
		}
	}
	if _, err := os.Stat("config"); !os.IsNotExist(err) {
		t.Errorf("a refused migration wrote files: %v", err)
	}
	// With no fields, an altering migration updates the table unchanged, as
	// the plugin's update() does.
	if code, out := runBakeMigration(t, nil, "bake", "migration", "AlterUsers"); code != console.CodeSuccess {
		t.Fatalf("AlterUsers: exit %d\n%s", code, out)
	}
	_, src := bakedMigration(t, "alter_users")
	contains(t, src, `return m.Table("users", nil).Update(ctx)`)
}

// Ports: Migrations/Command/BakeMigrationCommandTest::testCreateWithReservedKeyword, Migrations/Command/BakeMigrationCommandTest::testCreateBuiltinAlias
//
// A name the package already uses (its Source) gets a prefix the user
// chooses, as PHP's reserved words do; and `migrations create` bakes the
// same migration as `bake migration`.
func TestBakeMigrationReservedNameAndAlias(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out := runBakeMigration(t, []string{"Prefix"}, "bake", "migration", "Source")
	if code != console.CodeSuccess || !regexp.MustCompile(`Wrote.*?prefix_source\.go`).MatchString(out) {
		t.Fatalf("exit %d\n%s", code, out)
	}
	_, src := bakedMigration(t, "prefix_source")
	contains(t, src, "type PrefixSource struct")
	code, out = runBakeMigration(t, nil, "migrations", "create", "CreateUsers")
	if code != console.CodeSuccess || !regexp.MustCompile(`Wrote.*?create_users\.go`).MatchString(out) {
		t.Fatalf("migrations create: exit %d\n%s", code, out)
	}
}

// migrationsModuleTest runs the baked migrations of the temporary module
// with `migrations migrate` and `migrations rollback` on SQLite, and checks
// the tables and columns they made.
const migrationsModuleTest = `package migrations

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	migration "github.com/gocake-dev/gocake/migrations"
)

func run(t *testing.T, cmd console.Command, argv ...string) string {
	t.Helper()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := console.RunCommand(context.Background(), cmd, argv, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("%v: exit %d, %v\n%s", argv, code, err, out.Output())
	}
	return out.Output()
}

func columns(t *testing.T, conn *database.Connection, table string) string {
	t.Helper()
	rows, err := conn.Query(context.Background(), "SELECT name, type, \"notnull\", pk FROM pragma_table_info('"+table+"') ORDER BY cid")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var cols []string
	for rows.Next() {
		var name, typ string
		var notNull, pk int
		if err := rows.Scan(&name, &typ, &notNull, &pk); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, strings.ToLower(name+" "+typ)+map[int]string{0: "", 1: " not null"}[notNull]+map[bool]string{false: "", true: " pk"}[pk > 0])
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(cols, ", ")
}

func TestBakedMigrations(t *testing.T) {
	config, err := datasource.ParseDSN("sqlite:///" + filepath.ToSlash(filepath.Join(t.TempDir(), "app.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig("default", config); err != nil {
		t.Fatal(err)
	}
	c, err := datasource.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	// Up to NoContents, then everything rolled back: the created tables
	// are dropped again.
	all := Source().Migrations()
	run(t, migration.NewMigrateCommand(Source()), "--target", strconv.FormatInt(all[4].(interface{ Version() int64 }).Version(), 10))
	if got := columns(t, conn, "drafts"); got != "id integer not null pk, body text" {
		t.Errorf("drafts before DropDrafts: %q", got)
	}
	run(t, migration.NewRollbackCommand(Source()), "--target", "0")
	for _, table := range []string{"authors", "articles", "sessions", "drafts"} {
		if got := columns(t, conn, table); got != "" {
			t.Errorf("%s survived the rollback: %q", table, got)
		}
	}
	run(t, migration.NewMigrateCommand(Source()))
	want := map[string]string{
		"categories": "id integer not null pk, name varchar(255) not null",
		"authors":  "id integer not null pk, email varchar(255) not null, name varchar(100), bio text, created datetime not null, modified datetime not null",
		"articles": "id integer not null pk, title varchar(255) not null, author_id integer(11) not null, price decimal(8,2), published boolean not null",
		"sessions": "token char(36) not null pk, data text",
		"drafts":   "",
	}
	for table, cols := range want {
		if got := columns(t, conn, table); got != cols {
			t.Errorf("%s: columns %q, want %q", table, got, cols)
		}
	}
	// The unique and the plain index were created under their names.
	rows, err := conn.Query(context.Background(), "SELECT name FROM sqlite_master WHERE type = 'index' AND name IN ('UNIQUE_EMAIL', 'BY_AUTHOR_ID')")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	_ = rows.Close()
	if n != 2 {
		t.Errorf("%d of the two indexes exist", n)
	}
	// The posts table was created with a key to categories, a key to
	// authors added, its title changed, its summary and the summary's
	// index removed and a unique slug added.
	if got, want := columns(t, conn, "posts"), "id integer not null pk, title varchar(100) not null, category_id integer(11) not null, author_id integer(11) not null, slug varchar(64)"; got != want {
		t.Errorf("posts: columns %q, want %q", got, want)
	}
	if got, want := foreignKeys(t, conn, "posts"), "author_id authors.id CASCADE CASCADE, category_id categories.id CASCADE CASCADE"; got != want {
		t.Errorf("posts: foreign keys %q, want %q", got, want)
	}
	if got := indexes(t, conn, "posts"); got != "UNIQUE_SLUG" {
		t.Errorf("posts: indexes %q, want UNIQUE_SLUG", got)
	}
	// Rolling back AlterPosts removes the slug and its index;
	// RemoveSummaryFromPosts cannot be reverted (a removed column is gone),
	// so the next rollback fails. (Neither could AddAuthorIdToPosts on
	// SQLite, which drops no foreign key by name, as in the plugin.)
	run(t, migration.NewRollbackCommand(Source()))
	if got, want := columns(t, conn, "posts"), "id integer not null pk, title varchar(100) not null, category_id integer(11) not null, author_id integer(11) not null"; got != want {
		t.Errorf("posts after the rollback: columns %q, want %q", got, want)
	}
	if got := indexes(t, conn, "posts"); got != "" {
		t.Errorf("posts after the rollback: indexes %q", got)
	}
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	if code, _ := console.RunCommand(context.Background(), migration.NewRollbackCommand(Source()), nil, io); code == console.CodeSuccess {
		t.Fatalf("rolling back a removed column succeeded:\n%s", out.Output())
	}
}

// foreignKeys lists a table's foreign keys as "column table.column
// on-update on-delete", sorted.
func foreignKeys(t *testing.T, conn *database.Connection, table string) string {
	t.Helper()
	rows, err := conn.Query(context.Background(), "SELECT \"from\", \"table\", \"to\", on_update, on_delete FROM pragma_foreign_key_list('"+table+"') ORDER BY \"from\"")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var from, ref, to, onUpdate, onDelete string
		if err := rows.Scan(&from, &ref, &to, &onUpdate, &onDelete); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, from+" "+ref+"."+to+" "+onUpdate+" "+onDelete)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(keys, ", ")
}

// indexes lists the names of a table's own indexes, sorted.
func indexes(t *testing.T, conn *database.Connection, table string) string {
	t.Helper()
	rows, err := conn.Query(context.Background(), "SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = '"+table+"' AND sql IS NOT NULL ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, ", ")
}
`

// The baked migrations are gocake migrations: baked into a module of
// their own with the wiring bake writes, they pass go vet, and a test
// there migrates them on SQLite and finds the tables, column types,
// nullability, primary keys and indexes the fields asked for.
func TestBakedMigrationsBuildAndRun(t *testing.T) {
	types := "package migrations\n\nimport (\n\t\"testing\"\n\n\tmigration \"github.com/gocake-dev/gocake/migrations\"\n)\n\n" +
		"// Every column type bake writes as a constant is one.\nfunc TestColumnTypeConstants(t *testing.T) {\n\tfor got, want := range map[string]string{\n"
	keys := make([]string, 0, len(columnTypeConstants))
	for k := range columnTypeConstants {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		types += fmt.Sprintf("\t\tmigration.%s: %q,\n", columnTypeConstants[k], k)
	}
	types += "\t} {\n\t\tif got != want {\n\t\t\tt.Errorf(\"%s, want %s\", got, want)\n\t\t}\n\t}\n}\n"
	dir := tempModule(t, map[string]string{
		"config/migrations/baked_test.go": migrationsModuleTest,
		"config/migrations/types_test.go": types,
		"config/migrations/.gitkeep":      "",
	})
	t.Chdir(dir)
	for _, argv := range [][]string{
		{"CreateAuthors", "email:string:unique", "name:string?[100]", "bio:text?", "created", "modified"},
		{"CreateArticles", "title", "author_id:integer:index", "price:decimal?[8,2]", "published:boolean"},
		{"CreateSessions", "token:uuid:primary", "data:text?"},
		{"CreateDrafts", "body:text?"},
		{"NoContents"},
		{"DropDrafts"},
		{"CreateCategories", "name"},
		{"CreatePosts", "title", "summary:string?:index", "category_id:references"},
		{"AddAuthorIdToPosts", "author_id:references"},
		{"AlterTitleOnPosts", "title:string[100]"},
		{"RemoveSummaryFromPosts", "summary:string:index"},
		{"AlterPosts", "slug:string?[64]:unique"},
	} {
		if code, out := runBakeMigration(t, nil, append([]string{"bake", "migration"}, argv...)...); code != console.CodeSuccess {
			t.Fatalf("%v: exit %d\n%s", argv, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join("config", "migrations", ".gitkeep")); !os.IsNotExist(err) {
		t.Errorf(".gitkeep was not removed: %v", err)
	}
	generated, _ := filepath.Glob(filepath.Join(dir, "config", "migrations", "*.go"))
	goRun(t, dir, nil, generated)
}

// The applications' migrations.go is the wiring bake writes, so a
// migration baked into them is registered with the others.
func TestExampleMigrationsWiring(t *testing.T) {
	for _, app := range []string{"blog", "depot"} {
		dir := filepath.Join("..", "examples", app, "config", "migrations")
		w, err := MigrationsWiring(dir, "migrations")
		if err != nil || len(w.Skipped) > 0 {
			t.Fatalf("%s: %v %v", app, err, w)
		}
		have, err := os.ReadFile(filepath.Join(dir, MigrationsFile))
		if err != nil {
			t.Fatal(err)
		}
		if string(have) != string(w.Source) {
			t.Errorf("%s: %s is not what bake writes:\n%s", app, MigrationsFile, w.Source)
		}
	}
}

// A package that registers its migrations itself is left alone, and a
// file that does not declare exactly one migration is not registered: the
// wiring always compiles and never guesses.
func TestMigrationsWiringSkips(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package migrations\n\n"+src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("20240101000000_create_a.go", "type CreateA struct{}\n\nfunc (m *CreateA) Change() error { return nil }\n")
	write("20240101000001_two.go", "type B struct{}\n\nfunc (B) Change() error { return nil }\n\ntype C struct{}\n\nfunc (*C) Up() error { return nil }\n\nfunc (*C) Down() error { return nil }\n")
	write("helpers.go", "type D struct{}\n\nfunc (D) Change() error { return nil }\n")
	w, err := MigrationsWiring(dir, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(w.Source), "Add(20240101000000, &CreateA{})") || strings.Contains(string(w.Source), "&D{}") ||
		len(w.Skipped) != 1 || !strings.Contains(w.Skipped[0], "20240101000001_two.go is not registered") {
		t.Errorf("wiring %s, skipped %q", w.Source, w.Skipped)
	}
	write("registry.go", "func Source() {}\n")
	if w, err := MigrationsWiring(dir, "migrations"); err != nil || w.Source != nil || len(w.Skipped) != 1 || !strings.Contains(w.Skipped[0], "declares Source itself") {
		t.Errorf("hand-written Source: %v %q %v", w.Source, w.Skipped, err)
	}
}
