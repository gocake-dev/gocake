package associationtest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/Association/HasManyTest::testSetForeignKey, ORM/Association/HasManyTest::testPropertyOption, ORM/Association/HasManyTest::testPropertyNoPlugin, ORM/Association/HasManyTest::testSaveDefaultSaveStrategy, ORM/Association/HasManyTest::testInvalidSaveStrategy, ORM/Association/HasManyTest::testSetSaveStrategy
// The defaults come from the names: "Tales" of the table "authors" is
// held in "tales" (also when a plugin prefix names it), keyed by
// "author_id" (the source's table name singularized, where hasOne uses
// the alias), saved with the append strategy and not dependent; each can
// be chosen, the replace strategy too, and an unknown save strategy is a
// set-up mistake.
func TestHasManyDefaults(t *testing.T) {
	penmen := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Writers", Table: "authors"})
	tales := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Tales"})
	a := orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
	if a.Name() != "Tales" || a.Property() != "tales" || !slices.Equal(a.ForeignKey(), []string{"author_id"}) || !slices.Equal(a.BindingKey(), []string{"id"}) ||
		a.Dependent() || a.CascadeCallbacks() || a.SaveStrategy() != orm.SaveAppend || a.Target() != tales {
		t.Errorf("property %q, foreign key %q, binding key %q, dependent %v, callbacks %v, strategy %q",
			a.Property(), a.ForeignKey(), a.BindingKey(), a.Dependent(), a.CascadeCallbacks(), a.SaveStrategy())
	}
	if b := orm.AddHasMany(penmen, "Thing", tales, orm.HasManyConfig{Property: "things", ForeignKey: []string{"title"}, BindingKey: []string{"name"}}); b.Property() != "things" || !slices.Equal(b.ForeignKey(), []string{"title"}) || !slices.Equal(b.BindingKey(), []string{"name"}) {
		t.Errorf("property %q, foreign key %q, binding key %q", b.Property(), b.ForeignKey(), b.BindingKey())
	}
	if c := orm.AddHasMany(penmen, "Contacts.Fables", tales, orm.HasManyConfig{Property: "tales"}); c.Property() != "tales" || c.Name() != "Fables" {
		t.Errorf("property %q, name %q, want tales and Fables (no plugin prefix)", c.Property(), c.Name())
	}
	if r := orm.AddHasMany(penmen, "Replaced", tales, orm.HasManyConfig{Property: "things", SaveStrategy: orm.SaveReplace}); r.SaveStrategy() != orm.SaveReplace {
		t.Errorf("strategy %q, want replace", r.SaveStrategy())
	}
	for name, config := range map[string]orm.HasManyConfig{
		"strategy":    {SaveStrategy: "anotherThing"},
		"foreign key": {ForeignKey: []string{"nope"}},
		"binding key": {BindingKey: []string{"nope"}},
		"property":    {Property: "nope"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			orm.AddHasMany(orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors"}), "Tales", tales, config)
		}()
	}
}

// Ports: ORM/Association/HasManyTest::testEagerLoader, ORM/Query/SelectQueryTest::testHasManyEagerLoadingNoHydration
// Contain puts each source's rows in its property with one more query;
// a source with none gets an empty list, never nil, so that it is shown
// as [] rather than left out.
func TestHasManyContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		got, err := penmen.Find().Contain("Tales").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][]int{"mariano": {1, 3}, "nate": {}, "larry": {2}, "garrett": {}}
		if len(got) != 4 {
			t.Fatalf("%d authors", len(got))
		}
		for _, p := range got {
			if p.Tales == nil || !reflect.DeepEqual(ormtest.TaleIDs(p.Tales), want[p.Name]) {
				t.Errorf("%s: tales %v (nil %v), want %v", p.Name, ormtest.TaleIDs(p.Tales), p.Tales == nil, want[p.Name])
			}
			for _, tale := range p.Tales {
				if tale.AuthorID == nil || *tale.AuthorID != p.ID {
					t.Errorf("%s holds tale %d of author %v", p.Name, tale.ID, tale.AuthorID)
				}
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHasManyEagerLoadingDeep, ORM/Query/SelectQueryTest::testHasManyEagerLoadingFromSecondaryTable
// A dotted contain path loads the associations of the associated rows:
// each author's tales with their author again, and each tale's author
// with all of that author's tales.
func TestNestedContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})

		got, err := penmen.Find().Contain("Tales.Authors").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range got {
			for _, tale := range p.Tales {
				if tale.Author == nil || tale.Author.ID != p.ID || tale.Author.Name != p.Name {
					t.Errorf("tale %d of %s: author %+v", tale.ID, p.Name, tale.Author)
				}
			}
		}

		// The first step is implied by the path and merged with a plain
		// mention of it; names compare exactly, as in CakePHP 5.
		if _, err := tales.Find().Contain("authors").All(ctx); !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Fatalf("contain of a lower-cased name: %v, want ErrUnknownAssociation", err)
		}
		list, err := tales.Find().Contain("Authors", "Authors.Tales").OrderByAsc("Tales.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := [][]int{{1, 3}, {2}, {1, 3}, nil}
		for i, tale := range list {
			if want[i] == nil {
				if tale.Author != nil {
					t.Errorf("tale %d has author %+v", tale.ID, tale.Author)
				}
				continue
			}
			if tale.Author == nil || !reflect.DeepEqual(ormtest.TaleIDs(tale.Author.Tales), want[i]) {
				t.Errorf("tale %d: author %+v", tale.ID, tale.Author)
			}
		}

		if _, err := penmen.Find().Contain("Tales.Nothing").All(ctx); err == nil {
			t.Error("an unknown nested association is no error")
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveAppendSaveStrategy, ORM/Association/HasManyTest::testSaveAssociatedEmptySetWithAppendStrategyDoesNotAffectAssociatedRecordsOnCreate, ORM/Association/HasManyTest::testSaveAssociatedEmptySetWithAppendStrategyDoesNotAffectAssociatedRecordsOnUpdate
// Saving a source saves the rows in its property with its key in their
// foreign key; with the append strategy, rows left out of the property,
// or an empty property, unlink nothing.
func TestHasManySaveAppend(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		count := func(id int) int {
			n, err := tales.Find().Where(map[string]any{"author_id": id}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		p := ormtest.MustNewEntity(t, penmen, map[string]any{"name": "mylux"})
		p.Tales = []ormtest.Tale{{Title: "One Random Post"}, {Title: "Another Random Post"}, {Title: "One more random post"}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(p.ID); n != 3 {
			t.Fatalf("%d tales saved, want 3", n)
		}
		for _, tale := range p.Tales {
			if tale.ID == 0 || tale.AuthorID == nil || *tale.AuthorID != p.ID {
				t.Errorf("tale %+v was not saved with the author's key", tale)
			}
		}
		dropped := p.Tales[0].ID
		p.Tales = p.Tales[1:]
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(p.ID); n != 3 {
			t.Errorf("%d tales after leaving one out, want 3", n)
		}
		if ok, _ := tales.Exists(ctx, map[string]any{"id": dropped}); !ok {
			t.Error("the tale left out was deleted")
		}

		// An empty set, on create and on update, changes nothing.
		empty := ormtest.MustNewEntity(t, penmen, map[string]any{"name": "empty"})
		empty.Tales = []ormtest.Tale{}
		empty.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, empty); err != nil || !ok {
			t.Fatal(ok, err)
		}
		mariano, err := penmen.Find().Contain("Tales").Where(map[string]any{"name": "mariano"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mariano.Tales = []ormtest.Tale{}
		mariano.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, mariano); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(mariano.ID); n != 2 {
			t.Errorf("%d tales of mariano after saving an empty set, want 2", n)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveReplaceSaveStrategy, ORM/Association/HasManyTest::testSaveReplaceSaveStrategyNotAdding, ORM/Association/HasManyTest::testSaveAssociatedEmptySetWithReplaceStrategyDoesNotAffectAssociatedRecordsOnCreate, ORM/Association/HasManyTest::testSaveAssociatedEmptySetWithReplaceStrategyRemovesAssociatedRecordsOnUpdate
// With the replace strategy the property is the whole set: a row left
// out of it is unlinked (its nullable foreign key set to NULL, the row
// kept), an empty property on a stored source unlinks every row, and an
// empty property on a new source touches nothing.
func TestHasManySaveReplace(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})
		count := func(id int) int {
			n, err := tales.Find().Where(map[string]any{"author_id": id}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		p := ormtest.MustNewEntity(t, penmen, map[string]any{"name": "mylux"})
		p.Tales = []ormtest.Tale{{Title: "One Random Post"}, {Title: "Another Random Post"}, {Title: "One more random post"}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(p.ID); n != 3 {
			t.Fatalf("%d tales saved, want 3", n)
		}
		dropped := p.Tales[0].ID
		p.Tales = p.Tales[1:]
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(p.ID); n != 2 {
			t.Errorf("%d tales after leaving one out, want 2", n)
		}
		left, err := tales.Get(ctx, dropped)
		if err != nil {
			t.Fatalf("the tale left out was deleted: %v", err)
		}
		if left.AuthorID != nil {
			t.Errorf("the tale left out still has author %d", *left.AuthorID)
		}

		p.Tales = []ormtest.Tale{}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count(p.ID); n != 0 {
			t.Errorf("%d tales after saving an empty set, want 0", n)
		}

		before, _ := tales.Find().Where(map[string]any{"author_id IS NOT": nil}).Count(ctx)
		empty := ormtest.MustNewEntity(t, penmen, map[string]any{"name": "empty"})
		empty.Tales = []ormtest.Tale{}
		empty.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, empty); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if after, _ := tales.Find().Where(map[string]any{"author_id IS NOT": nil}).Count(ctx); after != before || count(1) != 2 {
			t.Errorf("saving a new author with an empty set changed the links: %d linked tales, was %d", after, before)
		}

		mariano, err := penmen.Find().Contain("Tales").Where(map[string]any{"name": "mariano"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mariano.Tales = []ormtest.Tale{}
		mariano.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, mariano); err != nil || !ok {
			t.Fatal(ok, err)
		}
		reloaded, err := penmen.Find().Contain("Tales").Where(map[string]any{"name": "mariano"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(reloaded.Tales) != 0 {
			t.Errorf("mariano has tales %v after saving an empty set", ormtest.TaleIDs(reloaded.Tales))
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveReplaceSaveStrategyDependent, ORM/Association/HasManyTest::testSaveReplaceSaveStrategyDependentWithStringKeys
// A dependent association deletes the rows left out of the property
// instead of unlinking them, with one DELETE or, with CascadeCallbacks,
// through the target table so that the rows' own dependents go too.
// (WithStringKeys keeps entities under string keys, which a Go slice
// cannot; what it checks, that the remaining entities are kept and the
// others deleted, is the same here.)
func TestHasManySaveReplaceDependent(t *testing.T) {
	for _, callbacks := range []bool{false, true} {
		t.Run(map[bool]string{false: "one delete", true: "callbacks"}[callbacks], func(t *testing.T) { testSaveReplaceDependent(t, callbacks) })
	}
}

// testSaveReplaceDependent is TestHasManySaveReplaceDependent with or
// without CascadeCallbacks.
func testSaveReplaceDependent(t *testing.T, callbacks bool) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		notes := orm.NewTable[ormtest.Remark](orm.TableConfig{Alias: "Notes", Connection: name})
		orm.AddHasMany(tales, "Notes", notes, orm.HasManyConfig{Dependent: true})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{SaveStrategy: orm.SaveReplace, Dependent: true, CascadeCallbacks: callbacks})

		mariano, err := penmen.Find().Contain("Tales").Where(map[string]any{"name": "mariano"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(mariano.Tales, func(a, b ormtest.Tale) int { return a.ID - b.ID })
		mariano.Tales = append(mariano.Tales[1:], ormtest.Tale{Title: "New First"})
		mariano.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, mariano); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, _ := tales.Exists(ctx, map[string]any{"id": 1}); ok {
			t.Errorf("callbacks %v: the tale left out was not deleted", callbacks)
		}
		ids, err := tales.Find().Where(map[string]any{"author_id": 1}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := ormtest.TaleIDs(ids); len(got) != 2 || got[0] != 3 {
			t.Errorf("callbacks %v: mariano's tales %v, want 3 and the new one", callbacks, got)
		}
		n, _ := notes.Find().Where(map[string]any{"tale_id": 1}).Count(ctx)
		if want := map[bool]int{false: 2, true: 0}[callbacks]; n != want {
			t.Errorf("callbacks %v: %d notes of the deleted tale, want %d", callbacks, n, want)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveReplaceSaveStrategyNotNullable, ORM/Association/HasManyTest::testSaveReplaceSaveStrategyAdding
// A row whose foreign key cannot be NULL cannot be unlinked, so the
// replace strategy deletes it even when the association is not
// dependent; a new entity added to the set is saved with the source's key.
func TestHasManySaveReplaceNotNullable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, name := ormtest.SeedTales(t, kind, dsn)
		notes := orm.NewTable[ormtest.Remark](orm.TableConfig{Alias: "Notes", Connection: name})
		orm.AddHasMany(tales, "Notes", notes, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})

		tale := ormtest.MustNewEntity(t, tales, map[string]any{"title": "Bakeries are sky rocketing"})
		tale.Notes = []ormtest.Remark{{Body: "That is true!"}, {Body: "Of course"}}
		tale.SetDirty("notes", true)
		if ok, err := tales.Save(ctx, tale); err != nil || !ok {
			t.Fatal(ok, err)
		}
		dropped := tale.Notes[0].ID
		tale.Notes = append(tale.Notes[1:], ormtest.Remark{Body: "new comment"})
		tale.SetDirty("notes", true)
		if ok, err := tales.Save(ctx, tale); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n, _ := notes.Find().Where(map[string]any{"tale_id": tale.ID}).Count(ctx); n != 2 {
			t.Errorf("%d notes, want 2", n)
		}
		if ok, _ := notes.Exists(ctx, map[string]any{"id": dropped}); ok {
			t.Error("the note left out was not deleted")
		}
		if ok, _ := notes.Exists(ctx, map[string]any{"body": "new comment", "tale_id": tale.ID}); !ok {
			t.Error("the added note was not saved")
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveAssociatedWithFailedRuleOnAssociated
// One target that breaks a rule fails the whole save: nothing is
// written, and the error is on that target, nested by its index.
func TestHasManySaveFailedRuleOnAssociated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})
		rules := tales.Rules()
		rules.Add(rules.IsUnique([]string{"title"}, ""))

		p := ormtest.MustNewEntity(t, penmen, map[string]any{"name": "bakeries"})
		p.Tales = []ormtest.Tale{{Title: "That is true!"}, {Title: "First Article"}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || ok {
			t.Fatalf("Save = %v, %v; want false", ok, err)
		}
		if p.ID != 0 {
			t.Errorf("the new author kept the key %d", p.ID)
		}
		if n, _ := penmen.Find().Where(map[string]any{"name": "bakeries"}).Count(ctx); n != 0 {
			t.Error("the author was saved")
		}
		if n, _ := tales.Find().Where(map[string]any{"title": "That is true!"}).Count(ctx); n != 0 {
			t.Error("the first tale was saved")
		}
		errs := orm.ErrorsOf(p)
		if p.Tales[0].HasErrors() || !p.Tales[1].HasErrors() {
			t.Errorf("errors: %v", errs)
		}
		want := validation.FieldErrors{{Rule: "_isUnique", Message: "This value is already in use"}}
		if got := p.Tales[1].Errors()["title"]; !reflect.DeepEqual(got, want) {
			t.Errorf("tale 1 title errors %v, want %v", got, want)
		}
		if _, ok := errs.Associated["tales"]; !ok {
			t.Errorf("ErrorsOf does not nest the tales' errors: %v", errs)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testCascadeDeleteCallbacksRuleFailure
// A dependent association deletes the source's rows with it: with one
// DELETE, or with cascading callbacks one by one through the target
// table, whose own cascades then run too and whose delete rules can stop
// the whole delete.
func TestHasManyCascadeDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		notes := orm.NewTable[ormtest.Remark](orm.TableConfig{Alias: "Notes", Connection: name})
		orm.AddHasMany(tales, "Notes", notes, orm.HasManyConfig{Dependent: true})
		count := func(table string) int {
			var n int
			var err error
			switch table {
			case "authors":
				n, err = penmen.Find().Count(ctx)
			case "tales":
				n, err = tales.Find().Count(ctx)
			default:
				n, err = notes.Find().Count(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		author := func(id int) *ormtest.Penman {
			p, err := penmen.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		// Not dependent: the rows stay.
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		if ok, err := penmen.Delete(ctx, author(2)); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count("tales"); n != 4 {
			t.Errorf("%d tales after deleting an author without dependents, want 4", n)
		}

		// Dependent without callbacks: one DELETE, the notes stay.
		direct := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
		orm.AddHasMany(direct, "Tales", tales, orm.HasManyConfig{Dependent: true})
		if ok, err := direct.Delete(ctx, author(3)); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count("tales"); n != 3 {
			t.Errorf("%d tales after deleting larry, want 3", n)
		}
		if n := count("notes"); n != 3 {
			t.Errorf("%d notes after a delete without callbacks, want 3", n)
		}

		// Dependent with callbacks: a delete rule of the target stops it.
		cascading := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
		orm.AddHasMany(cascading, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		refuse := true
		tales.Rules().AddDelete(orm.RuleInvoker[ormtest.Tale]{Name: "refuse", Rule: func(context.Context, *ormtest.Tale) (bool, error) { return !refuse, nil }})
		if ok, err := cascading.Delete(ctx, author(1)); err != nil || ok {
			t.Fatalf("Delete with a refusing rule = %v, %v", ok, err)
		}
		if n := count("authors"); n != 2 {
			t.Errorf("%d authors after a refused delete, want 2", n)
		}
		if n := count("tales"); n != 3 {
			t.Errorf("%d tales after a refused delete, want 3", n)
		}

		// Allowed: the tales go one by one, and their notes with them.
		refuse = false
		if ok, err := cascading.Delete(ctx, author(1)); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n := count("tales"); n != 1 {
			t.Errorf("%d tales after deleting mariano, want only the anonymous one", n)
		}
		if n := count("notes"); n != 1 {
			t.Errorf("%d notes after deleting mariano's tales, want larry's tale's one", n)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFormatResults
// Formatters run in the order the modes put them, after the contained
// rows are loaded, so a formatter can fill a field from them (a count of
// the author's tales here); Overwrite drops the others, and a nil
// formatter is only allowed with it.
func TestFormatResults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		var order []string
		step := func(name string) orm.Formatter[ormtest.Penman] {
			return func(list []ormtest.Penman, _ orm.AnyQuery) []ormtest.Penman {
				order = append(order, name)
				return list
			}
		}
		counted := func(list []ormtest.Penman, _ orm.AnyQuery) []ormtest.Penman {
			for i := range list {
				list[i].Name += "/" + string(rune('0'+len(list[i].Tales)))
			}
			return list
		}
		q := penmen.Find().Contain("Tales").OrderByAsc("Authors.id").
			FormatResults(step("one"), orm.FormatAppend).
			FormatResults(step("two"), orm.FormatAppend).
			FormatResults(step("zero"), orm.FormatPrepend).
			FormatResults(counted, orm.FormatAppend)
		got, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(order, []string{"zero", "one", "two"}) {
			t.Errorf("formatters ran in the order %v", order)
		}
		var names []string
		for _, p := range got {
			names = append(names, p.Name)
		}
		if want := []string{"mariano/2", "nate/0", "larry/1", "garrett/0"}; !reflect.DeepEqual(names, want) {
			t.Errorf("names %v, want %v", names, want)
		}
		if n, err := q.Count(ctx); err != nil || n != 4 {
			t.Errorf("Count = %d, %v", n, err)
		}

		order = nil
		first, err := penmen.Find().FormatResults(step("one"), orm.FormatAppend).
			FormatResults(step("two"), orm.FormatOverwrite).First(ctx)
		if err != nil || first == nil || !reflect.DeepEqual(order, []string{"two"}) {
			t.Errorf("First = %v, %v; formatters %v", first, err, order)
		}
		order = nil
		if _, err := penmen.Find().FormatResults(step("one"), orm.FormatAppend).FormatResults(nil, orm.FormatOverwrite).All(ctx); err != nil || order != nil {
			t.Errorf("after overwriting with nil: %v, formatters %v", err, order)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("a nil formatter appended does not panic")
				}
			}()
			penmen.Find().FormatResults(nil, orm.FormatAppend)
		}()
	})
}
