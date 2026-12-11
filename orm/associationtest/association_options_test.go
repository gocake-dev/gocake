package associationtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A Save with CheckRules(false) writes the junction rows of its
// belongsToMany targets without the junction table's rules, as
// _saveLinks passes the save's $options to the junction's save: a caller
// who turns rules off for a save must not have it fail on rules it asked
// to skip one table further down.
func TestBelongsToManyJunctionSaveCheckRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links,
		})
		links.Rules().Add(orm.RuleInvoker[ormtest.LkLink]{Name: "refuse", ErrorField: "tag_id", Message: "refused",
			Rule: func(context.Context, *ormtest.LkLink) (bool, error) { return false, nil }})
		withTag2 := func() *ormtest.LkPost {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 2}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			tag, err := tags.Get(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			p.Tags = append(p.Tags, *tag)
			p.SetDirty("tags", true)
			return p
		}
		linked := func() int {
			t.Helper()
			n, err := links.Find().Where(map[string]any{"post_id": 2, "tag_id": 2}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		if ok, err := posts.Save(ctx, withTag2()); err != nil || ok {
			t.Fatalf("Save with the junction's rule = %v, %v; want false", ok, err)
		}
		if n := linked(); n != 0 {
			t.Fatalf("refused link written: %d rows", n)
		}
		if ok, err := posts.Save(ctx, withTag2(), orm.CheckRules(false)); err != nil || !ok {
			t.Fatalf("Save with CheckRules(false) = %v, %v; want true", ok, err)
		}
		if n := linked(); n != 1 {
			t.Errorf("link rows = %d, want 1", n)
		}
	})
}

// Unlink keeps the atomic, checkRules and cleanProperty values its
// caller gives and fills in only the missing ones ($options += [...] in
// HasMany::unlink and Table::deleteMany): CheckRules(false) unlinks past a
// delete rule the target table would otherwise refuse, and
// WithOption("cleanProperty", false) is UnlinkKeepProperty.
func TestUnlinkKeepsCallerOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		assoc := orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		deleted, recordDelete := ormtest.OptionsCatcher()
		tales.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Tale) error { recordDelete(ev); return nil })
		tales.Rules().AddDelete(orm.RuleInvoker[ormtest.Tale]{Name: "keep", ErrorField: "title", Message: "kept",
			Rule: func(context.Context, *ormtest.Tale) (bool, error) { return false, nil }})
		author := func() *ormtest.Penman {
			t.Helper()
			p, err := penmen.Find().Contain("Tales").Where(map[string]any{"Authors.id": 1}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		a := author()
		if ok, err := assoc.Unlink(ctx, a, a.Tales[:1]); err != nil || ok {
			t.Fatalf("Unlink against a delete rule = %v, %v; want false", ok, err)
		}
		a = author()
		if ok, err := assoc.Unlink(ctx, a, a.Tales[:1], orm.CheckRules(false), orm.WithOption("atomic", false)); err != nil || !ok {
			t.Fatalf("Unlink with CheckRules(false) = %v, %v; want true", ok, err)
		}
		ormtest.WantOptions(t, "Unlink delete", *deleted, orm.Options{"atomic": false, "checkRules": false, "_primary": true, "cleanProperty": true})
		if len(a.Tales) != 1 {
			t.Errorf("tales left in the property: %d, want 1", len(a.Tales))
		}

		a = author()
		if ok, err := assoc.Unlink(ctx, a, a.Tales, orm.CheckRules(false), orm.WithOption("cleanProperty", false)); err != nil || !ok {
			t.Fatalf("Unlink keeping the property = %v, %v", ok, err)
		}
		ormtest.WantOptions(t, "Unlink delete", *deleted, orm.Options{"atomic": true, "checkRules": false, "_primary": true, "cleanProperty": false})
		if len(a.Tales) != 1 {
			t.Errorf("cleanProperty false: %d tales in the property, want 1", len(a.Tales))
		}
	})
}

// BelongsToMany.Unlink passes its caller's options to the junction's
// deletes, filling in only the missing defaults: CheckRules(false)
// unlinks past a junction delete rule.
func TestBelongsToManyUnlinkKeepsCallerOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links,
		})
		deleted, recordDelete := ormtest.OptionsCatcher()
		links.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.LkLink) error { recordDelete(ev); return nil })
		links.Rules().AddDelete(orm.RuleInvoker[ormtest.LkLink]{Name: "keep", ErrorField: "tag_id", Message: "kept",
			Rule: func(context.Context, *ormtest.LkLink) (bool, error) { return false, nil }})
		post := func() *ormtest.LkPost {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		p := post()
		if ok, err := assoc.Unlink(ctx, p, p.Tags[:1]); err != nil || ok {
			t.Fatalf("Unlink against a junction delete rule = %v, %v; want false", ok, err)
		}
		p = post()
		if ok, err := assoc.Unlink(ctx, p, p.Tags[:1], orm.CheckRules(false)); err != nil || !ok {
			t.Fatalf("Unlink with CheckRules(false) = %v, %v; want true", ok, err)
		}
		ormtest.WantOptions(t, "Unlink junction delete", *deleted, orm.Options{"atomic": true, "checkRules": false, "_primary": true, "cleanProperty": true})
		if n, err := links.Find().Where(map[string]any{"post_id": 1}).Count(ctx); err != nil || n != 1 {
			t.Errorf("links of post 1 = %d, %v; want 1", n, err)
		}
	})
}

// The hasMany's source table reaches its targets' saves as their
// "_sourceTable" option, not as something every save below the hasMany
// inherits: a rules check that a target's afterSave listener runs for
// another entity (as a save it started would) looks the author up in the
// source table and refuses one that does not exist.
func TestHasManySourceTableIsASaveOption(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		tales.Rules().Add(orm.RuleInvoker[ormtest.Tale]{Name: "author", ErrorField: "author_id", Message: "no such author",
			Rule: tales.Rules().ExistsInRule([]string{"author_id"}, orm.ExistsInConfig{Table: penmen})})
		saved, recordSave := ormtest.OptionsCatcher()
		var orphanPasses *bool
		tales.OnAfterSave(func(ctx context.Context, ev *event.Event, tale *ormtest.Tale, _ bool) error {
			if tale.Title != "trigger" {
				return nil
			}
			recordSave(ev)
			missing := 999
			orphan := &ormtest.Tale{AuthorID: &missing, Title: "orphan"}
			orphan.SetDirty("author_id", true)
			ok, err := tales.Rules().Check(ctx, orphan, orm.RulesCreate, nil)
			orphanPasses = &ok
			return err
		})

		p := &ormtest.Penman{Name: "Jose", Tales: []ormtest.Tale{{Title: "trigger"}}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if source := (*saved)["_sourceTable"]; source != orm.AnyTable(penmen) {
			t.Errorf("_sourceTable option = %v, want the authors table", source)
		}
		if orphanPasses == nil {
			t.Fatal("the listener did not run")
		}
		if *orphanPasses {
			t.Error("listener's rules check of an orphan tale passes, want refused")
		}
	})
}
