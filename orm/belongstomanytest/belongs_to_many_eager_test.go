package belongstomanytest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testEagerLoadingBelongsToManyLimitedFields
// A contain can read only some of the target's columns, by its query
// builder's Select or by Fields: the columns left out stay empty, and the
// targets still reach their sources (the link is read from the junction,
// not from the target's columns).
func TestBelongsToManyEagerLimitedFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		post, err := posts.Find().ContainWith("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Select("id")
		}).OrderBy("Posts.id").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) == 0 || post.Tags[0].ID == 0 || post.Tags[0].Name != "" {
			t.Fatalf("tags %+v, want ids without names", post.Tags)
		}

		post, err = posts.Find().ContainWithOptions("Tags", orm.ContainOptions{Fields: []string{"Tags.name"}}).
			OrderBy("Posts.id").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(post.Tags) == 0 || post.Tags[0].Name == "" || post.Tags[0].ID != 0 {
			t.Fatalf("tags %+v, want names without ids", post.Tags)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testEagerLoadingBelongsToManyLimitedFieldsWithAutoFields
// A contain's builder can add a computed column and keep every column of
// the target with auto fields, so a listing can show a derived value of
// each linked row beside the row itself.
func TestBelongsToManyEagerComputedWithAutoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		row, err := posts.Find().ContainWith("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.SelectAs("two", database.NewQueryExpression("1 + 1", nil, "AND")).EnableAutoFields(true)
		}).OrderBy("Posts.id").FirstRowOrFail(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tags, ok := row["tags"].([]map[string]any)
		if !ok || len(tags) == 0 {
			t.Fatalf("tags %#v, want rows", row["tags"])
		}
		if fmt.Sprint(tags[0]["two"]) != "2" {
			t.Errorf("two = %#v, want 2 (the computed field)", tags[0]["two"])
		}
		if tags[0]["name"] == nil || tags[0]["name"] == "" {
			t.Errorf("name = %#v, want the tag's name (auto fields)", tags[0]["name"])
		}
	})
}

// FoPost is a post with a published flag, for the association finder.
type FoPost struct {
	orm.Entity
	ID        int
	Title     string
	Published string
}

// FoTag is a tag that belongsToMany FoPost.
type FoTag struct {
	orm.Entity
	ID    int
	Name  string
	Posts []FoPost
}

// Ports: ORM/Association/BelongsToManyTest::testFinderOption
// The association's Finder applies to every read of its targets, Contain
// included: a tag lists only the published posts it is linked to.
func TestBelongsToManyFinderOption(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		for _, stmt := range []string{
			"ALTER TABLE posts ADD published CHAR(1) DEFAULT 'Y'",
			"UPDATE posts SET published = 'Y'",
			"UPDATE posts SET published = 'N' WHERE id = 1",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		name := conn.ConfigName()
		posts := orm.NewTable[FoPost](orm.TableConfig{Alias: "Posts", Connection: name})
		posts.AddFinder("published", func(q *orm.Query[FoPost], _ ...any) (*orm.Query[FoPost], error) {
			return q.Where(map[string]any{posts.AliasField("published"): "Y"}), nil
		})
		tags := orm.NewTable[FoTag](orm.TableConfig{Alias: "Tags", Connection: name})
		orm.AddBelongsToMany(tags, "Posts", posts, orm.BelongsToManyConfig{JoinTable: "posts_tags", Finder: "published"})
		tag, err := tags.Get(ctx, 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Posts"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(tag.Posts) != 1 || tag.Posts[0].ID != 2 || tag.Posts[0].Published != "Y" {
			t.Fatalf("posts %+v, want only the published post 2", tag.Posts)
		}
	})
}

// CbSpecialTag is a row of special_tags, a table whose tag_id the junction
// refers to instead of its primary key.
type CbSpecialTag struct {
	orm.Entity
	ID     int
	PostID int
	TagID  int
}

// CbPost is a post with special tags.
type CbPost struct {
	orm.Entity
	ID          int
	Title       string
	SpecialTags []CbSpecialTag
}

// CbLink is a posts_tags row.
type CbLink struct {
	orm.Entity
	PostID     int
	TagID      int
	SpecialTag *CbSpecialTag
}

// seedBindingSpecialTags adds special_tags (CakePHP's fixture: id 1 is tag 3 of
// post 1, id 2 tag 1 of post 2, id 3 tag 10 of post 10) beside
// seedPostsTags' tables, and associates posts with them through posts_tags,
// whose belongsTo SpecialTags binds tag_id to special_tags.tag_id.
func seedBindingSpecialTags(t *testing.T, kind, dsn string) (*orm.Table[CbPost], *orm.BelongsToMany[CbPost, CbSpecialTag]) {
	t.Helper()
	_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
	ctx := context.Background()
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE special_tags (id " + pk + ", post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL)",
		"INSERT INTO special_tags (post_id, tag_id) VALUES (1, 3), (2, 1), (10, 10)",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	name := conn.ConfigName()
	links := orm.NewTable[CbLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
	special := orm.NewTable[CbSpecialTag](orm.TableConfig{Alias: "SpecialTags", Connection: name})
	orm.AddBelongsTo(links, "SpecialTags", special, orm.BelongsToConfig{BindingKey: []string{"tag_id"}, ForeignKey: []string{"tag_id"}})
	posts := orm.NewTable[CbPost](orm.TableConfig{Alias: "Posts", Connection: name})
	assoc := orm.AddBelongsToMany(posts, "SpecialTags", special, orm.BelongsToManyConfig{Through: links, ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	return posts, assoc
}

// Ports: ORM/Association/BelongsToManyTest::testCustomTargetBindingKeyContain
// When the junction's belongsTo of the target binds another column than
// the target's primary key, the targets are joined by that column: post
// 2's links to tags 1 and 3 find the special tags whose tag_id is 1 and 3.
func TestBelongsToManyCustomTargetBindingKeyContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _ := seedBindingSpecialTags(t, kind, dsn)
		all, err := posts.Find().ContainWith("SpecialTags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.OrderByAsc("SpecialTags.tag_id")
		}).Where(map[string]any{"id": 2}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || len(all[0].SpecialTags) != 2 {
			t.Fatalf("posts %+v, want one with two special tags", all)
		}
		got := all[0].SpecialTags
		if got[0].ID != 2 || got[0].TagID != 1 || got[1].ID != 1 || got[1].TagID != 3 {
			t.Fatalf("special tags %+v, want id 2 (tag 1) then id 1 (tag 3)", got)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testCustomTargetBindingKeyLink
// Link writes the target's binding key, not its primary key, into the
// junction, so the new link is found again by Contain.
func TestBelongsToManyCustomTargetBindingKeyLink(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, assoc := seedBindingSpecialTags(t, kind, dsn)
		ctx := context.Background()
		special := &CbSpecialTag{PostID: 2, TagID: 2}
		if saved, err := assoc.Target().Save(ctx, special); err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		post, err := posts.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.Link(ctx, post, []CbSpecialTag{*special}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		all, err := posts.Find().Contain("SpecialTags").Where(map[string]any{"id": 2}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || len(all[0].SpecialTags) != 3 {
			t.Fatalf("posts %+v, want one with three special tags", all)
		}
		var tagIDs []int
		for _, s := range all[0].SpecialTags {
			tagIDs = append(tagIDs, s.TagID)
		}
		slices.Sort(tagIDs)
		if !slices.Equal(tagIDs, []int{1, 2, 3}) {
			t.Fatalf("tag ids %v, want [1 2 3]", tagIDs)
		}
	})
}

// A junction table already holding an association named like the target
// that is not a belongsTo of it on TargetForeignKey could not join the
// target; it is refused when the belongsToMany is added, with CakePHP's
// message.
func TestBelongsToManyIncompatibleJunctionAssociation(t *testing.T) {
	links := orm.NewTable[CbLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", PrimaryKey: []string{"post_id", "tag_id"}})
	special := orm.NewTable[CbSpecialTag](orm.TableConfig{Alias: "SpecialTags"})
	orm.AddBelongsTo(links, "SpecialTags", special, orm.BelongsToConfig{ForeignKey: []string{"post_id"}})
	posts := orm.NewTable[CbPost](orm.TableConfig{Alias: "Posts"})
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "the existing `SpecialTags` association on `PostsTags` is incompatible with the `SpecialTags` association on `Posts`") {
			t.Fatalf("panic %v, want the incompatible-association message", r)
		}
	}()
	orm.AddBelongsToMany(posts, "SpecialTags", special, orm.BelongsToManyConfig{Through: links, ForeignKey: "post_id", TargetForeignKey: "tag_id"})
}

// BkTag is a tag linked to posts by its name.
type BkTag struct {
	orm.Entity
	ID    int
	Name  string
	Posts []ormtest.Post
}

// Ports: ORM/Association/BelongsToManyTest::testBindingKeyMatching
// The junction may refer to the source by another column than its
// primary key (BindingKey): tags linked to posts by their name match
// through it, one row per link.
func TestBelongsToManyBindingKeyMatching(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		ctx := context.Background()
		for _, stmt := range []string{
			"CREATE TABLE posts_tags_binding_keys (post_id INTEGER NOT NULL, tagname VARCHAR(50) NOT NULL)",
			"INSERT INTO posts_tags_binding_keys (post_id, tagname) VALUES (1, 'tag1'), (1, 'tag2'), (2, 'tag1'), (2, 'tag3')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		name := conn.ConfigName()
		tags := orm.NewTable[BkTag](orm.TableConfig{Alias: "Tags", Connection: name})
		posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Connection: name})
		assoc := orm.AddBelongsToMany(tags, "Posts", posts, orm.BelongsToManyConfig{
			JoinTable: "posts_tags_binding_keys", ForeignKey: "tagname", BindingKey: "name",
		})
		if got := assoc.BindingKey(); !slices.Equal(got, []string{"name"}) {
			t.Errorf("BindingKey() = %v, want [name]", got)
		}
		all, err := tags.Find().Matching("Posts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Posts.id >": 0})
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 4 {
			t.Fatalf("%d rows, want 4 (one per junction row)", len(all))
		}

		// Contain reads the posts by the same key.
		tag, err := tags.Find().Contain("Posts").Where(map[string]any{"Tags.name": "tag1"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int
		for _, p := range tag.Posts {
			ids = append(ids, p.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, []int{1, 2}) {
			t.Fatalf("tag1's posts %v, want [1 2]", ids)
		}
	})
}

// BtmRoleItem is a unique_items row, linked to papers through a junction.
type BtmRoleItem struct {
	orm.Entity
	ID int
}

// BtmRolePaper is an article with the items it belongsToMany.
type BtmRolePaper struct {
	orm.Entity
	ID          int
	UniqueItems []BtmRoleItem
}

// Ports: ORM/Association/BelongsToManyTest::testEagerLoaderConnectionRole
// A query sent to the read role loads its belongsToMany targets, junction
// included, from the read role too: only the replica holds the rows here,
// so a read of the junction or the targets on the primary would find
// nothing, and the query log shows every read on the read role.
func TestBelongsToManyEagerLoaderConnectionRole(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		readDSN := testdb.New(t, kind)
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		readConfig, err := datasource.ParseDSN(readDSN)
		if err != nil {
			t.Fatal(err)
		}
		config["read"] = map[string]any{"database": readConfig["database"]}
		name := "orm_btm_role_" + kind
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		replica, err := database.Open("orm_btm_replica_"+kind, readDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = replica.Close() })
		for _, db := range []*database.Connection{conn, replica} {
			for _, stmt := range []string{
				"CREATE TABLE unique_items (id INTEGER PRIMARY KEY)",
				"CREATE TABLE papers (id INTEGER PRIMARY KEY)",
				"CREATE TABLE papers_unique_items (unique_item_id INTEGER, article_id INTEGER)",
			} {
				if _, err := db.Execute(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, stmt := range []string{
			"INSERT INTO unique_items (id) VALUES (1)",
			"INSERT INTO papers (id) VALUES (1)",
			"INSERT INTO papers_unique_items (unique_item_id, article_id) VALUES (1, 1)",
		} {
			if _, err := replica.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		papers := orm.NewTable[BtmRolePaper](orm.TableConfig{Alias: "Articles", Table: "papers", Connection: name})
		items := orm.NewTable[BtmRoleItem](orm.TableConfig{Alias: "UniqueItems", Connection: name})
		orm.AddBelongsToMany(papers, "UniqueItems", items, orm.BelongsToManyConfig{ForeignKey: "article_id"})

		q := papers.Find()
		if role := q.ConnectionRole(); role != database.RoleWrite {
			t.Fatalf("a find's role is %q; the test assumes write", role)
		}
		lines := ormtest.LogQueries(t, name)
		got, err := q.Contain("UniqueItems").UseReadRole().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || len(got[0].UniqueItems) != 1 || got[0].UniqueItems[0].ID != 1 {
			t.Fatalf("papers = %+v, want paper 1 with item 1 from the replica", got)
		}
		for _, from := range []string{"FROM papers", "FROM unique_items"} {
			logged := lines(from)
			if len(logged) == 0 {
				t.Errorf("no query %s was logged", from)
			}
			for _, l := range logged {
				if !strings.Contains(l, "role=read") {
					t.Errorf("%s ran on another role: %q", from, l)
				}
			}
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testJunctionConnection
// A junction without a table of its own is read and written through the
// source's connection, as CakePHP's generated junction table takes the
// source's: Link on a source using another connection than its target
// reads the junction there and not on the target's.
func TestBelongsToManyJunctionConnection(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		other := "orm_btm_other_" + kind
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(other, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(other) })
		posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Connection: other})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id"})
		onSource, onTarget := ormtest.LogQueries(t, other), ormtest.LogQueries(t, conn.ConfigName())
		post, err := posts.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		tag, err := tags.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.Link(ctx, post, []ormtest.Tag{*tag}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if len(onSource("FROM posts_tags")) == 0 {
			t.Error("the junction was not read on the source's connection")
		}
		if got := onTarget("FROM posts_tags"); len(got) != 0 {
			t.Errorf("the junction was read on the target's connection: %q", got)
		}
	})
}
