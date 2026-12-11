package belongstomanytest

import (
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// patchPost is PatchEntity on posts that fails the test on an error.
func patchPost(t *testing.T, posts *orm.Table[ormtest.JdPost], e *ormtest.JdPost, data map[string]any, opts ...orm.MarshalOption) {
	t.Helper()
	if err := posts.PatchEntity(t.Context(), e, data, opts...); err != nil {
		t.Fatal(err)
	}
}

// containedPost reads post id with its tags.
func containedPost(t *testing.T, posts *orm.Table[ormtest.JdPost], id int) *ormtest.JdPost {
	t.Helper()
	p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// tagRow is a row of tags data with junction data.
func tagRow(fields map[string]any, joinData any) map[string]any {
	fields["_joinData"] = joinData
	return fields
}

// Ports: ORM/MarshallerTest::testOneBelongsToManyJoinData, ORM/MarshallerTest::testOneBelongsToManyWithMixedJoinData, ORM/MarshallerTest::testBelongsToManyWithMixedJoinDataOutOfOrder
// A form linking tags can say something about each link (whether it is
// active): the _joinData of each row becomes a junction entity on the
// target it was given with, for new and stored targets alike, whatever
// the order of the rows.
func TestJoinDataOne(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		post := ormtest.NewPost(t, db.Posts, map[string]any{
			"title": "My title", "body": "My content",
			"tags": []any{
				tagRow(map[string]any{"name": "news"}, map[string]any{"active": 1}),
				tagRow(map[string]any{"name": "cakephp"}, map[string]any{"active": 0}),
			},
		}, orm.Associated("Tags"))
		if len(post.Tags) != 2 || post.Tags[0].Name != "news" {
			t.Fatalf("tags %+v", post.Tags)
		}
		for i, want := range []int{1, 0} {
			j := post.Tags[i].JoinData
			if j == nil || j.Active != want || !post.Tags[i].IsDirty("_joinData") || !j.IsDirty("active") {
				t.Errorf("tag %d: _joinData %+v, want an entity with active %d, dirty", i, j, want)
			}
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{
			"title": "My title",
			"tags": []any{
				tagRow(map[string]any{"id": 1}, map[string]any{"active": 0}),
				tagRow(map[string]any{"name": "tag5"}, map[string]any{"active": 1}),
			},
		}, orm.Associated("Tags._joinData"))
		if len(post.Tags) != 2 || post.Tags[0].ID != 1 || post.Tags[0].Name != "tag1" || post.Tags[1].Name != "tag5" {
			t.Fatalf("mixed tags %+v", post.Tags)
		}
		if j0, j1 := post.Tags[0].JoinData, post.Tags[1].JoinData; j0 == nil || j0.Active != 0 || j1 == nil || j1.Active != 1 {
			t.Errorf("mixed _joinData %+v %+v, want active 0 and 1", j0, j1)
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{
			"title": "My title",
			"tags": []any{
				tagRow(map[string]any{"name": "tag5"}, map[string]any{"active": 1}),
				tagRow(map[string]any{"id": 1}, map[string]any{"active": 0}),
				tagRow(map[string]any{"name": "tag3"}, map[string]any{"active": 1}),
			},
		}, orm.Associated("Tags._joinData"))
		if len(post.Tags) != 3 || post.Tags[0].Name != "tag5" || post.Tags[1].ID != 1 || post.Tags[2].Name != "tag3" {
			t.Fatalf("out of order tags %+v", post.Tags)
		}
		for i, want := range []int{1, 0, 1} {
			if j := post.Tags[i].JoinData; j == nil || j.Active != want {
				t.Errorf("out of order tag %d: _joinData %+v, want active %d", i, j, want)
			}
		}
	})
}

// Ports: ORM/MarshallerTest::testOneBelongsToManyJoinDataAssociated, ORM/MarshallerTest::testOneBelongsToManyJoinDataAssociatedWithIds, ORM/MarshallerTest::testJoinDataWhiteList
// The junction row has associations and options of its own, named under
// the junction property ("Tags._joinData.Users"), which may have another
// name; Fields under it limits what the junction row takes from a request.
func TestJoinDataAssociated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		rows := []any{
			tagRow(map[string]any{"name": "news"}, map[string]any{"active": 1, "crazy": "data", "user": map[string]any{"username": "Bill"}}),
			tagRow(map[string]any{"name": "cakephp"}, map[string]any{"active": 0, "crazy": "stuff", "user": map[string]any{"username": "Mark"}}),
		}
		post := ormtest.NewPost(t, db.Posts, map[string]any{"title": "My title", "tags": rows}, orm.Associated("Tags._joinData.Users"))
		for i, want := range []string{"Bill", "Mark"} {
			if j := post.Tags[i].JoinData; j == nil || j.User == nil || j.User.Username != want {
				t.Errorf("tag %d: _joinData %+v, want the user %s", i, j, want)
			}
		}

		krows := []any{
			map[string]any{"name": "news", "junction": map[string]any{"active": 1, "user": map[string]any{"username": "Bill"}}},
			map[string]any{"name": "cakephp", "junction": map[string]any{"active": 0, "user": map[string]any{"username": "Mark"}}},
		}
		kpost, err := db.Kposts.NewEntity(t.Context(), map[string]any{"title": "My title", "tags": krows}, orm.Associated("Tags.junction.Users"))
		if err != nil {
			t.Fatal(err)
		}
		if j := kpost.Tags[0].Junction; j == nil || j.User == nil || j.User.Username != "Bill" {
			t.Errorf("junction %+v, want the user Bill", j)
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{
			"title": "My title",
			"tags": map[string]any{
				"3": tagRow(map[string]any{"id": 1}, map[string]any{"active": 1, "user": map[string]any{"username": "MyLux"}}),
				"5": tagRow(map[string]any{"id": 2}, map[string]any{"active": 0, "user": map[string]any{"username": "IronFall"}}),
			},
		}, orm.Associated("Tags._joinData.Users"))
		if len(post.Tags) != 2 || post.Tags[0].Name != "tag1" || post.Tags[1].Name != "tag2" || len(post.Tags[0].Dirty()) != 1 {
			t.Fatalf("tags %+v, want the stored tag1 and tag2 with only _joinData changed", post.Tags)
		}
		for i, want := range []string{"MyLux", "IronFall"} {
			if j := post.Tags[i].JoinData; j == nil || j.User == nil || j.User.Username != want {
				t.Errorf("stored tag %d: _joinData %+v, want the user %s", i, j, want)
			}
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{"title": "My title", "tags": rows},
			orm.AssociatedWith("Tags._joinData", orm.Fields("active", "user")), orm.Associated("Tags._joinData.Users"))
		for i, want := range []string{"Bill", "Mark"} {
			j := post.Tags[i].JoinData
			if j == nil || j.User == nil || j.User.Username != want || j.Crazy != nil {
				t.Errorf("white list, tag %d: _joinData %+v, want the user %s and no crazy", i, j, want)
			}
		}
	})
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyJoinData, ORM/MarshallerTest::testMergeJoinDataAssociations, ORM/MarshallerTest::testMergeJoinDataWithFields, ORM/MarshallerTest::testBelongsToManyAddingNewExisting
// Editing the links of an entity keeps each target's junction row and
// merges the new junction data into it (its associations too), so that a
// form sending one field of the link does not lose the others; a new
// target gets a new junction row, and Fields under the junction property
// applies to both.
func TestJoinDataMerge(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		initial := map[string]any{
			"title": "My title", "body": "My content",
			"tags": []any{
				tagRow(map[string]any{"id": 1, "name": "news"}, map[string]any{"active": 0}),
				tagRow(map[string]any{"id": 2, "name": "cakephp"}, map[string]any{"active": 0}),
			},
		}
		post := ormtest.NewPost(t, db.Posts, initial, orm.Associated("Tags._joinData"))
		first := post.Tags[0].JoinData
		patchPost(t, db.Posts, post, map[string]any{
			"title": "Haz data",
			"tags": []any{
				tagRow(map[string]any{"id": 1, "name": "Cake"}, map[string]any{"foo": "bar"}),
				tagRow(map[string]any{"name": "new tag"}, map[string]any{"active": 1, "foo": "baz"}),
			},
		}, orm.Associated("Tags._joinData"))
		if post.Title != "Haz data" || post.Body != "My content" || !post.IsDirty("tags") || len(post.Tags) != 2 {
			t.Fatalf("post %+v", post)
		}
		if j := post.Tags[0].JoinData; j != first || j.Active != 0 || j.Foo != "bar" || !post.Tags[0].IsDirty("_joinData") {
			t.Errorf("tag 1 _joinData %+v, want the same entity with active 0 and foo bar", j)
		}
		if j := post.Tags[1].JoinData; j == nil || j.Active != 1 || j.Foo != "baz" || post.Tags[1].Name != "new tag" || !post.Tags[1].IsDirty("_joinData") {
			t.Errorf("new tag %+v, _joinData %+v", post.Tags[1], j)
		}

		kpost, err := db.Kposts.NewEntity(t.Context(), map[string]any{"title": "My title", "body": "My content", "tags": []any{
			map[string]any{"id": 1, "name": "news", "junction": map[string]any{"active": 0}},
		}}, orm.Associated("Tags.junction"))
		if err != nil {
			t.Fatal(err)
		}
		kfirst := kpost.Tags[0].Junction
		if err := db.Kposts.PatchEntity(t.Context(), kpost, map[string]any{"title": "Haz data 2", "tags": []any{
			map[string]any{"id": 1, "name": "Cake 2", "junction": map[string]any{"foo": "bar 2"}},
		}}, orm.Associated("Tags.junction")); err != nil {
			t.Fatal(err)
		}
		if j := kpost.Tags[0].Junction; j != kfirst || j.Foo != "bar 2" || !kpost.Tags[0].IsDirty("junction") {
			t.Errorf("custom junction property %+v, want the same entity with foo bar 2", j)
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{"title": "My title", "tags": []any{
			tagRow(map[string]any{"id": 1, "name": "news"}, map[string]any{"active": 0, "user": map[string]any{"username": "Bill"}}),
			tagRow(map[string]any{"id": 2, "name": "cakephp"}, map[string]any{"active": 0}),
		}}, orm.Associated("Tags._joinData.Users"))
		first = post.Tags[0].JoinData
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": []any{
			tagRow(map[string]any{"id": 1, "name": "news"}, map[string]any{"foo": "bar", "user": map[string]any{"password": "secret"}}),
			tagRow(map[string]any{"id": 2}, map[string]any{"active": 1, "foo": "baz", "user": map[string]any{"username": "ber"}}),
		}}, orm.Associated("Tags._joinData.Users"))
		if j := post.Tags[0].JoinData; j != first || j.User == nil || j.User.Username != "Bill" || j.User.Password != "secret" || !post.Tags[0].IsDirty("_joinData") {
			t.Errorf("merged junction user %+v", j)
		}
		if j := post.Tags[1].JoinData; j == nil || j.User == nil || j.User.Username != "ber" {
			t.Errorf("junction user of tag 2 %+v, want ber", j)
		}

		post = ormtest.NewPost(t, db.Posts, initial, orm.AssociatedWith("Tags", orm.Associated("_joinData")))
		first = post.Tags[0].JoinData
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": []any{
			tagRow(map[string]any{"id": 1, "name": "Cake"}, map[string]any{"foo": "bar", "crazy": "something"}),
			tagRow(map[string]any{"name": "new tag"}, map[string]any{"active": 1, "foo": "baz"}),
		}}, orm.AssociatedWith("Tags._joinData", orm.Fields("foo")))
		if j := post.Tags[0].JoinData; j != first || j.Active != 0 || j.Foo != "bar" || j.Crazy != nil || !post.Tags[0].IsDirty("_joinData") {
			t.Errorf("fields, tag 1 _joinData %+v, want the same entity with active 0, foo bar", j)
		}
		if j := post.Tags[1].JoinData; j == nil || j.Active != 0 || j.Foo != "baz" || len(j.Dirty()) != 1 || post.Tags[1].Name != "new tag" {
			t.Errorf("fields, new tag _joinData %+v (dirty %v), want only foo baz", j, j.Dirty())
		}

		post = ormtest.NewPost(t, db.Posts, map[string]any{"title": "My title", "tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"active": 0}),
		}}, orm.Associated("Tags._joinData"))
		next := map[string]any{"title": "New Title", "tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"active": 0}),
			tagRow(map[string]any{"id": 2}, map[string]any{"active": 1}),
		}}
		patchPost(t, db.Posts, post, next, orm.Associated("Tags._joinData"))
		if post.Title != "New Title" || len(post.Tags) != 2 || post.Tags[0].ID != 1 || post.Tags[1].ID != 2 || !post.IsDirty("tags") {
			t.Fatalf("adding an existing tag: %+v", post)
		}
		if j0, j1 := post.Tags[0].JoinData, post.Tags[1].JoinData; j0 == nil || j0.Active != 0 || j1 == nil || j1.Active != 1 {
			t.Errorf("adding an existing tag: _joinData %+v %+v, want active 0 and 1", j0, j1)
		}
		// CakePHP also merges into entities requiring field presence; a Go
		// struct always has its fields.
		patchPost(t, db.Posts, &ormtest.JdPost{}, next, orm.Associated("Tags._joinData"))
	})
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyJoinDataAssociatedWithIds, ORM/MarshallerTest::testMergeBelongsToManyJoinDataAssociatedWithIdsWithoutDotNotation, ORM/MarshallerTest::testMergeBelongsToManyHandleJoinDataConsistently, ORM/MarshallerTest::testMergeBelongsToManyJoinDataNotAccessible, ORM/MarshallerTest::testMergeBelongsToManyJoinDataScalar
// Patching a stored entity links stored targets with their junction data
// whether or not the tags were loaded, and whatever the target's own
// access rules say about the junction property; junction data that is
// not an object is dropped instead of reaching the junction row.
func TestJoinDataMergeStored(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		data := map[string]any{"title": "My title", "tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"active": 1, "user": map[string]any{"username": "MyLux"}}),
			tagRow(map[string]any{"id": 2}, map[string]any{"active": 0, "user": map[string]any{"username": "IronFall"}}),
		}}
		for _, opt := range []orm.MarshalOption{
			orm.Associated("Tags._joinData.Users"),
			orm.AssociatedWith("Tags", orm.AssociatedWith("_joinData", orm.Associated("Users"))),
		} {
			post, err := db.Posts.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			patchPost(t, db.Posts, post, data, opt)
			if !post.IsDirty("tags") || len(post.Tags) != 2 || post.Tags[0].ID != 1 || post.Tags[1].ID != 2 || post.Tags[0].Name != "tag1" {
				t.Fatalf("tags %+v", post.Tags)
			}
			for i, want := range []struct {
				active int
				user   string
			}{{1, "MyLux"}, {0, "IronFall"}} {
				if j := post.Tags[i].JoinData; j == nil || j.Active != want.active || j.User == nil || j.User.Username != want.user {
					t.Errorf("tag %d: _joinData %+v, want active %d and the user %s", i, j, want.active, want.user)
				}
			}
		}

		row := []any{tagRow(map[string]any{"id": 3, "name": "Cake"}, map[string]any{"highlighted": true})}
		post, err := db.Posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": row}, orm.Associated("Tags"))
		if j := post.Tags[0].JoinData; !post.IsDirty("tags") || j == nil || !j.Highlighted {
			t.Errorf("unloaded tags: _joinData %+v, want highlighted", j)
		}
		post = containedPost(t, db.Posts, 1)
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": row}, orm.Associated("Tags"))
		if j := post.Tags[0].JoinData; !post.IsDirty("tags") || j == nil || !j.Highlighted {
			t.Errorf("contained tags: _joinData %+v, want highlighted", j)
		}

		post = containedPost(t, db.Posts, 1)
		post.Tags[0].SetAccess(false, "*")
		post.Tags[0].SetAccess(true, "post_id", "tag_id")
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": []any{
			tagRow(map[string]any{"id": 3, "name": "Cake"}, map[string]any{"highlighted": "1", "author_id": "99"}),
		}}, orm.Associated("Tags._joinData"))
		j := post.Tags[0].JoinData
		if !post.IsDirty("tags") || !post.Tags[0].IsDirty("_joinData") || j == nil || !j.IsDirty("author_id") || !j.IsDirty("highlighted") || j.AuthorID != 99 || !j.Highlighted {
			t.Errorf("not accessible: _joinData %+v", j)
		}

		// As in the PHP fixture, the post is already linked to tag 3: its
		// link is kept as it is, so no junction row is written into the
		// cleared property.
		post = containedPost(t, db.Posts, 2)
		patchPost(t, db.Posts, post, map[string]any{"title": "Haz data", "tags": []any{
			tagRow(map[string]any{"id": 3, "name": "Cake"}, "Invalid"),
		}}, orm.Associated("Tags._joinData"))
		if saved, err := db.Posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if post.Tags[0].IsDirty("_joinData") || post.Tags[0].JoinData != nil {
			t.Errorf("scalar _joinData: %+v, want none", post.Tags[0].JoinData)
		}
	})
}

// Patching a stored entity whose tags are empty marshals the junction data
// of each row as NewEntity does, even when the Associated option names an
// association of the target but not the junction property: a form's link
// data must not be silently lost (PHP's _mergeAssociation sends an empty
// original to _belongsToMany). Only a filled property merges by
// _mergeBelongsToMany's rule, which then leaves the junction rows alone.
func TestJoinDataPatchEmptyProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		post, err := db.Posts.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		patchPost(t, db.Posts, post, map[string]any{"tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"active": 1, "foo": "a"}),
			tagRow(map[string]any{"name": "fresh"}, map[string]any{"active": 0, "foo": "b"}),
		}}, orm.Associated("Tags.PostsTags"))
		if !post.IsDirty("tags") || len(post.Tags) != 2 || post.Tags[0].ID != 1 || post.Tags[1].Name != "fresh" {
			t.Fatalf("tags %+v", post.Tags)
		}
		for i, want := range []struct {
			active int
			foo    string
		}{{1, "a"}, {0, "b"}} {
			if j := post.Tags[i].JoinData; j == nil || j.Active != want.active || j.Foo != want.foo || !post.Tags[i].IsDirty("_joinData") {
				t.Errorf("empty property, tag %d: _joinData %+v, want active %d and foo %s", i, j, want.active, want.foo)
			}
		}

		post = containedPost(t, db.Posts, 1)
		stored := post.Tags[0].JoinData
		patchPost(t, db.Posts, post, map[string]any{"tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"active": 0, "foo": "c"}),
		}}, orm.Associated("Tags.PostsTags"))
		if j := post.Tags[0].JoinData; j != stored || j.Active != 1 || j.Foo != "" {
			t.Errorf("filled property: _joinData %+v, want the stored junction row untouched", j)
		}
	})
}

// A target with a junction property needs the junction table, of the
// property's type: anything else is a set-up mistake.
func TestJoinDataSetUp(t *testing.T) {
	posts := orm.NewTable[ormtest.JdPost](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.JdTag](orm.TableConfig{Alias: "Tags"})
	mustPanic(t, "no Through", func() {
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	})
	other := orm.NewTable[ormtest.JdUser](orm.TableConfig{Alias: "Others", Table: "others"})
	mustPanic(t, "Through of another type", func() {
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: other})
	})
	links := orm.NewTable[ormtest.JdLink](orm.TableConfig{Alias: "PostsTags", Table: "jd_posts_tags"})
	mustPanic(t, "JoinTable other than Through's", func() {
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links, JoinTable: "posts_tags"})
	})
	a := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links})
	if a.JunctionTable() != "jd_posts_tags" || a.JunctionAlias() != "PostsTags" {
		t.Errorf("junction %s (%s), want Through's", a.JunctionTable(), a.JunctionAlias())
	}
}

// mustPanic fails the test unless fn panics.
func mustPanic(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: no panic", what)
		}
	}()
	fn()
}
