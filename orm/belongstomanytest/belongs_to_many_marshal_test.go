package belongstomanytest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/MarshallerTest::testOneGenerateBelongsToManyEntitiesFromIds
// {"_ids": [...]} is how forms and API clients pick the targets of a
// belongsToMany: the marshaller reads those rows, so that saving links
// exactly them. Anything in _ids that is not a list means "none".
func TestNewEntityLoadsBelongsToManyIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		for _, ids := range []any{"", false, nil, []any{}} {
			post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Haz tags", "tags": map[string]any{"_ids": ids}})
			if len(post.Tags) != 0 || post.Tags == nil || !post.IsDirty("tags") {
				t.Errorf("_ids %#v: tags %#v, dirty %v", ids, post.Tags, post.IsDirty("tags"))
			}
		}
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Haz tags", "tags": map[string]any{"_ids": []any{int64(1), "2", 3}}})
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{1, 2, 3}) {
			t.Fatalf("tags %v, want 1, 2 and 3", got)
		}
		for _, tag := range post.Tags {
			if tag.Name == "" {
				t.Errorf("tag %d was not read from the database: %+v", tag.ID, tag)
			}
		}
	})
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyEntitiesFromIds, ORM/MarshallerTest::testMergeBelongsToManyEntitiesFromIdsEmptyValue
// Patching a stored entity with _ids replaces the targets it holds, and
// marks the property dirty so that Save replaces the links.
func TestPatchEntityLoadsBelongsToManyIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := getPost(t, posts, 1)
		ormtest.MustPatchEntity(t, posts, post, map[string]any{"title": "Haz moar tags", "tags": map[string]any{"_ids": []any{1, 2, 3}}})
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{1, 2, 3}) || !post.IsDirty("tags") {
			t.Fatalf("tags %v dirty %v, want 1, 2 and 3 and dirty", got, post.IsDirty("tags"))
		}
		for _, ids := range []any{"", false, nil} {
			post := getPost(t, posts, 1)
			ormtest.MustPatchEntity(t, posts, post, map[string]any{"title": "Haz moar tags", "tags": map[string]any{"_ids": ids}})
			if len(post.Tags) != 0 || !post.IsDirty("tags") {
				t.Errorf("_ids %#v: tags %v dirty %v, want none and dirty", ids, ormtest.TagIDs(post.Tags), post.IsDirty("tags"))
			}
		}
	})
}

// Ports: ORM/MarshallerTest::testBelongsToManyInvalidData
// Data that names no target (an object of scalars, a number) creates no
// target entity.
func TestBelongsToManyInvalidData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		for _, tags := range []any{map[string]any{"id": 1}, 1, []any{1, "2"}} {
			post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "My title", "tags": tags})
			if len(post.Tags) != 0 {
				t.Errorf("tags %#v made entities %+v", tags, post.Tags)
			}
		}
	})
}

// Ids that match no row or are zero are left out rather than failing the
// request: CakePHP drops unknown ids too.
func TestBelongsToManyIDsThatMatchNothing(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "x", "tags": map[string]any{"_ids": []any{0, 999, "3", "0"}}})
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{3}) {
			t.Errorf("tags %v, want only 3", got)
		}
		if post.HasErrors() {
			t.Errorf("unexpected errors %v", post.Errors())
		}
	})
}

// Ports: ORM/MarshallerTest::testInvalidTypesWhenLoadingAssociatedByIds
//
// An id that does not convert to the key's type is CakePHP's
// InvalidArgumentException "Cannot convert value `foobar` of type `string`
// to int". Request data must not provoke a server error, nor be dropped
// without a word (an edit form would silently unlink tags), so the message
// becomes a validation error on the property, the property keeps what it
// had, and Save refuses the entity. The PHP case uses a hasMany; gocake
// loads _ids for belongsToMany only, which shares _loadAssociatedByIds.
func TestBelongsToManyIDsThatDoNotConvert(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "article", "tags": map[string]any{"_ids": []any{"foobar"}}})
		msg, ok := post.FieldErrors("tags").Get("_ids")
		if want := "Cannot convert value `foobar` of type `string` to int"; !ok || msg != want {
			t.Fatalf("tags errors %v, want _ids: %q", post.FieldErrors("tags"), want)
		}
		if post.Tags != nil || post.IsDirty("tags") {
			t.Errorf("tags %v dirty %v, want untouched", post.Tags, post.IsDirty("tags"))
		}
		if saved, err := posts.Save(t.Context(), post); saved || err != nil {
			t.Errorf("Save = %v, %v; want refused", saved, err)
		}

		// A stored entity keeps its tags when one id is bad among good ones.
		stored := getPost(t, posts, 1)
		before := ormtest.TagIDs(stored.Tags)
		ormtest.MustPatchEntity(t, posts, stored, map[string]any{"tags": map[string]any{"_ids": []any{"3", []any{1}}}})
		if got := ormtest.TagIDs(stored.Tags); !slices.Equal(got, before) || stored.IsDirty("tags") {
			t.Errorf("tags %v dirty %v, want %v clean", got, stored.IsDirty("tags"), before)
		}
		if msg, _ := stored.FieldErrors("tags").Get("_ids"); msg != "Cannot convert value `[1]` of type `array` to int" {
			t.Errorf("tags error %q", msg)
		}
	})
}

// A stored entity patched with the ids it already has is not dirty, so
// Save does not touch its links; equal values are skipped as
// Marshaller::merge skips them.
func TestPatchEntityWithSameIDsIsClean(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		post := getPost(t, posts, 3)
		ormtest.MustPatchEntity(t, posts, post, map[string]any{"tags": map[string]any{"_ids": []any{}}})
		if post.IsDirty("tags") {
			t.Error("an empty set over an empty set should not be dirty")
		}
	})
}

// Ports: ORM/TableTest::testSaveBelongsToManyDeleteAllLinks, ORM/TableTest::testSaveBelongsToManyDeleteSomeLinks
// The replace strategy through _ids: after the save the junction holds
// exactly the ids sent, and an unlinked target is not deleted.
func TestBelongsToManyReplaceThroughIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post, err := posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		ormtest.MustPatchEntity(t, posts, post, map[string]any{"tags": map[string]any{"_ids": []any{"2", "3"}}})
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{2, 3}) {
			t.Errorf("linked tags %v, want 2 and 3", got)
		}
		if ok, err := tags.Exists(ctx, map[string]any{"id": 1}); err != nil || !ok {
			t.Errorf("the unlinked tag should still exist: %v, %v", ok, err)
		}

		ormtest.MustPatchEntity(t, posts, post, map[string]any{"tags": map[string]any{"_ids": []any{}}})
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := getPost(t, posts, 1).Tags; len(got) != 0 {
			t.Errorf("an empty _ids should unlink every tag, got %v", ormtest.TagIDs(got))
		}
	})
}

// A form posting tags[_ids][1]=3&tags[_ids][4]=5 (checkboxes whose
// indices are not consecutive) gives "_ids" as an object, which PHP's
// is_array accepts like a list. Reading it as "no ids" would make a
// replace save unlink every tag the user ticked.
func TestBelongsToManyKeyedIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post := ormtest.MustNewEntity(t, posts, map[string]any{"title": "Keyed", "tags": map[string]any{"_ids": map[string]any{"1": "2", "4": "3"}}})
		if got := ormtest.TagIDs(post.Tags); !slices.Equal(got, []int{2, 3}) {
			t.Errorf("new entity: tags %v, want 2 and 3", got)
		}

		stored := getPost(t, posts, 1)
		ormtest.MustPatchEntity(t, posts, stored, map[string]any{"tags": map[string]any{"_ids": map[string]any{"1": "1", "4": "3"}}})
		if got := ormtest.TagIDs(stored.Tags); !slices.Equal(got, []int{1, 3}) || !stored.IsDirty("tags") {
			t.Fatalf("patched: tags %v dirty %v, want 1 and 3 and dirty", got, stored.IsDirty("tags"))
		}
		if saved, err := posts.Save(ctx, stored); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{1, 3}) {
			t.Errorf("linked tags %v, want 1 and 3", got)
		}

		empty := getPost(t, posts, 2)
		ormtest.MustPatchEntity(t, posts, empty, map[string]any{"tags": map[string]any{"_ids": map[string]any{}}})
		if len(empty.Tags) != 0 || !empty.IsDirty("tags") {
			t.Errorf("an empty object of ids: tags %v dirty %v, want none and dirty", ormtest.TagIDs(empty.Tags), empty.IsDirty("tags"))
		}
	})
}

// TwinTag is a tag that belongs to its own row again, read as Twins.
type TwinTag struct {
	orm.Entity
	ID   int
	Name string
	Twin *ormtest.Tag
}

// TwinPost is a post whose tags are TwinTags.
type TwinPost struct {
	orm.Entity
	ID    int
	Title string
	Tags  []TwinTag
}

// Ports: ORM/MarshallerTest::testMergeFromIdsWithAutoAssociation
// The find that loads the _ids names the key column with the table's
// alias, so a listener joining another table with the same columns (here
// the tags table again, as Twins) does not make it ambiguous.
func TestBelongsToManyIDsWithJoinedFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		posts := orm.NewTable[TwinPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[TwinTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		twins := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Twins", Table: "tags", Connection: name})
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id"})
		orm.AddBelongsTo(tags, "Twins", twins, orm.BelongsToConfig{ForeignKey: []string{"id"}, Property: "twin"})
		tags.OnBeforeFind(orm.FindCallback[TwinTag](func(_ context.Context, _ *event.Event, q *orm.Query[TwinTag], _ bool) error {
			q.LeftJoinWith("Twins")
			return nil
		}))
		post := &TwinPost{ID: 1, Title: "Haz tags", Tags: []TwinTag{{ID: 1, Name: "Cake"}, {ID: 2, Name: "PHP"}}}
		post.Clean()
		ormtest.MustPatchEntity(t, posts, post, map[string]any{"title": "Haz moar tags", "tags": map[string]any{"_ids": []any{1, 2, 3}}})
		var got []int
		for _, tag := range post.Tags {
			got = append(got, tag.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, []int{1, 2, 3}) || !post.IsDirty("tags") {
			t.Errorf("tags %v, dirty %v; want 1, 2 and 3 and dirty", got, post.IsDirty("tags"))
		}
	})
}
