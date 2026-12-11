package bake

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	cakeval "github.com/gocake-dev/gocake/validation"
)

// fixtureSchema is a small application's schema with every kind of
// association bake can tell: users have one profile and many articles,
// articles belong to many tags through articles_tags, comments belong to
// articles and to an author (author_id, constrained to users), and
// categories nest through parent_id. phinxlog is the migrations' table,
// which bake ignores.
var fixtureSchema = []string{
	`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username VARCHAR(100) NOT NULL, email VARCHAR(255) NOT NULL, password VARCHAR(255) NOT NULL, created DATETIME, modified DATETIME)`,
	`CREATE TABLE profiles (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL REFERENCES users (id), bio TEXT, CONSTRAINT profiles_user_unique UNIQUE (user_id))`,
	`CREATE TABLE articles (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL REFERENCES users (id), title VARCHAR(255) NOT NULL, slug VARCHAR(191) NOT NULL, body TEXT, price DECIMAL(10,2), rating FLOAT, published BOOLEAN NOT NULL DEFAULT 0, created DATETIME, modified DATETIME, CONSTRAINT articles_slug_unique UNIQUE (slug))`,
	`CREATE TABLE comments (id INTEGER PRIMARY KEY AUTOINCREMENT, article_id INTEGER NOT NULL REFERENCES articles (id), author_id INTEGER REFERENCES users (id), body TEXT NOT NULL, created DATETIME)`,
	`CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(50) NOT NULL)`,
	`CREATE TABLE articles_tags (article_id INTEGER NOT NULL REFERENCES articles (id), tag_id INTEGER NOT NULL REFERENCES tags (id), PRIMARY KEY (article_id, tag_id))`,
	`CREATE TABLE categories (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER, name VARCHAR(100) NOT NULL)`,
	`CREATE TABLE phinxlog (version BIGINT NOT NULL PRIMARY KEY, migration_name VARCHAR(100))`,
}

// fixture creates the schema on a fresh SQLite database (bake reads the
// schema through the schema dialect, which only SQLite has until DB-01
// and DB-02), configures it as a connection and returns the connection's
// name and DSN.
func fixture(t *testing.T) (string, string) {
	t.Helper()
	return fixtureNamed(t, "bake_"+strings.ReplaceAll(t.Name(), "/", "_"))
}

// fixtureNamed is fixture with the connection's name chosen.
func fixtureNamed(t *testing.T, name string) (string, string) {
	t.Helper()
	dsn := testdb.New(t, "sqlite")
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	conn := openConn(t, name)
	for _, stmt := range fixtureSchema {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name, dsn
}

func openConn(t *testing.T, name string) *database.Connection {
	t.Helper()
	c, err := databaseConnection(name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func scanner(t *testing.T) *Scanner {
	t.Helper()
	name, _ := fixture(t)
	s, err := NewScanner(openConn(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func model(t *testing.T, s *Scanner, name string, opts ModelOptions) *Model {
	t.Helper()
	m, err := s.Model(context.Background(), name, opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// assocSummary writes an association as "kind Alias->Target fk [tfk join]".
func assocSummary(a Association) string {
	s := a.Kind + " " + a.Alias + "->" + a.Target + " " + a.ForeignKey
	if a.JoinTable != "" {
		s += " " + a.TargetForeignKey + " " + a.JoinTable
	}
	return s + " " + a.Property + " " + a.Field + " " + a.GoType
}

func summaries(m *Model) []string {
	var out []string
	for _, a := range m.Associations {
		out = append(out, assocSummary(a))
	}
	return out
}

// Bake offers every table but the ignored ones (the migrations' log),
// sorted, as TableScanner::listUnskipped does.
func TestListUnskipped(t *testing.T) {
	got, err := scanner(t).ListUnskipped(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"articles", "articles_tags", "categories", "comments", "profiles", "tags", "users"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tables %v, want %v", got, want)
	}
}

// The associations are what CakePHP's bake finds from names and
// constraints: belongsTo from user_id, hasMany from comments.article_id,
// belongsToMany through articles_tags, which is no hasMany target.
func TestModelAssociationsOfArticles(t *testing.T) {
	m := model(t, scanner(t), "Articles", ModelOptions{})
	want := []string{
		"belongsTo Users->Users user_id user User *User",
		"hasMany Comments->Comments article_id comments Comments []Comment",
		"belongsToMany Tags->Tags article_id tag_id articles_tags tags Tags []Tag",
	}
	if got := summaries(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("associations\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A unique user_id makes profiles a hasOne of users; author_id is a
// belongsTo users only because a foreign key constraint says so (there
// is no authors table), so users do not have many comments.
func TestModelHasOneAndConstrainedBelongsTo(t *testing.T) {
	s := scanner(t)
	users := model(t, s, "Users", ModelOptions{})
	want := []string{
		"hasOne Profiles->Profiles user_id profile Profile *Profile",
		"hasMany Articles->Articles user_id articles Articles []Article",
	}
	if got := summaries(users); !reflect.DeepEqual(got, want) {
		t.Fatalf("users\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	comments := model(t, s, "Comments", ModelOptions{})
	want = []string{
		"belongsTo Articles->Articles article_id article Article *Article",
		"belongsTo Authors->Users author_id author Author *User",
	}
	if got := summaries(comments); !reflect.DeepEqual(got, want) {
		t.Fatalf("comments\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// parent_id associates a table with itself both ways, as ParentX and
// ChildX.
func TestModelParentAndChildren(t *testing.T) {
	m := model(t, scanner(t), "Categories", ModelOptions{})
	want := []string{
		"belongsTo ParentCategories->Categories parent_id parent_category ParentCategory *Category",
		"hasMany ChildCategories->Categories parent_id child_categories ChildCategories []Category",
	}
	if got := summaries(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("associations\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, a := range m.Associations {
		if !a.Self {
			t.Fatalf("%s should be a self-association", a.Alias)
		}
	}
}

// Validation follows fieldValidation: type rules, maxLength from the
// length, allowEmpty for nullable columns, requirePresence on create for
// NOT NULL columns without a default that are not foreign keys,
// notEmpty for the rest; timestamps and the key get none.
func TestModelValidation(t *testing.T) {
	m := model(t, scanner(t), "Articles", ModelOptions{})
	got := map[string]string{}
	for _, fv := range m.Validation {
		var calls []string
		for _, r := range fv.Rules {
			calls = append(calls, r.Method+"("+strings.Join(r.Args, ",")+")")
		}
		got[fv.Field] = strings.Join(calls, " ")
	}
	want := map[string]string{
		"user_id":   "Integer() RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"title":     "MaxLength(255) RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"slug":      "MaxLength(191) RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"body":      "AllowEmptyString()",
		"price":     "MaxDecimalPlaces(2) AllowEmptyString()",
		"rating":    "Numeric() AllowEmptyString()",
		"published": "Boolean() NotEmptyString()",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("validation\n%v\nwant\n%v", got, want)
	}
	if _, ok := got["created"]; ok {
		t.Fatal("created must not be validated")
	}
}

// Rules: isUnique per unique constraint, username (and email on Users)
// even without one, existsIn per belongsTo.
func TestModelRules(t *testing.T) {
	s := scanner(t)
	rulesOf := func(m *Model) []string {
		var out []string
		for _, r := range m.Rules {
			out = append(out, r.Name+" "+strings.Join(r.Fields, ",")+" "+r.Association)
		}
		return out
	}
	if got, want := rulesOf(model(t, s, "Users", ModelOptions{})), []string{"isUnique username ", "isUnique email "}; !reflect.DeepEqual(got, want) {
		t.Fatalf("users rules %q, want %q", got, want)
	}
	if got, want := rulesOf(model(t, s, "Articles", ModelOptions{})), []string{"isUnique slug ", "existsIn user_id Users"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("articles rules %q, want %q", got, want)
	}
	if got := rulesOf(model(t, s, "Articles", ModelOptions{NoRules: true})); got != nil {
		t.Fatalf("--no-rules gave %q", got)
	}
}

// Entity fields: Go names with initialisms, pointer types for nullable
// columns, the password hidden, the key and nothing else left out of the
// accessible fields, the Timestamp behavior for created/modified.
func TestModelEntity(t *testing.T) {
	s := scanner(t)
	m := model(t, s, "Users", ModelOptions{})
	var fields []string
	for _, c := range m.Columns {
		f := c.Field + " " + c.GoType
		if c.Hidden {
			f += " hidden"
		}
		fields = append(fields, f)
	}
	want := []string{"ID int", "Username string", "Email string", "Password string hidden", "Created *time.Time", "Modified *time.Time"}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("fields %q, want %q", fields, want)
	}
	if want := []string{"username", "email"}; !reflect.DeepEqual(m.Accessible, want) {
		t.Fatalf("accessible %q, want %q", m.Accessible, want)
	}
	if !reflect.DeepEqual(m.Behaviors, []string{"Timestamp"}) || m.DisplayField != "username" {
		t.Fatalf("behaviors %q, display field %q", m.Behaviors, m.DisplayField)
	}
	m = model(t, s, "Users", ModelOptions{NoHidden: true, Fields: []string{"email"}, DisplayField: "email", NoAssociations: true})
	if m.Columns[3].Hidden || !reflect.DeepEqual(m.Accessible, []string{"email"}) || m.DisplayField != "email" || m.Associations != nil {
		t.Fatalf("options ignored: %+v", m)
	}
}

// Tables bake cannot make a gocake table for are errors: a composite
// primary key, a missing table, a column name Go cannot use.
func TestModelErrors(t *testing.T) {
	name, _ := fixture(t)
	c := openConn(t, name)
	if _, err := c.Execute(context.Background(), `CREATE TABLE odds (id INTEGER PRIMARY KEY, "bad-name" TEXT)`); err != nil {
		t.Fatal(err)
	}
	s, err := NewScanner(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ArticlesTags", "Nothings", "Odds"} {
		if _, err := s.Model(context.Background(), name, ModelOptions{}); !errors.Is(err, ErrBake) {
			t.Fatalf("%s: error %v, want ErrBake", name, err)
		}
	}
}

func TestGoName(t *testing.T) {
	for in, want := range map[string]string{
		"id": "ID", "supplier_id": "SupplierID", "stock_movements": "StockMovements",
		"homepage_url": "HomepageURL", "_private": "Private", "a1_b2": "A1B2",
	} {
		if got := GoName(in); got != want {
			t.Errorf("GoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModelDateScaleAndForeignKeyValidation(t *testing.T) {
	name, _ := fixture(t)
	c := openConn(t, name)
	for _, stmt := range []string{
		`CREATE TABLE companies (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL, created DATETIME, modified DATETIME)`,
		`CREATE TABLE deals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			company_id INTEGER NOT NULL REFERENCES companies(id),
			title VARCHAR(100) NOT NULL,
			amount DECIMAL(12, 2) NOT NULL,
			expected_close DATE NULL,
			created DATETIME,
			modified DATETIME
		)`,
	} {
		if _, err := c.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewScanner(c)
	if err != nil {
		t.Fatal(err)
	}
	m := model(t, s, "Deals", ModelOptions{})
	got := map[string]string{}
	for _, fv := range m.Validation {
		var calls []string
		for _, r := range fv.Rules {
			calls = append(calls, r.Method+"("+strings.Join(r.Args, ",")+")")
		}
		got[fv.Field] = strings.Join(calls, " ")
	}
	want := map[string]string{
		"company_id":     "Integer() RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"title":          "MaxLength(100) RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"amount":         "MaxDecimalPlaces(2) RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()",
		"expected_close": "Date(nil) AllowEmptyString()",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deals validation\n%v\nwant\n%v", got, want)
	}
	wantAccessible := []string{"company_id", "title", "amount", "expected_close"}
	if !reflect.DeepEqual(m.Accessible, wantAccessible) {
		t.Fatalf("deals accessible = %v, want %v (no timestamps or associations)", m.Accessible, wantAccessible)
	}
}

// TestBakeTimestampTimezoneUsesISO8601Validator verifies that PostgreSQL
// TIMESTAMPTZ (and datetime/timestamp) columns bake DateTimeISO8601 validation
// rules so ISO-8601/RFC3339 strings like "2027-06-15T09:00:00Z" pass.
func TestBakeTimestampTimezoneUsesISO8601Validator(t *testing.T) {
	dsn := testdb.New(t, "postgres")
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "bake_pg_tz_" + strings.ToLower(t.Name())
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	ctx := context.Background()
	if _, err := conn.Execute(ctx, `CREATE TABLE events (
		id SERIAL PRIMARY KEY,
		title VARCHAR(100) NOT NULL,
		starts_at TIMESTAMPTZ NOT NULL,
		ends_at TIMESTAMP NULL
	)`); err != nil {
		t.Fatal(err)
	}
	s, err := NewScanner(conn)
	if err != nil {
		t.Fatal(err)
	}
	m := model(t, s, "Events", ModelOptions{})
	got := map[string]string{}
	for _, fv := range m.Validation {
		var calls []string
		for _, r := range fv.Rules {
			calls = append(calls, r.Method+"("+strings.Join(r.Args, ",")+")")
		}
		got[fv.Field] = strings.Join(calls, " ")
	}
	wantStarts := "DateTime([]string{validation.DateTimeISO8601}) RequirePresence(validation.On(validation.OnCreate)) NotEmptyString()"
	if got["starts_at"] != wantStarts {
		t.Fatalf("starts_at validation = %q, want %q", got["starts_at"], wantStarts)
	}
	wantEnds := "DateTime([]string{validation.DateTimeISO8601}) AllowEmptyString()"
	if got["ends_at"] != wantEnds {
		t.Fatalf("ends_at validation = %q, want %q", got["ends_at"], wantEnds)
	}
	src, err := m.TableSource(Target{Package: "model"})
	if err != nil {
		t.Fatalf("TableSource: %v", err)
	}
	if !strings.Contains(string(src), `DateTime("starts_at", []string{validation.DateTimeISO8601})`) {
		t.Fatalf("generated TableSource missing DateTimeISO8601:\n%s", src)
	}

	// Confirm the generated validator accepts RFC3339, offset, fractional,
	// datetime-local, and SQL timestamps while rejecting malformed inputs.
	v := cakeval.NewValidator()
	v.DateTime("starts_at", []string{cakeval.DateTimeISO8601})
	for _, valid := range []string{
		"2027-06-15T09:00:00Z",
		"2027-06-15T09:00:00+02:00",
		"2027-06-15T09:00:00.123456Z",
		"2027-06-15T09:00",
		"2027-06-15 09:00:00",
	} {
		if errs := v.Validate(map[string]any{"starts_at": valid}, true); len(errs) != 0 {
			t.Errorf("expected %q to pass DateTimeISO8601, got %v", valid, errs)
		}
	}
	for _, invalid := range []string{"not-a-timestamp", "2027-02-30T09:00:00Z", "2027-06-15"} {
		if errs := v.Validate(map[string]any{"starts_at": invalid}, true); len(errs) == 0 {
			t.Errorf("expected %q to fail DateTimeISO8601", invalid)
		}
	}
}

// TestBakeJSONColumnsAndSensitiveDefaults verifies EVAL-01 and EVAL-02:
//   - PostgreSQL JSON / JSONB columns bake json.RawMessage with "encoding/json"
//   - Sensitive columns (password, password_hash, api_token, webhook_secret,
//     secret, token, remember_token) bake json:"-" and are omitted from Accessible().
func TestBakeJSONColumnsAndSensitiveDefaults(t *testing.T) {
	dsn := testdb.New(t, "postgres")
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "bake_pg_json_sec_" + strings.ToLower(t.Name())
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	ctx := context.Background()
	if _, err := conn.Execute(ctx, `CREATE TABLE accounts (
		id SERIAL PRIMARY KEY,
		email VARCHAR(255) NOT NULL,
		password_hash VARCHAR(255) NOT NULL,
		api_token VARCHAR(128),
		webhook_secret VARCHAR(128),
		remember_token VARCHAR(128),
		secret VARCHAR(128),
		metadata JSON,
		settings JSONB NOT NULL DEFAULT '{}'::jsonb
	)`); err != nil {
		t.Fatal(err)
	}
	s, err := NewScanner(conn)
	if err != nil {
		t.Fatal(err)
	}
	m := model(t, s, "Accounts", ModelOptions{})
	srcBytes, err := m.EntitySource(Target{Package: "model"})
	if err != nil {
		t.Fatalf("EntitySource: %v", err)
	}
	src := string(srcBytes)
	compact := strings.Join(strings.Fields(src), " ")
	for _, want := range []string{
		`"encoding/json"`,
		"Metadata json.RawMessage `json:\"metadata\" orm:\"metadata\"`",
		"Settings json.RawMessage `json:\"settings\" orm:\"settings\"`",
		"PasswordHash string `json:\"-\" orm:\"password_hash\"`",
		"APIToken *string `json:\"-\" orm:\"api_token\"`",
		"WebhookSecret *string `json:\"-\" orm:\"webhook_secret\"`",
		"RememberToken *string `json:\"-\" orm:\"remember_token\"`",
		"Secret *string `json:\"-\" orm:\"secret\"`",
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("EntitySource missing %q:\n%s", want, src)
		}
	}
	wantAccessible := []string{"email", "metadata", "settings"}
	if !reflect.DeepEqual(m.Accessible, wantAccessible) {
		t.Fatalf("Accessible = %v, want %v (sensitive columns must be omitted)", m.Accessible, wantAccessible)
	}
}
