package belongstomanytest

import (
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/MarshallerTest::testBelongsToManyWithMixedData
// A form may create new tags and pick existing ones in one list: rows
// without a key become new entities, rows with one are read from the
// table, and saving inserts only the new ones.
func TestBelongsToManyRowsMixedData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := t.Context()
		post, err := posts.NewEntity(ctx, map[string]any{
			"title": "My title",
			"tags":  []any{map[string]any{"name": "tag4"}, map[string]any{"name": "tag5"}, map[string]any{"id": 1}},
		}, orm.Associated("Tags"))
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) != 3 || post.Tags[0].Name != "tag4" || post.Tags[1].Name != "tag5" {
			t.Fatalf("tags %+v", post.Tags)
		}
		stored, err := tags.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(post.Tags[2], *stored) {
			t.Errorf("tag 1 %+v, want the stored %+v", post.Tags[2], *stored)
		}
		if !tags.IsNew(&post.Tags[0]) || !tags.IsNew(&post.Tags[1]) || tags.IsNew(&post.Tags[2]) {
			t.Errorf("new: %v %v %v, want true true false", tags.IsNew(&post.Tags[0]), tags.IsNew(&post.Tags[1]), tags.IsNew(&post.Tags[2]))
		}
		before, err := tags.Find().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		after, err := tags.Find().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if after != before+2 {
			t.Errorf("tags %d after the save, want %d", after, before+2)
		}
		if got := ormtest.TagIDs(getPost(t, posts, post.ID).Tags); len(got) != 3 || got[0] != 1 {
			t.Errorf("linked tags %v, want 1 and the two new ones", got)
		}
	})
}

// Ports: ORM/MarshallerTest::testBelongsToManyWithForceNew
// A key no stored row has is dropped, so that request data cannot invent
// targets; ForceNew, given at the top, makes such a row a new entity with
// its key, while a stored key is still read from the table.
func TestBelongsToManyRowsForceNew(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		data := map[string]any{
			"title": "Fourth Article",
			"tags":  []any{map[string]any{"id": 3}, map[string]any{"id": 4, "name": "tag4"}},
		}
		post, err := posts.NewEntity(t.Context(), data, orm.Associated("Tags"), orm.ForceNew())
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) != 2 {
			t.Fatalf("tags %+v, want two", post.Tags)
		}
		without := ormtest.MustNewEntity(t, posts, data)
		if len(without.Tags) != 1 || without.Tags[0].ID != 3 {
			t.Errorf("without ForceNew: tags %+v, want only the stored 3", without.Tags)
		}
		// gocake has no "new" flag beside the key: a stored tag is one read
		// from the table (clean), and saving inserts the other.
		if len(post.Tags[0].Dirty()) != 0 || post.Tags[0].Name != "tag3" {
			t.Errorf("tag 3 %+v should be the stored one", post.Tags[0])
		}
		if post.Tags[1].Name != "tag4" || post.Tags[1].ID != 4 {
			t.Errorf("tag 4 %+v should hold the data", post.Tags[1])
		}
		ctx := t.Context()
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		inserted, err := tags.Get(ctx, 4)
		if err != nil || inserted.Name != "tag4" {
			t.Errorf("tag 4 after the save: %+v, %v", inserted, err)
		}
		if got := ormtest.TagIDs(getPost(t, posts, post.ID).Tags); !slices.Equal(got, []int{3, 4}) {
			t.Errorf("linked tags %v, want 3 and 4", got)
		}

	})
}

// Ports: ORM/MarshallerTest::testOneBelongsToManyOnlyIdsRejectArray, ORM/MarshallerTest::testOneBelongsToManyOnlyIdsWithIds
// OnlyIDs lets a form pick existing tags without creating or changing
// any: rows are ignored, and "_ids" beside them is still read.
func TestBelongsToManyOnlyIDsNew(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := t.Context()
		only := orm.AssociatedWith("Tags", orm.OnlyIDs())
		post, err := posts.NewEntity(ctx, map[string]any{
			"title": "My title",
			"tags":  []any{map[string]any{"name": "news"}, map[string]any{"name": "cakephp"}},
		}, only)
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) != 0 {
			t.Errorf("rows made tags %+v", post.Tags)
		}
		post, err = posts.NewEntity(ctx, map[string]any{
			"title": "My title",
			"tags":  map[string]any{"_ids": []any{1, 2}, "0": map[string]any{"name": "news"}},
		}, only)
		if err != nil {
			t.Fatal(err)
		}
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{1, 2}) {
			t.Errorf("tags %v, want 1 and 2", got)
		}
	})
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyOnlyIdsRejectArray, ORM/MarshallerTest::testMergeBelongsToManyOnlyIdsWithIds
// Patching with OnlyIDs and rows empties the stored list (and marks it,
// so that Save unlinks); "_ids" replaces it with the tags named.
func TestBelongsToManyOnlyIDsMerge(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := t.Context()
		post := getPost(t, posts, 1)
		err := posts.PatchEntity(ctx, post, map[string]any{
			"title": "Haz moar tags",
			"tags":  []any{map[string]any{"name": "new"}, map[string]any{"name": "awesome"}},
		}, orm.AssociatedWith("Tags", orm.OnlyIDs()))
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) != 0 || !post.IsDirty("tags") {
			t.Errorf("tags %+v dirty %v, want none and dirty", post.Tags, post.IsDirty("tags"))
		}

		post = getPost(t, posts, 1)
		if err := posts.PatchEntity(ctx, post, map[string]any{"title": "Haz moar tags", "tags": map[string]any{"_ids": []any{3}}}, orm.Associated("Tags")); err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) != 1 || post.Tags[0].Name != "tag3" || !post.IsDirty("tags") {
			t.Errorf("tags %+v dirty %v, want tag3 and dirty", post.Tags, post.IsDirty("tags"))
		}
	})
}

// Ports: ORM/MarshallerTest::testEnsurePrimaryKeyBeingReadFromTableWhenLoadingBelongsToManyRecordsByPrimaryKey
// Rows that only name keys are the stored targets, read by the target
// table's primary key, with all of their columns.
func TestBelongsToManyRowsReadByPrimaryKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := ormtest.MustNewEntity(t, posts, map[string]any{"tags": []any{map[string]any{"id": 1}, map[string]any{"id": "2"}}})
		var got []map[string]any
		for i := range post.Tags {
			got = append(got, map[string]any{"id": post.Tags[i].ID, "name": post.Tags[i].Name})
		}
		want := []map[string]any{{"id": 1, "name": "tag1"}, {"id": 2, "name": "tag2"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("tags %v, want %v", got, want)
		}
	})
}

// Rows patched into a stored list are matched to its tags by key (as
// PatchEntities matches), so an edit form can rename a linked tag; the
// property is dirty so that Save writes the change, and a key the
// database lacks is not linked.
func TestBelongsToManyRowsMerge(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := t.Context()
		post := getPost(t, posts, 1)
		ormtest.MustPatchEntity(t, posts, post, map[string]any{"tags": []any{
			map[string]any{"id": 2, "name": "renamed"},
			map[string]any{"id": 3},
			map[string]any{"name": "fresh"},
		}})
		if !post.IsDirty("tags") || len(post.Tags) != 3 {
			t.Fatalf("tags %+v dirty %v", post.Tags, post.IsDirty("tags"))
		}
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		renamed, err := tags.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if renamed.Name != "renamed" {
			t.Errorf("tag 2 is %q, want renamed", renamed.Name)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); len(got) != 3 || got[0] != 2 || got[1] != 3 {
			t.Errorf("linked tags %v, want 2, 3 and the new one", got)
		}
	})
}

// A key that does not convert to the key's type is reported on the
// property, as a bad "_ids" entry is, rather than failing the request.
func TestBelongsToManyRowKeyThatDoesNotConvert(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "x", "tags": []any{map[string]any{"id": "foobar"}}})
		if msg, _ := post.FieldErrors("tags").Get("_ids"); msg != "Cannot convert value `foobar` of type `string` to int" {
			t.Errorf("tags errors %v", post.FieldErrors("tags"))
		}
		if post.Tags != nil {
			t.Errorf("tags %+v, want untouched", post.Tags)
		}
	})
}
