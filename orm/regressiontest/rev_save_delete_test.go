package regressiontest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// logAllQueries captures every SQL statement logged on connection name.
func logAllQueries(t *testing.T, name string) func() []string {
	t.Helper()
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	var mu sync.Mutex
	var msgs []string
	conn.SetLogger(slog.New(ormtest.MessageHandler{Mu: &mu, Messages: &msgs}))
	conn.EnableQueryLogging()
	t.Cleanup(func() {
		conn.DisableQueryLogging()
		conn.SetLogger(nil)
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(msgs))
		copy(out, msgs)
		return out
	}
}

// REV-95 #1: unconvertible request values store nil for pointer fields
// and Go zero values for non-pointer fields without adding validation
// errors when no validator rule rejects them (specs/orm.md).
func TestUnconvertibleRequestValueStoresZeroOrNil(t *testing.T) {
	type convItem struct {
		orm.Entity
		ID       int
		Count    int
		OptCount *int
		Flag     bool
		OptFlag  *bool
		Score    float64
		WhenAt   time.Time
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn,
			"count INTEGER, opt_count INTEGER, flag BOOLEAN, opt_flag BOOLEAN, score DOUBLE PRECISION, when_at TIMESTAMP NULL",
			"conv_items")
		tbl := orm.NewTable[convItem](orm.TableConfig{Alias: "ConvItems", Table: "conv_items", Connection: name})

		initCount := 7
		initFlag := true
		e := &convItem{Count: 5, OptCount: &initCount, Flag: true, OptFlag: &initFlag, Score: 2.5, WhenAt: time.Now()}
		err := tbl.PatchEntity(ctx, e, map[string]any{
			"count":     "not-a-number",
			"opt_count": "not-a-number",
			"flag":      "maybe",
			"opt_flag":  "maybe",
			"score":     "NaN",
			"when_at":   "not-a-date",
		})
		if err != nil {
			t.Fatalf("PatchEntity = %v", err)
		}
		if e.HasErrors() {
			t.Errorf("unexpected validation errors: %v", e.Errors())
		}
		if e.Count != 0 || e.OptCount != nil || e.Flag || e.OptFlag != nil || e.Score != 0 || !e.WhenAt.IsZero() {
			t.Errorf("got %+v; want zero/nil values", *e)
		}
	})
}

// REV-95 #2: untagged embedded structs other than orm.Entity are flattened
// as columns; embedded pointers or non-struct anonymous fields are refused.
func TestEmbeddedStructFlattenedOrRefused(t *testing.T) {
	type auditFields struct {
		CreatedBy string
		Version   int
	}
	type embeddedEntity struct {
		orm.Entity
		ID int
		auditFields
		Title string
	}
	type badEmbeddedPtr struct {
		orm.Entity
		ID int
		*auditFields
	}

	// Anonymous pointer-to-struct must panic on NewTable (refused with error).
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected NewTable to refuse embedded pointer struct")
			}
		}()
		orm.NewTable[badEmbeddedPtr](orm.TableConfig{Alias: "Bad", Table: "bad"})
	}()

	// Embedded struct fields are flattened and persisted/read as columns.
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "created_by VARCHAR(50), version INTEGER, title VARCHAR(50)", "emb_items")
		tbl := orm.NewTable[embeddedEntity](orm.TableConfig{Alias: "EmbItems", Table: "emb_items", Connection: name})
		e, err := tbl.NewEntity(ctx, map[string]any{"created_by": "alice", "version": 3, "title": "hello"})
		if err != nil {
			t.Fatalf("NewEntity = %v", err)
		}
		if ok, err := tbl.Save(ctx, e); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		got, err := tbl.Get(ctx, e.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.CreatedBy != "alice" || got.Version != 3 || got.Title != "hello" {
			t.Errorf("got %+v", *got)
		}
	})
}

// REV-95 #3 & REV-112 #6: HasMany.foreignKeyAcceptsNull uses the cached
// schema (no repeated describe queries across replace saves) and treats a
// foreign key column missing from the schema as nullable (TableSchema::isNullable).
func TestHasManyForeignKeyNullableMissingAndCachedSchema(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})

		// First replace save warms the schema cache.
		a, err := penmen.Find().Contain("Tales").Where(map[string]any{"Authors.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		a.Tales = a.Tales[:1]
		a.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, a); err != nil || !ok {
			t.Fatalf("first replace Save = %v, %v", ok, err)
		}

		// Second replace save must not issue any schema describe query.
		lines := logAllQueries(t, name)
		a.Tales = []ormtest.Tale{}
		a.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, a); err != nil || !ok {
			t.Fatalf("second replace Save = %v, %v", ok, err)
		}
		for _, q := range lines() {
			u := strings.ToUpper(q)
			if strings.Contains(u, "PRAGMA") || strings.Contains(u, "INFORMATION_SCHEMA") || strings.Contains(u, "SHOW FULL COLUMNS") || strings.Contains(u, "PG_ATTRIBUTE") {
				t.Errorf("second replace save described schema again: %s", q)
			}
		}

		// Missing FK column in schema counts as nullable (UPDATE to NULL, not DELETE).
		// Load author 3 (larry, who owns tale 2) first, then replace tales' schema
		// with one omitting author_id.
		a3, err := penmen.Find().Contain("Tales").Where(map[string]any{"Authors.id": 3}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		origTaleID := a3.Tales[0].ID
		sWithoutFK := schema.NewTableSchema("tales",
			schema.Column{Name: "id", Type: "integer"},
			schema.Column{Name: "title", Type: "string"},
		)
		if err := tales.SetSchema(sWithoutFK); err != nil {
			t.Fatal(err)
		}
		a3.Tales = []ormtest.Tale{}
		a3.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, a3); err != nil || !ok {
			t.Fatalf("replace Save with missing FK in schema = %v, %v", ok, err)
		}
		// Restore full schema to read back AuthorID cleanly.
		talesCheck := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Tales", Table: "tales", Connection: name})
		stillThere, err := talesCheck.Get(ctx, origTaleID)
		if err != nil {
			t.Fatalf("tale should have been unlinked (NULL FK), not deleted: %v", err)
		}
		if stillThere.AuthorID != nil {
			t.Errorf("AuthorID = %v, want nil", stillThere.AuthorID)
		}
	})
}

// REV-95 #5: HasMany and BelongsToMany saveAssociated see a newly inserted
// source as new and issue no unlink or link-diff queries for it.
func TestNewSourceSaveSkipsUnlinkQueries(t *testing.T) {
	t.Run("HasMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
			orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})

			// Warm schemas first.
			_, _ = penmen.Schema(ctx)
			_, _ = tales.Schema(ctx)

			lines := logAllQueries(t, name)
			fresh := &ormtest.Penman{Name: "BrandNew", Tales: []ormtest.Tale{{Title: "FreshTale"}}}
			fresh.SetDirty("tales", true)
			if ok, err := penmen.Save(ctx, fresh); err != nil || !ok {
				t.Fatalf("Save new HasMany source = %v, %v", ok, err)
			}
			for _, q := range lines() {
				u := strings.ToUpper(q)
				if strings.Contains(u, "UPDATE ") || strings.Contains(u, "DELETE ") {
					t.Errorf("new source HasMany SaveReplace ran unlink query: %s", q)
				}
			}
		})
	})

	t.Run("BelongsToMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			// BelongsToMany SaveReplace for a brand-new source must skip SELECT links / DELETE links.
			posts, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{SaveStrategy: orm.SaveReplace})
			_, _ = posts.Schema(ctx)
			_, _ = tags.Schema(ctx)
			tag1, err := tags.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}

			btmLines := logAllQueries(t, conn.ConfigName())
			newPost := &ormtest.Post{Title: "NewBTMPost", Tags: []ormtest.Tag{*tag1}}
			newPost.SetDirty("tags", true)
			if ok, err := posts.Save(ctx, newPost); err != nil || !ok {
				t.Fatalf("Save new BelongsToMany source = %v, %v", ok, err)
			}
			for _, q := range btmLines() {
				u := strings.ToUpper(strings.NewReplacer(`"`, "", "`", "").Replace(q))
				if strings.Contains(u, "DELETE ") || (strings.Contains(u, "SELECT ") && strings.Contains(u, "FROM POSTS_TAGS")) {
					t.Errorf("new source BelongsToMany SaveReplace ran unlink/links query: %s", q)
				}
			}
		})
	})
}

// REV-95 #6: BelongsToMany replace deletes junction rows through Through's
// Delete so rules and events run and a refusal aborts the save.
func TestBelongsToManyReplaceRunsJunctionDeleteRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links, SaveStrategy: orm.SaveReplace,
		})

		links.Rules().AddDelete(orm.RuleInvoker[ormtest.LkLink]{
			Name: "forbid", ErrorField: "tag_id", Message: "cannot unlink",
			Rule: func(context.Context, *ormtest.LkLink) (bool, error) { return false, nil },
		})

		p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		p.Tags = []ormtest.LkTag{}
		p.SetDirty("tags", true)
		if ok, err := posts.Save(ctx, p); err != nil || ok {
			t.Fatalf("SaveReplace with refusing junction delete rule = %v, %v; want false", ok, err)
		}
		if n, err := links.Find().Where(map[string]any{"post_id": 1}).Count(ctx); err != nil || n != 2 {
			t.Errorf("junction rows after aborted replace = %d, %v; want 2", n, err)
		}
	})
}

// REV-112 #2: Save of a hand-built entity with only its key set when a row
// exists is a no-op returning (true, nil) without running rules/callbacks.
func TestSaveHandBuiltKeyOnlyExistingRowIsNoOp(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		called := 0
		authors.OnBeforeSave(func(context.Context, *event.Event, *ormtest.Author, bool) error {
			called++
			return nil
		})
		authors.Rules().AddUpdate(orm.RuleInvoker[ormtest.Author]{
			Name: "fail", Rule: func(context.Context, *ormtest.Author) (bool, error) { called++; return false, nil },
		})
		e := &ormtest.Author{ID: 1}
		ok, err := authors.Save(ctx, e)
		if err != nil || !ok {
			t.Fatalf("Save = %v, %v; want true, nil", ok, err)
		}
		if called != 0 {
			t.Errorf("rules/callbacks ran %d times, want 0 (declared no-op)", called)
		}
	})
}

// REV-112 #3 & REV-162 #5: stopped Model.beforeDelete evaluates non-bool
// result with PHP's (bool) truthiness (entity/1 -> true; 0/""/nil -> false).
func TestBeforeDeleteStoppedTruthyNonBoolResult(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		var result any
		authors.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Author) error {
			ev.StopPropagation()
			ev.SetResult(result)
			return nil
		})

		a1, _ := authors.Get(ctx, 1)
		for _, truthy := range []any{a1, 1, "yes"} {
			result = truthy
			if ok, err := authors.Delete(ctx, a1); err != nil || !ok {
				t.Errorf("beforeDelete result %#v: Delete = %v, %v; want true", truthy, ok, err)
			}
		}
		for _, falsy := range []any{nil, false, 0, "", "0", []any{}} {
			result = falsy
			if ok, err := authors.Delete(ctx, a1); err != nil || ok {
				t.Errorf("beforeDelete result %#v: Delete = %v, %v; want false", falsy, ok, err)
			}
		}
		// Stopped beforeDelete never ran DELETE, so row 1 still exists.
		if exists, err := authors.Exists(ctx, map[string]any{"id": 1}); err != nil || !exists {
			t.Errorf("row 1 should still exist: exists=%v err=%v", exists, err)
		}
	})
}

// REV-112 #5: BelongsToMany junction writes use the junction's (Through's
// or source's) connection, not the target's (verified with two connections).
func TestBelongsToManyJunctionWritesUseJunctionConnection(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		// Create two independent connections with distinct names.
		srcName := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50)", "posts")
		srcC, _ := datasource.Get(srcName)
		srcConn := srcC.(*database.Connection)
		if _, err := srcConn.Execute(ctx, "CREATE TABLE posts_tags (post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (post_id, tag_id))"); err != nil {
			t.Fatal(err)
		}

		// Target lives on a separate connection name (no posts_tags table on it!).
		tgtName := fmt.Sprintf("rev112_tgt_%s_%p", kind, t)
		tgtCfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(tgtName, tgtCfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(tgtName) })
		tgtC, err := datasource.Get(tgtName)
		if err != nil {
			t.Fatal(err)
		}
		tgtConn := tgtC.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := tgtConn.Execute(ctx, "CREATE TABLE ext_tags (id "+pk+", name VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}

		posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: srcName})
		tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags", Table: "ext_tags", Connection: tgtName})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			JoinTable: "posts_tags", ForeignKey: "post_id", TargetForeignKey: "tag_id",
		})

		p := &ormtest.Post{Title: "CrossConn"}
		if ok, err := posts.Save(ctx, p); err != nil || !ok {
			t.Fatal(ok, err)
		}
		tg := &ormtest.Tag{Name: "Remote"}
		if ok, err := tags.Save(ctx, tg); err != nil || !ok {
			t.Fatal(ok, err)
		}

		onSrc, onTgt := logAllQueries(t, srcName), logAllQueries(t, tgtName)
		if ok, err := assoc.Link(ctx, p, []ormtest.Tag{*tg}); err != nil || !ok {
			t.Fatalf("Link across connections = %v, %v", ok, err)
		}
		wroteOnSrc := false
		for _, q := range onSrc() {
			if strings.Contains(strings.ToUpper(q), "INSERT") && strings.Contains(strings.ToLower(q), "posts_tags") {
				wroteOnSrc = true
			}
		}
		if !wroteOnSrc {
			t.Errorf("expected junction INSERT on source connection, got %v", onSrc())
		}
		for _, q := range onTgt() {
			if strings.Contains(strings.ToLower(q), "posts_tags") {
				t.Errorf("junction write leaked onto target connection: %s", q)
			}
		}
	})
}

// REV-112 #7: marshalJoinData matches the junction property case-insensitively.
func TestMarshalJoinDataCaseInsensitiveJunctionProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f := ormtest.SeedJoinData(t, kind, dsn)
		// Load existing post with its tags, then patch with different case "_JOINDATA" in Associated.
		p, err := f.Posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = f.Posts.PatchEntity(ctx, p, map[string]any{
			"tags": []any{
				map[string]any{
					"id":        1,
					"name":      "tag1",
					"_joinData": map[string]any{"foo": "updated-case"},
				},
			},
		}, orm.Associated("Tags._JOINDATA"))
		if err != nil {
			t.Fatalf("PatchEntity = %v", err)
		}
		if len(p.Tags) != 1 || p.Tags[0].JoinData == nil || p.Tags[0].JoinData.Foo != "updated-case" {
			t.Fatalf("JoinData = %+v, want Foo=updated-case", p.Tags)
		}
	})
}

// REV-112 #8: entity copies in marshalRows/mergeMany results and cloneMany
// do not share the embedded Entity's dirty/error maps.
func TestEntityCopiesDoNotShareEntityMaps(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})

		// Two rows referencing the same tag ID in marshalRows must not share Entity maps.
		e, err := posts.NewEntity(ctx, map[string]any{
			"title": "DupTags",
			"tags": []any{
				map[string]any{"id": 1, "name": "one"},
				map[string]any{"id": 1, "name": "two"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(e.Tags) != 2 {
			t.Fatalf("expected 2 tags, got %d", len(e.Tags))
		}
		e.Tags[0].SetDirty("name", false)
		if !e.Tags[1].IsDirty("name") {
			t.Error("mutating Tags[0] dirty state mutated Tags[1] (shared Entity map)")
		}

		// Eager-loaded cloneMany copies shared across two sources must not share Entity maps.
		all, err := posts.Find().Contain("Tags").OrderByAsc("Posts.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) < 2 || len(all[0].Tags) == 0 || len(all[1].Tags) == 0 {
			t.Fatalf("unexpected fixture: %+v", all)
		}
		all[0].Tags[0].SetDirty("name", true)
		if all[1].Tags[0].IsDirty("name") {
			t.Error("mutating post[0].Tags[0] dirty state mutated post[1].Tags[0] (shared Entity map)")
		}
	})
}

// REV-151 #2 & REV-162 #8: HasMany.persist (Link/Replace) and
// BelongsToMany.Link/ReplaceLinks restore the save journal on panic.
func TestLinkAndPersistRollbackJournalOnPanic(t *testing.T) {
	t.Run("HasMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
			hm := orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
			tales.OnBeforeSave(func(context.Context, *event.Event, *ormtest.Tale, bool) error {
				panic("boom-hm")
			})
			a, err := penmen.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			func() {
				defer func() {
					if r := recover(); r != "boom-hm" {
						t.Fatalf("recover = %v, want boom-hm", r)
					}
				}()
				_, _ = hm.Link(ctx, a, []ormtest.Tale{{Title: "Panics"}})
			}()
			if len(a.Tales) != 1 || a.Tales[0].AuthorID != nil {
				t.Errorf("after HasMany.Link panic, target kept changed FK: %+v", a.Tales)
			}
		})
	})

	t.Run("BelongsToMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			// BelongsToMany.Link with Through restores junction entity on panic.
			_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
			name := conn.ConfigName()
			links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
			posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
			tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
			btm := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
				ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links,
			})
			links.OnBeforeSave(func(context.Context, *event.Event, *ormtest.LkLink, bool) error {
				panic("boom-btm")
			})
			p, _ := posts.Get(ctx, 2)
			tg, _ := tags.Get(ctx, 2)
			jd := &ormtest.LkLink{}
			tg.JoinData = jd
			func() {
				defer func() {
					if r := recover(); r != "boom-btm" {
						t.Fatalf("recover = %v, want boom-btm", r)
					}
				}()
				_, _ = btm.Link(ctx, p, []ormtest.LkTag{*tg})
			}()
			if jd.PostID != 0 || jd.TagID != 0 {
				t.Errorf("after BelongsToMany.Link panic, junction entity kept keys: %+v", *jd)
			}
		})
	})
}

// REV-159 #1: Save and Delete share one reserved-key rule: WithOption
// cannot override "atomic", "checkRules" or "_primary".
func TestSaveAndDeleteIgnoreReservedKeysInWithOption(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		var saveOpts, delOpts orm.Options
		authors.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *ormtest.Author, _ bool) error {
			saveOpts = orm.OptionsOf(ev)
			return nil
		})
		authors.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *ormtest.Author) error {
			delOpts = orm.OptionsOf(ev)
			return nil
		})

		a := &ormtest.Author{Name: "Reserved"}
		if ok, err := authors.Save(ctx, a,
			orm.WithOption("atomic", false),
			orm.WithOption("checkRules", false),
			orm.WithOption("_primary", false),
			orm.WithOption("custom", "ok"),
		); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if saveOpts["atomic"] != true || saveOpts["checkRules"] != true || saveOpts["_primary"] != true || saveOpts["custom"] != "ok" {
			t.Errorf("Save options = %#v", saveOpts)
		}

		if ok, err := authors.Delete(ctx, a,
			orm.WithOption("atomic", false),
			orm.WithOption("checkRules", false),
			orm.WithOption("_primary", false),
			orm.WithOption("custom", "ok"),
		); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if delOpts["atomic"] != true || delOpts["checkRules"] != true || delOpts["_primary"] != true || delOpts["custom"] != "ok" {
			t.Errorf("Delete options = %#v", delOpts)
		}
	})
}

// REV-162 #2: nil entities consistently return an error across Save,
// Delete, SaveMany and DeleteMany (never panic or silently return false).
func TestNilEntityErrorAcrossSaveDeleteMany(t *testing.T) {
	authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Table: "authors"})
	ctx := context.Background()

	if ok, err := authors.Save(ctx, nil); ok || err == nil {
		t.Errorf("Save(nil) = %v, %v; want false, error", ok, err)
	}
	if ok, err := authors.Delete(ctx, nil); ok || err == nil {
		t.Errorf("Delete(nil) = %v, %v; want false, error", ok, err)
	}
	if ok, err := authors.SaveMany(ctx, []*ormtest.Author{nil}); ok || err == nil {
		t.Errorf("SaveMany([nil]) = %v, %v; want false, error", ok, err)
	}
	if ok, err := authors.DeleteMany(ctx, []*ormtest.Author{nil}); ok || err == nil {
		t.Errorf("DeleteMany([nil]) = %v, %v; want false, error", ok, err)
	}
}

// REV-162 #3: SaveMany's afterSaveCommit receives the isNew decided by
// saveIsNew (including checkExisting), so a hand-built entity with an
// unused key reports isNew=true.
func TestSaveManyAfterSaveCommitIsNewMatchesCheckExisting(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		var commitNew []bool
		authors.OnAfterSaveCommit(func(_ context.Context, _ *event.Event, _ *ormtest.Author, isNew bool) error {
			commitNew = append(commitNew, isNew)
			return nil
		})
		entities := []*ormtest.Author{
			{ID: 777, Name: "HandBuiltUnusedKey"},
			{ID: 1, Name: "UpdatedExisting"},
		}
		if ok, err := authors.SaveMany(ctx, entities); err != nil || !ok {
			t.Fatalf("SaveMany = %v, %v", ok, err)
		}
		if len(commitNew) != 2 || !commitNew[0] || commitNew[1] {
			t.Errorf("afterSaveCommit isNew = %v; want [true, false]", commitNew)
		}
	})
}

// REV-162 #4: ValidateUnique rejects a non-scalar value in any field
// before a nil field lets the rule pass (Table.php:3329-3333).
func TestValidateUniqueRejectsNonScalarBeforeNilPasses(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.CreateTable(t, kind, dsn, "email VARCHAR(50) NULL, tenant VARCHAR(50) NULL, region VARCHAR(50) NULL", "vu_users")
		type vuUser struct {
			orm.Entity
			ID     int
			Email  *string
			Tenant *string
			Region *string
		}
		users := orm.NewTable[vuUser](orm.TableConfig{Alias: "VuUsers", Table: "vu_users", Connection: name})
		v := validation.NewValidator()
		v.Add("email", "unique", validation.Rule{
			Func:    users.ValidateUnique([]string{"tenant", "region"}, orm.IsUniqueConfig{}),
			Message: "not unique",
		})

		// First scope field is nil, second scope field is non-scalar ([]any) -> must FAIL, not pass on nil!
		errs := v.Validate(map[string]any{
			"email":  "a@example.com",
			"tenant": nil,
			"region": []any{"bad"},
		}, true)
		if len(errs["email"]) == 0 {
			t.Errorf("expected validation error on email when later scope field is non-scalar, got errors=%v", errs)
		}

		// Direct rule call: primary field is nil, scope field is non-scalar -> must FAIL.
		rule := users.ValidateUnique([]string{"tenant"}, orm.IsUniqueConfig{})
		ok, _ := rule(nil, &validation.Context{
			Field: "email",
			Data:  map[string]any{"email": nil, "tenant": []any{"bad"}},
		})
		if ok {
			t.Error("ValidateUnique returned true when primary field is nil and scope field is non-scalar")
		}
	})
}

// REV-162 #6: errors from afterSaveCommit / afterDeleteCommit listeners
// are wrapped in *AfterCommitError so callers can distinguish them from
// failed writes with errors.As.
func TestAfterCommitErrorDistinguishableWithErrorsAs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		sentinel := errors.New("post-commit hook failed")

		authors.OnAfterSaveCommit(func(context.Context, *event.Event, *ormtest.Author, bool) error {
			return sentinel
		})
		authors.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Author) error {
			return sentinel
		})

		a := &ormtest.Author{Name: "Committed"}
		ok, err := authors.Save(ctx, a)
		var ace *orm.AfterCommitError
		if !ok || !errors.As(err, &ace) || !errors.Is(err, sentinel) || ace.Event != orm.EventAfterSaveCommit {
			t.Errorf("Save afterCommit = %v, %v (ace=%+v)", ok, err, ace)
		}

		ok, err = authors.SaveMany(ctx, []*ormtest.Author{{Name: "Committed2"}})
		ace = nil
		if !ok || !errors.As(err, &ace) || !errors.Is(err, sentinel) {
			t.Errorf("SaveMany afterCommit = %v, %v", ok, err)
		}

		found, err := authors.FindOrCreate(ctx, map[string]any{"name": "CommittedNew"}, nil)
		ace = nil
		if found == nil || !errors.As(err, &ace) || !errors.Is(err, sentinel) {
			t.Errorf("FindOrCreate afterCommit = %v, %v", found, err)
		}

		ok, err = authors.Delete(ctx, a)
		ace = nil
		if !ok || !errors.As(err, &ace) || !errors.Is(err, sentinel) || ace.Event != orm.EventAfterDeleteCommit {
			t.Errorf("Delete afterCommit = %v, %v (ace=%+v)", ok, err, ace)
		}

		a2, _ := authors.Get(ctx, 1)
		ok, err = authors.DeleteMany(ctx, []*ormtest.Author{a2})
		ace = nil
		if !ok || !errors.As(err, &ace) || !errors.Is(err, sentinel) {
			t.Errorf("DeleteMany afterCommit = %v, %v", ok, err)
		}
	})
}

// REV-162 #7: Unlink honours Atomic(false) / WithOption("atomic", false)
// for its own transaction (does not roll back earlier deletes when a
// later delete fails).
func TestUnlinkHonoursAtomicOption(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		hm := orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})

		a, err := penmen.Find().Contain("Tales").Where(map[string]any{"Authors.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Tales) < 2 {
			t.Fatalf("expected >= 2 tales for author 1, got %d", len(a.Tales))
		}
		// Refuse deleting the second tale; with Atomic(false), the first delete stays committed!
		secondID := a.Tales[1].ID
		tales.OnBeforeDelete(func(_ context.Context, ev *event.Event, tale *ormtest.Tale) error {
			if tale.ID == secondID {
				ev.StopPropagation()
				ev.SetResult(false)
			}
			return nil
		})
		if ok, err := hm.Unlink(ctx, a, a.Tales, orm.Atomic(false)); err != nil || ok {
			t.Fatalf("non-atomic Unlink = %v, %v; want false, nil", ok, err)
		}
		if exists, err := tales.Exists(ctx, map[string]any{"id": a.Tales[0].ID}); err != nil || exists {
			t.Errorf("first tale should have stayed deleted under Atomic(false): exists=%v err=%v", exists, err)
		}
		if exists, err := tales.Exists(ctx, map[string]any{"id": secondID}); err != nil || !exists {
			t.Errorf("second tale should remain: exists=%v err=%v", exists, err)
		}
	})
}
