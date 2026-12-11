package savetest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/TableTest::testDeleteCallbacksNonAtomic
// Delete's options: Atomic(false) deletes without a transaction of its
// own (afterDelete and afterDeleteCommit still run, and a delete that
// fails after its cascades leaves them done, where the atomic one undoes
// them); CheckRules(false) deletes past a refusing delete rule without
// its events; WithOption values reach the table's delete listeners and,
// with _primary false, the deletes its cascades run.
func TestDeleteOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		written := func(id int) int {
			t.Helper()
			n, err := tales.Find().Where(map[string]any{"author_id": id}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		// Non-atomic: the callbacks run, afterDeleteCommit too.
		var afterDelete, afterCommit bool
		penmen.OnAfterDelete(func(context.Context, *event.Event, *ormtest.Penman) error { afterDelete = true; return nil })
		penmen.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Penman) error { afterCommit = true; return nil })
		author, err := penmen.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, author, orm.Atomic(false)); !ok || err != nil {
			t.Fatalf("non-atomic Delete = %v, %v", ok, err)
		}
		if !afterDelete || !afterCommit {
			t.Errorf("non-atomic delete: afterDelete %v, afterDeleteCommit %v; want both", afterDelete, afterCommit)
		}

		// A delete that fails after its cascades: the row is gone before
		// the DELETE (a listener removed it), so Delete returns false.
		vanish := true
		penmen.OnBeforeDelete(func(ctx context.Context, _ *event.Event, p *ormtest.Penman) error {
			if vanish {
				_, err := penmen.DeleteAll(ctx, map[string]any{"id": p.ID})
				return err
			}
			return nil
		})
		mariano, err := penmen.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, mariano); ok || err != nil {
			t.Fatalf("atomic Delete of a vanished row = %v, %v", ok, err)
		}
		if n := written(1); n != 2 {
			t.Errorf("the atomic failed delete left %d tales of author 1, want 2 (rolled back)", n)
		}
		if ok, err := penmen.Delete(ctx, mariano, orm.Atomic(false)); ok || err != nil {
			t.Fatalf("non-atomic Delete of a vanished row = %v, %v", ok, err)
		}
		if n := written(1); n != 0 {
			t.Errorf("the non-atomic failed delete left %d tales of author 1, want 0 (nothing rolls back)", n)
		}
		vanish = false

		// CheckRules(false) skips a refusing rule and the rules events.
		rulesRan := false
		penmen.OnBeforeRules(func(context.Context, *event.Event, *ormtest.Penman, string) error { rulesRan = true; return nil })
		penmen.Rules().AddDelete(orm.RuleInvoker[ormtest.Penman]{Name: "never", Rule: func(context.Context, *ormtest.Penman) (bool, error) { return false, nil }})
		garrett, err := penmen.Get(ctx, 4)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, garrett); ok || err != nil || !rulesRan {
			t.Fatalf("Delete with a refusing rule = %v, %v (rules ran %v)", ok, err, rulesRan)
		}
		rulesRan = false
		if ok, err := penmen.Delete(ctx, garrett, orm.CheckRules(false)); !ok || err != nil || rulesRan {
			t.Fatalf("Delete with CheckRules(false) = %v, %v (rules ran %v)", ok, err, rulesRan)
		}

		// Custom options reach the listeners, and the cascades' deletes
		// with _primary false.
		source, recordSource := ormtest.OptionsCatcher()
		commit, recordCommit := ormtest.OptionsCatcher()
		cascaded, recordCascaded := ormtest.OptionsCatcher()
		penmen.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Penman) error { recordSource(ev); return nil })
		penmen.OnAfterDeleteCommit(func(_ context.Context, ev *event.Event, _ *ormtest.Penman) error { recordCommit(ev); return nil })
		tales.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Tale) error { recordCascaded(ev); return nil })
		if _, err := tales.Save(ctx, &ormtest.Tale{AuthorID: new(3), Title: "by larry"}); err != nil {
			t.Fatal(err)
		}
		larry, err := penmen.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, larry, orm.WithOption("foo", "bar"), orm.CheckRules(false)); !ok || err != nil {
			t.Fatalf("Delete with options = %v, %v", ok, err)
		}
		want := orm.Options{"foo": "bar", "atomic": true, "checkRules": false, "_primary": true}
		ormtest.WantOptions(t, "beforeDelete", *source, want)
		ormtest.WantOptions(t, "afterDeleteCommit", *commit, want)
		want["_primary"] = false
		ormtest.WantOptions(t, "cascaded beforeDelete", *cascaded, want)
	})
}

// Ports: ORM/TableTest::testOptionsBeingPassedToImplicitBelongsToManyDeletesUsingSaveReplace, ORM/TableTest::testOptionsBeingPassedToInternalSaveCallsUsingBelongsToManyLink, ORM/TableTest::testOptionsBeingPassedToInternalSaveCallsUsingBelongsToManyUnlink, ORM/TableTest::testOptionsBeingPassedToInternalSaveAndDeleteCallsUsingBelongsToManyReplaceLinks, ORM/TableTest::testBackwardsCompatibilityForBelongsToManyUnlinkCleanPropertyOption
// The options of a save, Link, Unlink or ReplaceLinks reach the junction
// table's save and delete listeners: a SaveReplace save's junction
// deletes are not primary, the others are; Unlink adds cleanProperty
// (false with UnlinkKeepProperty, CakePHP's unlink(..., false)).
// gocake's options hold the custom values with atomic, checkRules and
// _primary only: 'associated', 'checkExisting' and '_cleanOnSuccess' of
// CakePHP's array are typed SaveOption values or not options in gocake.
func TestBelongsToManyOptionsReachJunction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links,
			SaveStrategy: orm.SaveReplace, CascadeCallbacks: true,
		})
		saved, recordSave := ormtest.OptionsCatcher()
		deleted, recordDelete := ormtest.OptionsCatcher()
		links.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *ormtest.LkLink, _ bool) error { recordSave(ev); return nil })
		links.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.LkLink) error { recordDelete(ev); return nil })
		get := func(id int) *ormtest.LkPost {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		tag := func(id int) ormtest.LkTag {
			t.Helper()
			tg, err := tags.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return *tg
		}
		foo := orm.WithOption("foo", "bar")

		// A SaveReplace save emptying post 1's tags.
		post := get(1)
		post.Tags = nil
		post.SetDirty("tags", true)
		if ok, err := posts.Save(ctx, post, foo); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "SaveReplace junction delete", *deleted, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": false})

		// Link.
		post = get(2)
		if ok, err := assoc.Link(ctx, post, []ormtest.LkTag{tag(2)}, foo); !ok || err != nil {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "Link junction save", *saved, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true})

		// Unlink.
		*deleted = nil
		post = get(2)
		if ok, err := assoc.Unlink(ctx, post, []ormtest.LkTag{tag(2)}, foo); !ok || err != nil {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "Unlink junction delete", *deleted, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true, "cleanProperty": true})

		// ReplaceLinks: a new tag is linked, tag 1 unlinked, tag 3 kept.
		*saved, *deleted = nil, nil
		post = get(2)
		if ok, err := assoc.ReplaceLinks(ctx, post, []ormtest.LkTag{{Name: "new"}, tag(3)}, foo); !ok || err != nil {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		want := orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true}
		ormtest.WantOptions(t, "ReplaceLinks junction save", *saved, want)
		ormtest.WantOptions(t, "ReplaceLinks junction delete", *deleted, want)

		// Unlink keeping the property.
		post = get(2)
		if ok, err := assoc.Unlink(ctx, post, []ormtest.LkTag{tag(3)}, orm.UnlinkKeepProperty()); !ok || err != nil {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "UnlinkKeepProperty junction delete", *deleted, orm.Options{"atomic": true, "checkRules": true, "_primary": true, "cleanProperty": false})
	})
}

// Ports: ORM/TableTest::testOptionsBeingPassedToImplicitHasManyDeletesUsingSaveReplace, ORM/TableTest::testOptionsBeingPassedToInternalSaveCallsUsingHasManyLink, ORM/TableTest::testOptionsBeingPassedToInternalSaveCallsUsingHasManyUnlink, ORM/TableTest::testOptionsBeingPassedToInternalSaveAndDeleteCallsUsingHasManyReplace, ORM/TableTest::testBackwardsCompatibilityForHasManyUnlinkCleanPropertyOption
// The options of a save, Link, Unlink or Replace reach the target
// table's save and delete listeners: a SaveReplace save's deletes are not
// primary, the others are; Unlink adds cleanProperty (false with
// UnlinkKeepProperty); the saves and deletes a save or Replace runs
// through the association carry its source table as '_sourceTable'.
// CakePHP's 'associated', 'checkExisting' and '_cleanOnSuccess' are not
// options in gocake (see TestBelongsToManyOptionsReachJunction).
func TestHasManyOptionsReachTarget(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		assoc := orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true, SaveStrategy: orm.SaveReplace})
		saved, recordSave := ormtest.OptionsCatcher()
		deleted, recordDelete := ormtest.OptionsCatcher()
		tales.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *ormtest.Tale, _ bool) error { recordSave(ev); return nil })
		tales.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Tale) error { recordDelete(ev); return nil })
		author := func(id int) *ormtest.Penman {
			t.Helper()
			p, err := penmen.Find().Contain("Tales").Where(map[string]any{"Authors.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		tale := func(id int) ormtest.Tale {
			t.Helper()
			tl, err := tales.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return *tl
		}
		foo := orm.WithOption("foo", "bar")

		// A SaveReplace save emptying author 1's tales.
		a := author(1)
		a.Tales = nil
		a.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, a, foo); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		source := orm.AnyTable(penmen)
		ormtest.WantOptions(t, "SaveReplace delete", *deleted, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": false, "_sourceTable": source})

		// Link.
		a = author(1)
		if ok, err := assoc.Link(ctx, a, []ormtest.Tale{tale(4)}, foo); !ok || err != nil {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "Link save", *saved, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true, "_sourceTable": source})

		// Unlink.
		*deleted = nil
		a = author(1)
		if ok, err := assoc.Unlink(ctx, a, []ormtest.Tale{tale(4)}, foo); !ok || err != nil {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "Unlink delete", *deleted, orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true, "cleanProperty": true})

		// Replace: a new tale is saved, tale 2 of author 3 deleted.
		*saved, *deleted = nil, nil
		larry := author(3)
		if ok, err := assoc.Replace(ctx, larry, []ormtest.Tale{{Title: "new"}}, foo); !ok || err != nil {
			t.Fatalf("Replace = %v, %v", ok, err)
		}
		want := orm.Options{"foo": "bar", "atomic": true, "checkRules": true, "_primary": true, "_sourceTable": source}
		ormtest.WantOptions(t, "Replace save", *saved, want)
		ormtest.WantOptions(t, "Replace delete", *deleted, want)

		// Unlink keeping the property.
		larry = author(3)
		if ok, err := assoc.Unlink(ctx, larry, larry.Tales, orm.UnlinkKeepProperty()); !ok || err != nil {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "UnlinkKeepProperty delete", *deleted, orm.Options{"atomic": true, "checkRules": true, "_primary": true, "cleanProperty": false})
	})
}
