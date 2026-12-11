package savetest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// countAuthors returns the number of rows in authors.
func countAuthors(t *testing.T, table *orm.Table[ormtest.Author]) int {
	t.Helper()
	n, err := table.Find().Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Ports: ORM/TableTest::testSaveOrFail, ORM/TableTest::testSaveOrFailGetEntity, ORM/TableTest::testSaveOrFailErrorDisplay, ORM/TableTest::testSaveOrFailNestedError
// SaveOrFail turns a save that returns false into an error a caller
// cannot ignore, carrying the entity and, in its message, every
// validation error it and its associated entities had, so that a log
// line says why the save failed.
func TestSaveOrFail(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})

		// Nothing to insert: Save returns false, no entity errors.
		empty := &ormtest.Penman{}
		err := penmen.SaveOrFail(ctx, empty)
		var failed *orm.PersistenceFailedError
		if !errors.As(err, &failed) || failed.Entity != empty || failed.Operation != "save" {
			t.Fatalf("SaveOrFail = %v", err)
		}
		if err.Error() != "entity save failure" {
			t.Errorf("message = %q", err.Error())
		}

		p := &ormtest.Penman{Name: "bar"}
		p.SetFieldErrors("field", validation.FieldErrors{{Message: "Some message"}}, false)
		p.SetFieldErrors("multiple", validation.FieldErrors{{Rule: "one", Message: "One"}, {Rule: "two", Message: "Two"}}, false)
		err = penmen.SaveOrFail(ctx, p)
		want := `entity save failure: found the following errors (field.0: "Some message", multiple.one: "One", multiple.two: "Two")`
		if err == nil || err.Error() != want {
			t.Errorf("message = %v, want %s", err, want)
		}

		nested := &ormtest.Penman{Name: "bad", Tales: []ormtest.Tale{{Title: "not an entity"}}}
		nested.SetDirty("tales", true)
		nested.Tales[0].SetFieldErrors("title", validation.FieldErrors{{Message: "Bad value"}}, false)
		err = penmen.SaveOrFail(ctx, nested)
		want = `entity save failure: found the following errors (tales.0.title.0: "Bad value")`
		if !errors.As(err, &failed) || failed.Entity != nested || err.Error() != want {
			t.Errorf("nested: %v, want %s", err, want)
		}
		if n, err := penmen.Find().Where(map[string]any{"name IN": []string{"bar", "bad"}}).Count(ctx); err != nil || n != 0 {
			t.Errorf("%d rows saved (%v), want 0", n, err)
		}

		ok := &ormtest.Penman{Name: "saved"}
		if err := penmen.SaveOrFail(ctx, ok); err != nil || ok.ID == 0 {
			t.Errorf("SaveOrFail of a valid entity = %v, id %d", err, ok.ID)
		}
	})
}

// Ports: ORM/TableTest::testSaveManyArray, ORM/TableTest::testSaveManyOrFailArray
// SaveMany inserts a list together and tells afterSaveCommit about each
// entity once all are committed; every entity has its key afterwards.
func TestSaveManyArray(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		var committed []string
		authors.OnAfterSaveCommit(func(_ context.Context, _ *event.Event, a *ormtest.Author, isNew bool) error {
			if !isNew {
				t.Errorf("afterSaveCommit of %s: isNew false", a.Name)
			}
			committed = append(committed, a.Name)
			return nil
		})
		entities := []*ormtest.Author{{Name: "admad"}, {Name: "dakota"}}
		if ok, err := authors.SaveMany(ctx, entities); !ok || err != nil {
			t.Fatalf("SaveMany = %v, %v", ok, err)
		}
		for _, a := range entities {
			if a.ID == 0 || authors.IsNew(a) {
				t.Errorf("%s: id %d, new %v", a.Name, a.ID, authors.IsNew(a))
			}
		}
		if len(committed) != 2 {
			t.Errorf("afterSaveCommit ran for %v, want both", committed)
		}

		more := []*ormtest.Author{{Name: "jose"}, {Name: "mark"}}
		if err := authors.SaveManyOrFail(ctx, more); err != nil {
			t.Fatal(err)
		}
		if more[0].ID == 0 || more[1].ID == 0 || countAuthors(t, authors) != 8 {
			t.Errorf("ids %d, %d; %d rows", more[0].ID, more[1].ID, countAuthors(t, authors))
		}
	})
}

// Ports: ORM/TableTest::testSaveManyResultSet, ORM/TableTest::testSaveManyOrFailResultSet
// Saving rows read with their associations writes what changed; the
// afterSaveCommit listeners still see each entity dirty, with its
// original values, and only then are the entities and what they hold
// cleaned.
func TestSaveManyResultSet(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Sort: "Tales.id"})
		rows, err := penmen.Find().OrderByAsc("id").Contain("Tales").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		entities := make([]*ormtest.Penman, len(rows))
		for i := range rows {
			entities[i] = &rows[i]
		}
		if err := orm.SetColumnValue(entities[0], "name", "admad"); err != nil {
			t.Fatal(err)
		}
		if err := orm.SetColumnValue(&entities[0].Tales[0], "title", "First Article Edited"); err != nil {
			t.Fatal(err)
		}
		listened, checking := 0, true
		penmen.OnAfterSaveCommit(func(_ context.Context, _ *event.Event, p *ormtest.Penman, _ bool) error {
			listened++
			if !checking {
				return nil
			}
			if p.ID != 1 {
				if len(p.Dirty()) > 0 {
					t.Errorf("author %d dirty: %v", p.ID, p.Dirty())
				}
				return nil
			}
			if !p.IsDirty("name") || p.Name != "admad" {
				t.Errorf("author 1: dirty %v, name %q", p.Dirty(), p.Name)
			}
			if v, _ := orm.Original(p, "name"); v != "mariano" {
				t.Errorf("original name %v", v)
			}
			if !p.Tales[0].IsDirty("title") {
				t.Error("the first tale is clean in afterSaveCommit")
			}
			if v, _ := orm.Original(&p.Tales[0], "title"); v != "First Article" {
				t.Errorf("original title %v", v)
			}
			return nil
		})
		if ok, err := penmen.SaveMany(ctx, entities); !ok || err != nil {
			t.Fatalf("SaveMany = %v, %v", ok, err)
		}
		if listened != 4 {
			t.Errorf("afterSaveCommit ran %d times, want 4", listened)
		}
		checking = false
		if len(entities[0].Dirty()) > 0 || len(entities[0].Tales[0].Dirty()) > 0 {
			t.Errorf("still dirty: %v, %v", entities[0].Dirty(), entities[0].Tales[0].Dirty())
		}
		first, err := penmen.Find().OrderByAsc("id").First(ctx)
		if err != nil || first.Name != "admad" {
			t.Fatalf("first = %+v, %v", first, err)
		}

		if err := orm.SetColumnValue(entities[1], "name", "nathan"); err != nil {
			t.Fatal(err)
		}
		if err := penmen.SaveManyOrFail(ctx, entities); err != nil {
			t.Fatal(err)
		}
		if n, _ := penmen.Find().Where(map[string]any{"name": "nathan"}).Count(ctx); n != 1 {
			t.Errorf("%d rows named nathan, want 1", n)
		}
	})
}

// Ports: ORM/TableTest::testSaveManyFailed, ORM/TableTest::testSaveManyOrFailFailed
// One invalid entity saves none of the list: the rows already inserted
// are rolled back and every entity is new again, so the list can be
// corrected and saved again. SaveManyOrFail names the entity that failed.
func TestSaveManyFailed(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		before := countAuthors(t, authors)
		entities := []*ormtest.Author{{Name: "mark"}, {Name: "jose"}}
		entities[1].SetFieldErrors("name", validation.FieldErrors{{Message: "message"}}, false)
		if ok, err := authors.SaveMany(ctx, entities); ok || err != nil {
			t.Fatalf("SaveMany = %v, %v", ok, err)
		}
		if n := countAuthors(t, authors); n != before {
			t.Errorf("%d rows, want %d", n, before)
		}
		for _, a := range entities {
			if a.ID != 0 || !authors.IsNew(a) {
				t.Errorf("%s: id %d, new %v; want new again", a.Name, a.ID, authors.IsNew(a))
			}
		}

		err := authors.SaveManyOrFail(ctx, entities)
		var failed *orm.PersistenceFailedError
		if !errors.As(err, &failed) || failed.Entity != entities[1] || failed.Operation != "saveMany" {
			t.Fatalf("SaveManyOrFail = %v", err)
		}
		if want := `entity saveMany failure: found the following errors (name.0: "message")`; err.Error() != want {
			t.Errorf("message = %q", err.Error())
		}
		if n := countAuthors(t, authors); n != before || entities[0].ID != 0 {
			t.Errorf("%d rows, first id %d", n, entities[0].ID)
		}
	})
}

// Ports: ORM/TableTest::testSaveManyFailedWithException
// A listener's error stops the list and rolls back what it saved; the
// entities are new again, as after a false. A panic restores them too
// before it goes on.
func TestSaveManyFailedWithError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		before := countAuthors(t, authors)
		fail := errors.New("oh noes")
		panicking := false
		authors.OnBeforeSave(func(_ context.Context, _ *event.Event, a *ormtest.Author, _ bool) error {
			if a.Name != "jose" {
				return nil
			}
			if panicking {
				panic("oh noes")
			}
			return fail
		})
		entities := []*ormtest.Author{{Name: "mark"}, {Name: "jose"}}
		if ok, err := authors.SaveMany(ctx, entities); ok || !errors.Is(err, fail) {
			t.Fatalf("SaveMany = %v, %v", ok, err)
		}
		check := func() {
			t.Helper()
			for _, a := range entities {
				if a.ID != 0 || !authors.IsNew(a) {
					t.Errorf("%s: id %d, new %v; want new again", a.Name, a.ID, authors.IsNew(a))
				}
			}
			if n := countAuthors(t, authors); n != before {
				t.Errorf("%d rows, want %d", n, before)
			}
		}
		check()

		panicking = true
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic did not go on")
				}
			}()
			_, _ = authors.SaveMany(ctx, entities)
		}()
		check()
	})
}

// Ports: ORM/Rule/ExistsInNullableTest::testSaveMany, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsSaveMany
// The nullable existsIn rule checks each entity of a list on its own
// key: one with a null author passes on its site, one with a full key on
// both parts, and neither gets an error.
func TestSaveManyExistsInNullable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, authors, name := ormtest.SeedCompositeKeys(t, kind, dsn)
		for _, rule := range []func(*orm.RulesChecker[ormtest.RuledArticle], *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle]{
			ormtest.NullableRule("will error with array_combine warning"),
			ormtest.ExistsInNullable("will error with array_combine warning"),
		} {
			articles := orm.NewTable[ormtest.RuledArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name, PrimaryKey: []string{"id", "site_id"}})
			orm.AddBelongsTo(articles, "SiteAuthors", authors, orm.BelongsToConfig{ForeignKey: []string{"author_id", "site_id"}})
			rules := articles.Rules()
			rules.Add(rule(rules, authors))
			without, with := "New Site Article without Author", "New Site Article with Author"
			entities := []*ormtest.RuledArticle{
				{ID: 1, AuthorID: nil, SiteID: 1, Title: &without},
				{ID: 2, AuthorID: ormtest.Intp(1), SiteID: 1, Title: &with},
			}
			if ok, err := articles.SaveMany(ctx, entities); !ok || err != nil {
				t.Fatalf("SaveMany = %v, %v (errors %v, %v)", ok, err, entities[0].Errors(), entities[1].Errors())
			}
			for i, a := range entities {
				if len(a.Errors()) > 0 {
					t.Errorf("entity %d errors %v", i, a.Errors())
				}
			}
		}
	})
}
