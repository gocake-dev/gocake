package tabletest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/TableTest::testHasValidator
// HasValidator is how code asks before Validator would fail: "default"
// always exists (it is created on first use), another name only once it
// has been set.
func TestTableHasValidator(t *testing.T) {
	table := ormtest.Authors()
	if !table.HasValidator("default") {
		t.Error(`HasValidator("default") = false, want true`)
	}
	if table.HasValidator("other") {
		t.Error(`HasValidator("other") = true before SetValidator`)
	}
	table.SetValidator("other", validation.NewValidator())
	if !table.HasValidator("other") {
		t.Error(`HasValidator("other") = false after SetValidator`)
	}
}

// Ports: ORM/TableTest::testValidatorDefault, ORM/TableTest::testValidatorSetter, ORM/TableValidationWithDefinerTest::testValidationWithDefinerTest
// The default validator is made once and kept, so rules added to it
// apply to every later NewEntity; a named validator set by the
// application is returned as given and is a different validator from
// the default. (CakePHP also checks the 'table' provider; gocake rules
// are closures that capture the table, so there is no provider to read.)
func TestTableValidatorDefaultAndSetter(t *testing.T) {
	ctx := context.Background()
	table := ormtest.Authors()
	def, err := table.Validator(ctx, orm.DefaultValidator)
	if err != nil || def == nil {
		t.Fatalf("Validator(default) = %v, %v", def, err)
	}
	if again, _ := table.Validator(ctx, orm.DefaultValidator); again != def {
		t.Errorf("a second Validator(default) = %p, want the same validator %p", again, def)
	}
	other := validation.NewValidator()
	table.SetValidator("forOtherStuff", other)
	if got, err := table.Validator(ctx, "forOtherStuff"); err != nil || got != other {
		t.Errorf("Validator(forOtherStuff) = %p, %v; want the validator set %p", got, err, other)
	}
	if other == def {
		t.Error("the named validator is the default one")
	}
}

// Ports: ORM/TableTest::testValidatorWithMissingMethod
// Asking for a validator nobody defined is a mistake in the application:
// it is reported, naming the validator and the table, rather than
// validating nothing.
func TestTableValidatorMissing(t *testing.T) {
	_, err := ormtest.Authors().Validator(context.Background(), "missing")
	if !errors.Is(err, orm.ErrMissingValidator) {
		t.Fatalf("Validator(missing) error = %v, want ErrMissingValidator", err)
	}
	if !strings.Contains(err.Error(), "`missing`") || !strings.Contains(err.Error(), "Authors") {
		t.Errorf("error %q does not name the validator and the table", err)
	}
}

// Ports: ORM/TableTest::testNewEntityAndValidation, ORM/TableTest::testCreateEntityAndValidation
// NewEntity validates the request data with the default validator, so a
// required field that is missing is reported on the entity; an empty
// entity (new(E), CakePHP's newEmptyEntity) is not built from data and
// carries no errors.
func TestNewEntityValidation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, _, _ := ormtest.SeedStories(t, kind, dsn)
		v, err := stories.Validator(ctx, orm.DefaultValidator)
		if err != nil {
			t.Fatal(err)
		}
		v.RequirePresence("title")
		e, err := stories.NewEntity(ctx, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		if len(e.FieldErrors("title")) == 0 {
			t.Errorf("NewEntity({}) errors = %v, want one on title", e.Errors())
		}
		if errs := new(ormtest.Story).Errors(); len(errs) != 0 {
			t.Errorf("an empty entity has errors %v", errs)
		}
	})
}

// Ports: ORM/TableTest::testPatchEntity, ORM/TableTest::testPatchEntities
// Patching stored entities changes their fields and leaves them stored,
// so that Save updates the rows rather than inserting copies.
func TestPatchEntityKeepsStoredEntities(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, _, _ := ormtest.SeedStories(t, kind, dsn)
		found, err := stories.Find().OrderByAsc("id").Limit(2).All(ctx)
		if err != nil || len(found) != 2 {
			t.Fatalf("find = %v, %v", found, err)
		}
		first := &found[0]
		if err := stories.PatchEntity(ctx, first, map[string]any{"title": "new title"}); err != nil {
			t.Fatal(err)
		}
		if first.Title != "new title" || stories.IsNew(first) {
			t.Errorf("patched %+v (new %v), want title %q and stored", first, stories.IsNew(first), "new title")
		}

		data := []any{
			map[string]any{"id": found[0].ID, "title": "new title"},
			map[string]any{"id": found[1].ID, "title": "new title2"},
		}
		patched, err := stories.PatchEntities(ctx, []*ormtest.Story{&found[0], &found[1]}, data)
		if err != nil || len(patched) != 2 {
			t.Fatalf("PatchEntities = %v, %v", patched, err)
		}
		for i, e := range patched {
			want := data[i].(map[string]any)["title"]
			if stories.IsNew(e) || e.Title != want {
				t.Errorf("entity %d: %+v (new %v), want title %v and stored", i, e, stories.IsNew(e), want)
			}
		}
	})
}

// vcStory is a story with a belongsTo and a hasMany, for the default
// associations of PatchEntity and PatchEntities.
type vcStory struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *ormtest.Author
	Notes    []vcNote
}

// vcNote is a vcStory's hasMany target.
type vcNote struct {
	orm.Entity
	ID      int
	StoryID *int
	Body    string
}

// Ports: ORM/TableTest::testPatchEntityMarshallerUsage, ORM/TableTest::testPatchEntitiesMarshallerUsage
// Without Associated, PatchEntity and PatchEntities marshal every
// association of the table (CakePHP passes 'associated' => all of them to
// the marshaller), so nested data for a belongsTo and a hasMany both
// arrive.
func TestPatchEntityMarshalsEveryAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, authors, name := ormtest.SeedStories(t, kind, dsn)
		stories := orm.NewTable[vcStory](orm.TableConfig{Alias: "Stories", Table: "stories", Connection: name})
		notes := orm.NewTable[vcNote](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: name})
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		orm.AddHasMany(stories, "Notes", notes, orm.HasManyConfig{})
		data := map[string]any{
			"title":  "nested",
			"author": map[string]any{"name": "ada"},
			"notes":  []any{map[string]any{"body": "first"}},
		}

		e := new(vcStory)
		if err := stories.PatchEntity(ctx, e, data); err != nil {
			t.Fatal(err)
		}
		if e.Author == nil || e.Author.Name != "ada" || len(e.Notes) != 1 || e.Notes[0].Body != "first" {
			t.Errorf("PatchEntity: author %+v, notes %+v; want both associations marshalled", e.Author, e.Notes)
		}

		many, err := stories.PatchEntities(ctx, []*vcStory{new(vcStory)}, []any{data})
		if err != nil || len(many) != 1 {
			t.Fatalf("PatchEntities = %v, %v", many, err)
		}
		if m := many[0]; m.Author == nil || m.Author.Name != "ada" || len(m.Notes) != 1 || m.Notes[0].Body != "first" {
			t.Errorf("PatchEntities: author %+v, notes %+v; want both associations marshalled", m.Author, m.Notes)
		}
	})
}

// Ports: ORM/TableTest::testValidatorWithEntityInContext
// A rule run by PatchEntity sees the entity being patched in its context
// (CakePHP's $context['entity']), so a rule can depend on what is stored.
func TestValidatorRuleSeesEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := ormtest.SeedAuthors(t, kind, dsn)
		var seen any
		v, err := table.Validator(ctx, orm.DefaultValidator)
		if err != nil {
			t.Fatal(err)
		}
		v.Add("name", "validateMe", validation.Rule{Func: func(_ any, vc *validation.Context) (bool, string) {
			seen = vc.Entity
			return vc.Entity != nil, "Entity not found in context"
		}})
		e := new(ormtest.Author)
		if err := table.PatchEntity(ctx, e, map[string]any{"name": "test"}); err != nil {
			t.Fatal(err)
		}
		if e.Name != "test" || len(e.Errors()) != 0 {
			t.Errorf("patched %+v with errors %v", e, e.Errors())
		}
		if seen != any(e) {
			t.Errorf("the rule saw entity %v, want the patched %p", seen, e)
		}
	})
}

// uniqueValidator is a validator whose "name" must be unique in table,
// with ValidateUnique's scope and config.
func uniqueValidator(table *orm.Table[ormtest.Author], scope []string, config orm.IsUniqueConfig, message string) *validation.Validator {
	v := validation.NewValidator()
	v.Add("name", "unique", validation.Rule{Func: table.ValidateUnique(scope, config), Message: message})
	return v
}

// Ports: ORM/TableTest::testValidateUnique
// validateUnique lets a form reject a taken value before Save: a value in
// use fails, a free one passes, a list never passes (it is not one
// value), and when the data updates a record its own row is not a
// duplicate.
func TestValidateUnique(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		v := uniqueValidator(ormtest.SeedAuthors(t, kind, dsn), nil, orm.IsUniqueConfig{}, "")
		cases := []struct {
			data      map[string]any
			newRecord bool
			valid     bool
		}{
			{map[string]any{"name": []any{"larry", "notthere"}}, true, false},
			{map[string]any{"name": "larry"}, true, false},
			{map[string]any{"name": "jose"}, true, true},
			{map[string]any{"name": "larry", "id": 3}, false, true},
			{map[string]any{"name": "larry", "id": "3"}, false, true},
			{map[string]any{"name": "larry", "id": 3}, true, false},
			{map[string]any{"name": "larry"}, false, false},
		}
		for _, c := range cases {
			errs := v.ValidateContext(ctx, c.data, c.newRecord, validation.ValidateOptions{})
			if (len(errs) == 0) != c.valid {
				t.Errorf("Validate(%v, new %v) = %v, want valid %v", c.data, c.newRecord, errs, c.valid)
			}
		}
	})
}

// Ports: ORM/TableTest::testValidateUniqueScope
// A scope makes the value unique only together with other columns: the
// same name with another id is not a duplicate. Data without the field
// does not run the rule.
func TestValidateUniqueScope(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		v := uniqueValidator(ormtest.SeedAuthors(t, kind, dsn), []string{"id"}, orm.IsUniqueConfig{}, "")
		if errs := v.Validate(map[string]any{"name": "larry", "id": 3}, true); len(errs) == 0 {
			t.Error("larry with id 3 passed, want a duplicate")
		}
		if errs := v.Validate(map[string]any{"name": "larry", "id": 1}, true); len(errs) != 0 {
			t.Errorf("larry with id 1 = %v, want valid", errs)
		}
		if errs := v.Validate(map[string]any{"name": "jose"}, true); len(errs) != 0 {
			t.Errorf("jose = %v, want valid", errs)
		}
	})
}

// scopedArticle is a row of site_articles, unique by site and author.
type scopedArticle struct {
	orm.Entity
	ID       int
	SiteID   int
	AuthorID *int
	Title    string
}

// Ports: ORM/TableTest::testValidateUniqueMultipleNulls
// With CompareNulls a null scope column is a value like another
// ('allowMultipleNulls' => false): a second (site 1, no author) row is a
// duplicate of the stored one, and the rule's message is reported.
// Without it the null makes the rule pass.
func TestValidateUniqueMultipleNulls(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "site_id INTEGER NOT NULL, author_id INTEGER NULL, title VARCHAR(255)", "site_articles")
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO site_articles (site_id, author_id, title) VALUES (1, 1, 'First'), (1, NULL, 'Null title')"); err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[scopedArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name})
		data := map[string]any{"site_id": 1, "author_id": nil, "title": "Null dupe"}

		v := validation.NewValidator()
		v.Add("site_id", "unique", validation.Rule{Func: table.ValidateUnique([]string{"author_id"}, orm.IsUniqueConfig{CompareNulls: true}), Message: "Must be unique."})
		want := validation.Errors{"site_id": {{Rule: "unique", Message: "Must be unique."}}}
		if got := v.Validate(data, true); !equalErrors(got, want) {
			t.Errorf("Validate = %v, want %v", got, want)
		}

		lenient := validation.NewValidator()
		lenient.Add("site_id", "unique", validation.Rule{Func: table.ValidateUnique([]string{"author_id"}, orm.IsUniqueConfig{})})
		if got := lenient.Validate(data, true); len(got) != 0 {
			t.Errorf("without CompareNulls Validate = %v, want valid", got)
		}
	})
}

// equalErrors compares two validation results rule by rule.
func equalErrors(a, b validation.Errors) bool {
	if len(a) != len(b) {
		return false
	}
	for field, fe := range a {
		other, ok := b[field]
		if !ok || len(fe) != len(other) {
			return false
		}
		for i := range fe {
			if fe[i].Rule != other[i].Rule || fe[i].Message != other[i].Message {
				return false
			}
		}
	}
	return true
}

// A cancelled request stops ValidateUnique's query, and the rule fails
// rather than reporting a value it could not check as unique.
func TestValidateUniqueCancelled(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		v := uniqueValidator(ormtest.SeedAuthors(t, kind, dsn), nil, orm.IsUniqueConfig{}, "")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if errs := v.ValidateContext(ctx, map[string]any{"name": "jose"}, true, validation.ValidateOptions{}); len(errs) == 0 {
			t.Error("a cancelled validation passed the unique rule")
		}
	})
}
