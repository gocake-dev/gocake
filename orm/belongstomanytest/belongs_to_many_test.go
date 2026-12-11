package belongstomanytest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// getPost reads post id with its tags.
func getPost(t *testing.T, posts *orm.Table[ormtest.Post], id int) *ormtest.Post {
	t.Helper()
	p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Ports: ORM/Association/BelongsToManyTest::testJunctionWithDefaultTableName, ORM/Association/BelongsToManyTest::testPropertyOption, ORM/Association/BelongsToManyTest::testSaveStrategyInvalid
// The junction table defaults to the sorted table names and its alias is
// the camelized table; the property defaults to the underscored name and
// can be set; an unknown save strategy is a set-up mistake.
func TestBelongsToManyConfig(t *testing.T) {
	posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags"})
	a := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	if a.JunctionTable() != "posts_tags" || a.JunctionAlias() != "PostsTags" || a.Property() != "tags" || !posts.HasAssociation("Tags") {
		t.Errorf("junction %s (%s), property %s", a.JunctionTable(), a.JunctionAlias(), a.Property())
	}

	other := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"})
	b := orm.AddBelongsToMany(other, "Labels", tags, orm.BelongsToManyConfig{Property: "tags", JoinTable: "tags_articles", ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	if b.JunctionTable() != "tags_articles" || b.JunctionAlias() != "TagsArticles" || b.Property() != "tags" {
		t.Errorf("junction %s (%s), property %s", b.JunctionTable(), b.JunctionAlias(), b.Property())
	}

	for name, config := range map[string]orm.BelongsToManyConfig{
		"strategy":    {SaveStrategy: "depsert", ForeignKey: "a", TargetForeignKey: "b"},
		"no property": {Property: "thing_placeholder", ForeignKey: "a", TargetForeignKey: "b"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			orm.AddBelongsToMany(orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"}), "Tags", tags, config)
		}()
	}
}

// Containing a belongsToMany association loads each entity's linked rows
// through the junction table; an entity without links gets an empty list,
// and an unknown association is an error.
func TestBelongsToManyContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		all, err := posts.Find().Contain("Tags").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][]int{"First Post": {1, 2}, "Second Post": {1, 3}, "Third Post": nil}
		if len(all) != 3 {
			t.Fatalf("posts = %+v", all)
		}
		for _, p := range all {
			if got := ormtest.TagIDs(p.Tags); !slices.Equal(got, want[p.Title]) || p.Tags == nil {
				t.Errorf("%s: tags %v, want %v", p.Title, got, want[p.Title])
			}
		}
		if all[0].Tags[0].Name == "" {
			t.Errorf("tag not hydrated: %+v", all[0].Tags)
		}
		if _, err := posts.Find().Contain("Comments").All(ctx); !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Errorf("unknown association: %v", err)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinkSuccess
// Saving with the replace strategy keeps the existing link, links an
// existing tag, creates and links a new tag, and unlinks the tag that is
// gone without deleting it.
func TestBelongsToManyReplaceLinks(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post := getPost(t, posts, 1)
		existing := post.Tags[slices.IndexFunc(post.Tags, func(tag ormtest.Tag) bool { return tag.ID == 1 })]
		post.Tags = []ormtest.Tag{existing, {ID: 3}, {Name: "net new"}}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if post.IsDirty("tags") {
			t.Error("the property should be clean")
		}
		fresh := getPost(t, posts, 1)
		if len(fresh.Tags) != 3 || !slices.Contains(ormtest.TagIDs(fresh.Tags), 3) || slices.Contains(ormtest.TagIDs(fresh.Tags), 2) {
			t.Errorf("tags in the database: %+v", fresh.Tags)
		}
		if ok, err := tags.Exists(ctx, map[string]any{"id": 2}); err != nil || !ok {
			t.Errorf("the unlinked tag should still exist: %v, %v", ok, err)
		}
		if ok, err := tags.Exists(ctx, map[string]any{"name": "net new"}); err != nil || !ok {
			t.Errorf("the new tag should be saved: %v, %v", ok, err)
		}
	})
}

// A target that is already linked and was changed is saved with the
// source under the replace strategy, as CakePHP saves every contained
// target (they carry _joinData); skipping it would silently drop the edit
// while Save reports success.
func TestBelongsToManyReplaceSavesChangedLinkedTarget(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post := getPost(t, posts, 1)
		i := slices.IndexFunc(post.Tags, func(tag ormtest.Tag) bool { return tag.ID == 2 })
		post.Tags[i].Name = "renamed"
		post.Tags[i].SetDirty("name", true)
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		tag, err := tags.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if tag.Name != "renamed" {
			t.Errorf("tag 2 is %q, want the change saved", tag.Name)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{1, 2}) {
			t.Errorf("linked tags %v, want 1 and 2 unchanged", got)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinksUpdateToEmptySet, ORM/Association/BelongsToManyTest::testSaveAssociatedEmptySetUpdateSuccess, ORM/Association/BelongsToManyTest::testSaveAssociatedEmptySetSuccess
// An empty set removes every link of a stored entity; a new entity with
// an empty set saves no links; a property that is not dirty is not
// saved at all.
func TestBelongsToManyEmptySet(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()

		post := getPost(t, posts, 2)
		post.Tags = nil
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := getPost(t, posts, 2).Tags; len(got) != 2 {
			t.Errorf("a clean property is not saved, got %+v", got)
		}

		post = getPost(t, posts, 1)
		post.Tags = []ormtest.Tag{}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := getPost(t, posts, 1).Tags; len(got) != 0 || got == nil {
			t.Errorf("tags after an empty set: %#v", got)
		}

		fresh := ormtest.MustNewEntity(t, posts, map[string]any{"title": "New Post"})
		fresh.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, fresh); err != nil || !saved || fresh.ID == 0 {
			t.Fatal(saved, err, fresh.ID)
		}
		if got := getPost(t, posts, fresh.ID).Tags; len(got) != 0 {
			t.Errorf("tags of the new post: %+v", got)
		}
	})
}

// The append strategy adds links and keeps the existing ones, and never
// links the same pair twice.
func TestBelongsToManyAppend(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{SaveStrategy: orm.SaveAppend})
		ctx := context.Background()
		post := getPost(t, posts, 1)
		post.Tags = []ormtest.Tag{{ID: 1}, {ID: 3}}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{1, 2, 3}) {
			t.Errorf("tags = %v, want [1 2 3]", got)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testSaveAssociatedWithReplaceReturnFalse
// When an associated entity cannot be saved, the whole save returns false
// and is rolled back: the new source row is gone and its key is zero.
func TestBelongsToManySaveFailureRollsBack(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		rules := tags.Rules()
		rules.Add(rules.IsUnique([]string{"name"}, ""))
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Doomed Post"})
		post.Tags = []ormtest.Tag{{Name: "tag1"}}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || saved {
			t.Fatalf("saved = %v, %v; want false", saved, err)
		}
		if post.ID != 0 {
			t.Errorf("the key of the unsaved post is %d", post.ID)
		}
		if ok, err := posts.Exists(ctx, map[string]any{"title": "Doomed Post"}); err != nil || ok {
			t.Errorf("the post row should be rolled back: %v, %v", ok, err)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testCascadeDelete, ORM/Association/BelongsToManyTest::testCascadeDeleteDependent, ORM/TableTest::testDeleteBelongsToMany
// Deleting an entity deletes its junction rows (a belongsToMany is
// dependent by default) but not the tags; KeepJunctionRows leaves them.
func TestBelongsToManyCascadeDelete(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(map[bool]string{false: "dependent", true: "keep"}[keep], func(t *testing.T) { cascadeDelete(t, keep) })
	}
}

// cascadeDelete deletes post 1 and counts its junction rows.
func cascadeDelete(t *testing.T, keep bool) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{KeepJunctionRows: keep})
		ctx := context.Background()
		if deleted, err := posts.Delete(ctx, getPost(t, posts, 1)); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		rows, err := conn.SelectQuery().Select("tag_id").From("posts_tags").Where(map[string]any{"post_id": 1}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n, want := len(rows), map[bool]int{false: 0, true: 2}[keep]; n != want {
			t.Errorf("keep %v: %d junction rows, want %d", keep, n, want)
		}
		if ok, err := tags.Exists(ctx, map[string]any{"id": 1}); err != nil || !ok {
			t.Errorf("tags are not deleted: %v, %v", ok, err)
		}
	})
}

// A virtual field is set from request data and read by ColumnValue, but is
// neither selected nor stored; association properties are not columns.
func TestVirtualField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Virtual", "tag_names": "a, b", "tags": "ignored"})
		if post.TagNames != "a, b" || !post.IsDirty("tag_names") || post.Tags != nil {
			t.Fatalf("entity = %+v", post)
		}
		if v, ok := orm.ColumnValue(post, "tag_names"); !ok || v != "a, b" {
			t.Errorf("ColumnValue = %v, %v", v, ok)
		}
		if orm.HasColumn(post, "tags") {
			t.Error("an association property is not a column")
		}
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		read := getPost(t, posts, post.ID)
		if read.TagNames != "" || read.Title != "Virtual" {
			t.Errorf("read back %+v", read)
		}
	})
}

// postTitles returns the sorted titles of posts.
func postTitles(posts []ormtest.Post) []string {
	var out []string
	for _, p := range posts {
		out = append(out, p.Title)
	}
	slices.Sort(out)
	return out
}

// InnerJoinWith filters by the associated rows through the junction table;
// an entity matching several rows is found once per row unless the query
// is Distinct. LeftJoinWith also finds the entities without links.
func TestBelongsToManyJoinWith(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		any2 := map[string]any{"Tags.name IN": []string{"tag1", "tag2"}}
		rows, err := posts.Find().InnerJoinWith("Tags").Where(any2).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := postTitles(rows); !slices.Equal(got, []string{"First Post", "First Post", "Second Post"}) {
			t.Errorf("joined = %v", got)
		}
		rows, err = posts.Find().InnerJoinWith("Tags").Where(any2).Distinct().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := postTitles(rows); !slices.Equal(got, []string{"First Post", "Second Post"}) {
			t.Errorf("distinct = %v", got)
		}
		// The paginator counts the same query: a join counts each match, a
		// distinct join each entity, or the page count of a filtered index
		// is wrong.
		for distinct, want := range map[bool]int{false: 3, true: 2} {
			q := posts.Find().InnerJoinWith("Tags").Where(any2)
			if distinct {
				q = q.Distinct()
			}
			if n, err := q.Count(ctx); err != nil || n != want {
				t.Errorf("Count (distinct %v) = %d, %v; want %d", distinct, n, err, want)
			}
		}
		rows, err = posts.Find().LeftJoinWith("Tags").Where(map[string]any{"Tags.name IS": nil}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := postTitles(rows); !slices.Equal(got, []string{"Third Post"}) {
			t.Errorf("without tags = %v", got)
		}
		if _, err := posts.Find().InnerJoinWith("Comments").All(ctx); !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Errorf("unknown association: %v", err)
		}
	})
}

// A delete that finds no row returns false and rolls back its cascades:
// the junction rows of an id with no post (left by another writer, or a
// stale entity) must not vanish because a delete of nothing ran.
func TestDeleteOfNoRowKeepsCascades(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		if _, err := conn.Execute(ctx, "INSERT INTO posts_tags (post_id, tag_id) VALUES (99, 1), (99, 2)"); err != nil {
			t.Fatal(err)
		}
		if deleted, err := posts.Delete(ctx, &ormtest.Post{ID: 99}); err != nil || deleted {
			t.Fatalf("Delete of a missing row = %v, %v", deleted, err)
		}
		n, err := conn.SelectQuery().From("posts_tags").Where(map[string]any{"post_id": 99}).Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Errorf("%d junction rows of the missing post survive, want 2", n)
		}
	})
}

// A Save or Delete that returns false inside the application's own
// transaction makes that transaction fail instead of committing the rest
// of its work (Connection::transactional's nested rollback).
func TestFailedNestedSaveRollsBackOuterTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		posts.Rules().AddCreate(orm.RuleInvoker[ormtest.Post]{Name: "never", Rule: func(context.Context, *ormtest.Post) (bool, error) { return false, nil }})
		ctx := context.Background()
		for _, step := range []struct {
			name string
			fail func(ctx context.Context) (bool, error)
		}{
			{"delete", func(ctx context.Context) (bool, error) { return posts.Delete(ctx, &ormtest.Post{ID: 99}) }},
			{"save", func(ctx context.Context) (bool, error) {
				return posts.Save(ctx, &ormtest.Post{Title: "refused by a rule"})
			}},
		} {
			err := conn.Transactional(ctx, func(ctx context.Context) error {
				if ok, err := tags.Save(ctx, &ormtest.Tag{Name: "orphan-" + step.name}); err != nil || !ok {
					t.Fatalf("%s: tag save = %v, %v", step.name, ok, err)
				}
				ok, err := step.fail(ctx)
				if err != nil || ok {
					t.Fatalf("%s = %v, %v, want false", step.name, ok, err)
				}
				return nil // the application ignores the false
			})
			if !errors.Is(err, database.ErrNestedTransactionRollback) {
				t.Errorf("%s: outer err = %v, want ErrNestedTransactionRollback", step.name, err)
			}
			if ok, err := tags.Exists(ctx, map[string]any{"name": "orphan-" + step.name}); err != nil || ok {
				t.Errorf("%s: the tag saved before the failure was committed (%v, %v)", step.name, ok, err)
			}
		}
	})
}
