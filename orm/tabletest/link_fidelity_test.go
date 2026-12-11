package tabletest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// siteItem has the composite key (site_id, id) and belongs to an owner.
type siteItem struct {
	orm.Entity
	SiteID  int
	ID      int
	OwnerID *int
	Label   string
}

// itemOwner has many siteItems.
type itemOwner struct {
	orm.Entity
	ID    int
	Name  string
	Items []siteItem
}

// HasMany.Link skips a target the property already holds only when the
// whole primary key matches (HasMany::link compares extract($pkFields)):
// item (site 1, id 2) is another row than the held (site 1, id 1), so it
// is linked, not dropped because its first key column is the same
// (REV-146).
func TestHasManyLinkComparesWholeKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"CREATE TABLE item_owners (id INTEGER NOT NULL PRIMARY KEY, name VARCHAR(50))",
			"CREATE TABLE site_items (site_id INTEGER NOT NULL, id INTEGER NOT NULL, owner_id INTEGER NULL, label VARCHAR(50), PRIMARY KEY (site_id, id))",
			"INSERT INTO item_owners (id, name) VALUES (1, 'one')",
			"INSERT INTO site_items (site_id, id, owner_id, label) VALUES (1, 1, 1, 'held'), (1, 2, NULL, 'loose')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		owners := orm.NewTable[itemOwner](orm.TableConfig{Alias: "Owners", Table: "item_owners", Connection: name})
		items := orm.NewTable[siteItem](orm.TableConfig{Alias: "Items", Table: "site_items", Connection: name, PrimaryKey: []string{"site_id", "id"}})
		assoc := orm.AddHasMany(owners, "Items", items, orm.HasManyConfig{ForeignKey: []string{"owner_id"}})
		owner, err := owners.Find().Contain("Items").Where(map[string]any{"Owners.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(owner.Items) != 1 {
			t.Fatalf("owner holds %+v, want item (1, 1)", owner.Items)
		}
		loose, err := items.Find().Where(map[string]any{"Items.site_id": 1, "Items.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.Link(ctx, owner, []siteItem{*loose}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if len(owner.Items) != 2 || owner.Items[1].ID != 2 {
			t.Fatalf("property %+v, want items (1, 1) and (1, 2)", owner.Items)
		}
		stored, err := items.Find().Where(map[string]any{"Items.site_id": 1, "Items.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stored.OwnerID == nil || *stored.OwnerID != 1 {
			t.Errorf("item (1, 2) owner %v, want 1", stored.OwnerID)
		}
	})
}

// BelongsToMany.Link sets the source's property, as link's
// $sourceEntity->set($property, $links), so the property is dirty
// afterwards: the source holds targets it did not read (REV-146).
func TestBelongsToManyLinkMarksPropertyDirty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		assoc := ormtest.MustBTM[ormtest.Post, ormtest.Tag](posts)
		post, err := posts.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if post.IsDirty("tags") {
			t.Fatal("a read post has a dirty tags property")
		}
		if ok, err := assoc.Link(ctx, post, []ormtest.Tag{{ID: 2}}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if !post.IsDirty("tags") {
			t.Error("tags is clean after Link, want dirty")
		}
	})
}

// A replace does not save a target that is already linked and holds no
// junction entity: _diffLinks drops it from the inserts, so a change to
// it stays unsaved, whether the replace is ReplaceLinks or a Save with
// SaveReplace (REV-146). A target holding its junction entity, as a
// contained one does, and one not linked yet are saved.
func TestBelongsToManyReplaceSkipsLinkedTargets(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links, SaveStrategy: orm.SaveReplace})
		tag := func(id int, rename string) *ormtest.LkTag {
			t.Helper()
			tag, err := tags.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if rename != "" {
				tag.Name = rename
				tag.SetDirty("name", true)
			}
			return tag
		}
		linked := func(id int) []int {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var out []int
			for _, tag := range p.Tags {
				out = append(out, tag.ID)
			}
			slices.Sort(out)
			return out
		}

		// Post 1 links tags 1 and 2: tag 1, read without its junction
		// row, is kept but not saved; a new tag is inserted.
		post, err := posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.ReplaceLinks(ctx, post, []ormtest.LkTag{*tag(1, "renamed"), {Name: "fresh"}}); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if got := tag(1, "").Name; got != "tag1" {
			t.Errorf("ReplaceLinks saved linked tag 1: name %q", got)
		}
		if got := linked(1); len(got) != 2 || got[0] != 1 || got[1] != post.Tags[1].ID {
			t.Errorf("post 1 tags %v, want 1 and the new one", got)
		}

		// Post 2 links tags 1 and 3; a Save with SaveReplace keeps tag 1
		// unsaved and unlinks tag 3.
		post, err = posts.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		post.Tags = []ormtest.LkTag{*tag(1, "renamed too")}
		post.SetDirty("tags", true)
		if ok, err := posts.Save(ctx, post); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if got := tag(1, "").Name; got != "tag1" {
			t.Errorf("Save with SaveReplace saved linked tag 1: name %q", got)
		}
		if got := linked(2); !slices.Equal(got, []int{1}) {
			t.Errorf("post 2 tags %v, want 1", got)
		}

		// A contained target holds its junction row and is saved.
		contained, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		contained.Tags[0].Name = "contained"
		contained.Tags[0].SetDirty("name", true)
		if ok, err := assoc.ReplaceLinks(ctx, contained, contained.Tags); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if got := tag(1, "").Name; got != "contained" {
			t.Errorf("tag 1 name %q, want the contained target saved", got)
		}

		// A target that is not linked yet is saved.
		post, err = posts.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.ReplaceLinks(ctx, post, []ormtest.LkTag{*tag(3, "linked now")}); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if got := tag(3, "").Name; got != "linked now" {
			t.Errorf("tag 3 name %q, want it saved", got)
		}
	})
}
