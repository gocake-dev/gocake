package associationtest

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/Association/HasOneTest::testSetForeignKey, ORM/Association/HasOneTest::testPropertyOption, ORM/Association/HasOneTest::testPropertyNoPlugin
// The defaults come from the names: "Bios" of "Authors" is held in "bio"
// (also when a plugin prefix names it) and keyed by the target's
// "author_id", which refers to the source's primary key; each can be
// chosen instead.
func TestHasOneDefaults(t *testing.T) {
	writers := orm.NewTable[ormtest.Writer](orm.TableConfig{Alias: "Authors"})
	bios := orm.NewTable[ormtest.Bio](orm.TableConfig{Alias: "Bios"})
	a := orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
	if a.Name() != "Bios" || a.Property() != "bio" || !slices.Equal(a.ForeignKey(), []string{"author_id"}) || !slices.Equal(a.BindingKey(), []string{"id"}) || a.Dependent() {
		t.Errorf("name %q, property %q, foreign key %q, binding key %q, dependent %v", a.Name(), a.Property(), a.ForeignKey(), a.BindingKey(), a.Dependent())
	}
	b := orm.AddHasOne(writers, "Profiles", bios, orm.HasOneConfig{Property: "bio", ForeignKey: []string{"author_name"}, BindingKey: []string{"name"}})
	if b.Property() != "bio" || !slices.Equal(b.ForeignKey(), []string{"author_name"}) || !slices.Equal(b.BindingKey(), []string{"name"}) {
		t.Errorf("property %q, foreign key %q, binding key %q", b.Property(), b.ForeignKey(), b.BindingKey())
	}
	if !writers.HasAssociation("Profiles") {
		t.Error("the association is not registered")
	}
	others := orm.NewTable[ormtest.Writer](orm.TableConfig{Alias: "Authors"})
	if c := orm.AddHasOne(others, "Contacts.Bios", bios, orm.HasOneConfig{}); c.Property() != "bio" || c.Name() != "Bios" {
		t.Errorf("a plugin's association is held in %q and named %q, want \"bio\" and Bios", c.Property(), c.Name())
	}
}

// A hasOne whose source has no property of the right type, whose target
// has no foreign key column, or whose binding key is not a column, is a
// set-up mistake found when the tables are made.
func TestHasOneSetUpMistakes(t *testing.T) {
	writers := orm.NewTable[ormtest.Writer](orm.TableConfig{Alias: "Authors"})
	bios := orm.NewTable[ormtest.Bio](orm.TableConfig{Alias: "Bios"})
	authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors"})
	for name, add := range map[string]func(){
		"no property":    func() { orm.AddHasOne(writers, "Things", bios, orm.HasOneConfig{ForeignKey: []string{"author_id"}}) },
		"wrong type":     func() { orm.AddHasOne(writers, "Bios", authors, orm.HasOneConfig{ForeignKey: []string{"name"}}) },
		"no foreign key": func() { orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{ForeignKey: []string{"writer_id"}}) },
		"no binding key": func() { orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{BindingKey: []string{"email"}}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			add()
		}()
	}
}

// Contain puts the row whose foreign key holds each source's binding key
// in the property, a custom binding key as well as the primary key; a
// source without one gets nil.
func TestHasOneContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		writers, bios, name := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		got, err := writers.Find().Contain("Bios").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var bodies []string
		for _, w := range got {
			if w.Bio == nil {
				bodies = append(bodies, "")
				continue
			}
			bodies = append(bodies, w.Bio.Body)
		}
		if want := []string{"", "Nate writes", "", "Garrett writes"}; !reflect.DeepEqual(bodies, want) {
			t.Errorf("bios = %q, want %q", bodies, want)
		}

		byName := ormtest.WritersOn(name)
		orm.AddHasOne(byName, "Bios", bios, orm.HasOneConfig{BindingKey: []string{"name"}, ForeignKey: []string{"author_name"}})
		w, err := byName.Find().Contain("Bios").Where(map[string]any{"name": "garrett"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if w.Bio == nil || w.Bio.ID != 2 {
			t.Errorf("garrett's bio by name = %+v, want bio 2", w.Bio)
		}
	})
}

// Ports: ORM/Association/HasOneTest::testCanBeJoined
// The target can be joined to filter the sources by its columns.
func TestHasOneInnerJoinWith(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		writers, bios, _ := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		got, err := writers.Find().InnerJoinWith("Bios").Where(map[string]any{"Bios.body": "Garrett writes"}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Name != "garrett" {
			t.Errorf("got %+v, want garrett", got)
		}
	})
}

// Ports: ORM/TableTest::testSaveHasOne, ORM/Association/HasOneTest::testSaveAssociatedOnlyEntities
// Saving a source saves its hasOne entity after it, with the new key in
// the foreign key; both end clean. A source without one saves no target.
func TestHasOneSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		writers, bios, _ := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		jose := &ormtest.Writer{Name: "Jose", Bio: &ormtest.Bio{Body: "A body"}}
		jose.SetDirty("bio", true)
		if saved, err := writers.Save(ctx, jose); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if jose.ID != 5 || jose.Bio.ID != 3 || jose.Bio.AuthorID == nil || *jose.Bio.AuthorID != 5 {
			t.Errorf("writer %d, bio %d with author %v", jose.ID, jose.Bio.ID, jose.Bio.AuthorID)
		}
		if jose.Bio.IsDirty("author_id") || jose.IsDirty("bio") {
			t.Error("the saved entities are still dirty")
		}

		mark := &ormtest.Writer{Name: "Mark"}
		mark.SetDirty("bio", true)
		if saved, err := writers.Save(ctx, mark); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if n, _ := bios.Find().Count(ctx); n != 3 {
			t.Errorf("%d bios, want 3: a nil property saves nothing", n)
		}
	})
}

// A source whose hasOne entity cannot be saved is not saved either: the
// rule's errors are on the target, ErrorsOf nests them under the
// property, the source's key is zero again and the target's foreign key
// is unset.
func TestHasOneSaveIsAtomic(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		writers, bios, _ := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		rules := bios.Rules()
		rules.Add(rules.IsUnique([]string{"body"}, ""))

		w := ormtest.MustNewEntity(t, writers, map[string]any{"name": "Jose", "bio": map[string]any{"body": "Nate writes"}})
		if saved, err := writers.Save(ctx, w); err != nil || saved {
			t.Fatalf("saved %v, %v; want false", saved, err)
		}
		if w.ID != 0 || w.Bio.ID != 0 || w.Bio.AuthorID != nil || w.Bio.IsDirty("author_id") {
			t.Errorf("writer %d, bio %d with author %v after a failed save", w.ID, w.Bio.ID, w.Bio.AuthorID)
		}
		if n, _ := writers.Find().Count(ctx); n != 4 {
			t.Errorf("%d authors, want 4: the source was saved", n)
		}
		got, _ := json.Marshal(orm.ErrorsOf(w))
		if want := `{"bio":{"body":{"_isUnique":"This value is already in use"}}}`; string(got) != want {
			t.Errorf("errors = %s, want %s", got, want)
		}
	})
}

// Ports: ORM/Association/HasOneTest::testCascadeDeleteNullBindingNullForeign
// A dependent hasOne deletes the target row with its source; one that is
// not dependent, or a source whose binding key is null, deletes nothing.
func TestHasOneCascadeDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		writers, bios, name := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{Dependent: true})
		nate, err := writers.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := writers.Delete(ctx, nate); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if n, _ := bios.Find().Count(ctx); n != 1 {
			t.Errorf("%d bios, want 1: nate's is deleted", n)
		}

		byName := ormtest.WritersOn(name)
		orm.AddHasOne(byName, "Bios", bios, orm.HasOneConfig{Dependent: true, BindingKey: []string{"name"}, ForeignKey: []string{"author_name"}})
		orphan := ormtest.MustNewEntity(t, bios, map[string]any{"body": "abandoned"})
		if saved, err := bios.Save(ctx, orphan); err != nil || !saved {
			t.Fatal(saved, err)
		}
		before, _ := bios.Find().Count(ctx)
		if deleted, err := byName.Delete(ctx, &ormtest.Writer{ID: 1}); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if after, _ := bios.Find().Count(ctx); after != before {
			t.Errorf("%d bios after deleting a writer with a null binding key, want %d", after, before)
		}

		kept := ormtest.WritersOn(name)
		orm.AddHasOne(kept, "Bios", bios, orm.HasOneConfig{})
		before, _ = bios.Find().Count(ctx)
		if deleted, err := kept.Delete(ctx, &ormtest.Writer{ID: 4}); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if after, _ := bios.Find().Count(ctx); after != before {
			t.Errorf("%d bios, want %d: the association is not dependent", after, before)
		}
	})
}

// Ports: ORM/MarshallerTest::testMergeWithSingleAssociation
// Request data under a hasOne property is marshalled by the target: into
// a new entity for NewEntity (the property is dirty), and merged into the
// entity already there for PatchEntity, which keeps the same entity.
func TestHasOneMarshal(t *testing.T) {
	writers := orm.NewTable[ormtest.Writer](orm.TableConfig{Alias: "Authors"})
	bios := orm.NewTable[ormtest.Bio](orm.TableConfig{Alias: "Bios"})
	orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})

	w := ormtest.MustNewEntity(t, writers, map[string]any{"name": "mark", "bio": map[string]any{"body": "secret"}})
	if w.Bio == nil || w.Bio.Body != "secret" || !w.IsDirty("bio") || !w.Bio.IsDirty("body") {
		t.Fatalf("NewEntity: bio %+v, dirty %v", w.Bio, w.IsDirty("bio"))
	}

	bio := &ormtest.Bio{ID: 7, Body: "secret"}
	stored := &ormtest.Writer{ID: 3, Name: "mark", Bio: bio}
	stored.Clean()
	bio.Clean()
	ormtest.MustPatchEntity(t, writers, stored, map[string]any{"name": "Mark", "bio": map[string]any{"body": "not a secret"}})
	if stored.Bio != bio || bio.Body != "not a secret" || !stored.IsDirty("bio") || !stored.IsDirty("name") {
		t.Errorf("PatchEntity: bio %p (want %p) %+v, dirty bio %v", stored.Bio, bio, stored.Bio, stored.IsDirty("bio"))
	}

	empty := ormtest.MustNewEntity(t, writers, map[string]any{"name": "x", "bio": map[string]any{}})
	if empty.Bio == nil || empty.IsDirty("bio") {
		t.Errorf("an empty object: bio %+v, dirty %v; want a clean entity, a clean property", empty.Bio, empty.IsDirty("bio"))
	}
	notObject := ormtest.MustNewEntity(t, writers, map[string]any{"name": "x", "bio": "text"})
	if notObject.Bio != nil {
		t.Errorf("data that is not an object made %+v", notObject.Bio)
	}
}

// Closed properties are not marshalled, and the target's validator checks
// the nested data: its errors are nested under the property and keep the
// source from being saved.
func TestHasOneMarshalValidatesAndGuards(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		writers, bios, name := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		bios.SetValidator(orm.DefaultValidator, validation.NewValidator().NotEmptyString("body"))

		w := ormtest.MustNewEntity(t, writers, map[string]any{"name": "Jose", "bio": map[string]any{"body": ""}})
		if w.HasErrors() {
			t.Errorf("the writer's own errors: %v", w.Errors())
		}
		got, _ := json.Marshal(orm.ErrorsOf(w))
		if want := `{"bio":{"body":{"_empty":"This field cannot be left empty"}}}`; string(got) != want {
			t.Errorf("errors = %s, want %s", got, want)
		}
		if saved, err := writers.Save(ctx, w); err != nil || saved {
			t.Fatalf("saved %v, %v; want false", saved, err)
		}
		if n, _ := writers.Find().Count(ctx); n != 4 {
			t.Errorf("%d authors, want 4", n)
		}

		closed := orm.NewTable[ClosedWriter](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
		orm.AddHasOne(closed, "Bios", bios, orm.HasOneConfig{})
		c := ormtest.MustNewEntity(t, closed, map[string]any{"name": "x", "bio": map[string]any{"body": "y"}})
		if c.Bio != nil {
			t.Errorf("a closed property was marshalled: %+v", c.Bio)
		}
	})
}

// ClosedWriter does not open its bio to request data.
type ClosedWriter struct {
	orm.Entity
	ID   int
	Name string
	Bio  *ormtest.Bio
}

func (ClosedWriter) Accessible() map[string]bool { return map[string]bool{"name": true} }
