package belongstomanytest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testReplaceWithMissingPrimaryKey
// Links hang off the source's key: replacing the links of an entity that
// has none is the caller's mistake, reported before anything is written.
func TestBelongsToManyReplaceLinksNeedsSourceKey(t *testing.T) {
	posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags"})
	assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{JoinTable: "tags_articles", ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	post := &ormtest.Post{Title: "no key"}
	ok, err := assoc.ReplaceLinks(context.Background(), post, []ormtest.Tag{{ID: 2}, {ID: 3}})
	if ok || !errors.Is(err, orm.ErrNoSourceKey) || err.Error() != "orm: could not find primary key value for source entity" {
		t.Errorf("ReplaceLinks = %v, %v", ok, err)
	}
	if post.Tags != nil {
		t.Errorf("the property was set: %+v", post.Tags)
	}
}

// Ports: ORM/TableTest::testReplacelinksBelongsToMany, ORM/TableTest::testReplacelinksBelongsToManyWithEmpty, ORM/Association/BelongsToManyTest::testSaveAssociatedWithReplace
// ReplaceLinks is the replace strategy as a call of its own: stored
// targets built in code keep or gain their links, a new one is inserted
// and linked, the links not passed are removed, in the order given. An
// empty list removes every link. A Save under SaveReplace does the same
// with the entity's property.
func TestBelongsToManyReplaceLinksCall(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		// SaveAppend: ReplaceLinks replaces whatever the strategy.
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{SaveStrategy: orm.SaveAppend})
		assoc := ormtest.MustBTM[ormtest.Post, ormtest.Tag](posts)

		post := &ormtest.Post{ID: 1}
		targets := []ormtest.Tag{{ID: 2}, {ID: 3}, {Name: "foo"}}
		if ok, err := assoc.ReplaceLinks(ctx, post, targets); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if ids := []int{post.Tags[0].ID, post.Tags[1].ID, post.Tags[2].ID}; len(post.Tags) != 3 || !slices.Equal(ids, []int{2, 3, 4}) {
			t.Errorf("in-memory tags %+v", post.Tags)
		}
		if post.IsDirty("tags") || targets[2].ID != 0 {
			t.Errorf("dirty %v, targets changed %+v", post.IsDirty("tags"), targets)
		}
		fresh := getPost(t, posts, 1)
		if got := ormtest.TagIDs(fresh.Tags); !slices.Equal(got, []int{2, 3, 4}) {
			t.Errorf("persisted tags %v", got)
		}
		if tag, err := tags.Get(ctx, 4); err != nil || tag.Name != "foo" {
			t.Errorf("new tag %+v, %v", tag, err)
		}

		post = &ormtest.Post{ID: 2}
		if ok, err := assoc.ReplaceLinks(ctx, post, []ormtest.Tag{}); err != nil || !ok {
			t.Fatalf("ReplaceLinks(empty) = %v, %v", ok, err)
		}
		if post.Tags == nil || len(post.Tags) != 0 {
			t.Errorf("property %#v, want an empty list", post.Tags)
		}
		if got := getPost(t, posts, 2).Tags; len(got) != 0 {
			t.Errorf("tags left %+v", got)
		}

		// saveAssociated under SaveReplace, with the save's options.
		replacing, _, _ := seedPostsTagsOn(t, posts, orm.BelongsToManyConfig{})
		post = getPost(t, replacing, 1)
		post.Tags = []ormtest.Tag{{Name: "via save"}}
		post.SetDirty("tags", true)
		if saved, err := replacing.Save(ctx, post, orm.SaveAssociated("Tags")); err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		if got := getPost(t, replacing, 1).Tags; len(got) != 1 || got[0].Name != "via save" || got[0].ID != post.Tags[0].ID {
			t.Errorf("tags after Save %+v", got)
		}
	})
}

// seedPostsTagsOn returns a Posts table on the connection of posts with a
// Tags association made with config (the posts_tags junction).
func seedPostsTagsOn(t *testing.T, posts *orm.Table[ormtest.Post], config orm.BelongsToManyConfig) (*orm.Table[ormtest.Post], *orm.Table[ormtest.Tag], *database.Connection) {
	t.Helper()
	conn, err := posts.Connection()
	if err != nil {
		t.Fatal(err)
	}
	name := conn.ConfigName()
	out := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Connection: name})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags", Connection: name})
	config.ForeignKey, config.TargetForeignKey = "post_id", "tag_id"
	orm.AddBelongsToMany(out, "Tags", tags, config)
	return out, tags, conn
}

// Ports: ORM/TableTest::testReplacelinksBelongsToManyWithJoint, ORM/Association/BelongsToManyTest::testReplaceLinksMissingKeyData
// A target holding the junction entity of its link keeps it; one holding
// a junction entity that names other keys (a tag_id that is not its own)
// has its link replaced by that entity, saved with the right keys.
func TestBelongsToManyReplaceLinksWithJoint(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links})
		contained := func(id int) []ormtest.LkTag {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(p.Tags, func(a, b ormtest.LkTag) int { return a.ID - b.ID })
			return p.Tags
		}

		post := &ormtest.LkPost{ID: 1}
		targets := []ormtest.LkTag{{ID: 2, JoinData: &ormtest.LkLink{PostID: 1, TagID: 2}}, {ID: 3}}
		if ok, err := assoc.ReplaceLinks(ctx, post, targets); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if len(post.Tags) != 2 || post.Tags[0].ID != 2 || post.Tags[1].ID != 3 {
			t.Errorf("property %+v", post.Tags)
		}
		if got := contained(1); len(got) != 2 || got[0].ID != 2 || got[1].ID != 3 {
			t.Errorf("persisted tags %+v", got)
		}

		// A Save whose target carries a junction entity naming tag 99.
		tag, err := tags.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		tag.JoinData = &ormtest.LkLink{TagID: 99}
		post = &ormtest.LkPost{ID: 1, Tags: []ormtest.LkTag{*tag}}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post, orm.SaveAssociated("Tags")); err != nil || !saved {
			t.Fatalf("Save = %v, %v", saved, err)
		}
		if len(post.Tags) != 1 || post.Tags[0].JoinData.TagID != 1 || post.Tags[0].JoinData.PostID != 1 {
			t.Errorf("property %+v", post.Tags)
		}
		if got := contained(1); len(got) != 1 || got[0].ID != 1 {
			t.Errorf("persisted tags %+v", got)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinksFetchCorrectJunctionEntity, ORM/Association/BelongsToManyTest::testReplaceLinkFailingDomainRules
// With a junction table the links that go are deleted through it, so its
// delete events see the whole junction entity. A target its table's rules
// refuse fails the replace: nothing is written, and the refused entity in
// the property carries the rule's error.
func TestBelongsToManyReplaceLinksThrough(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := ormtest.SeedJoinData(t, kind, dsn)
		assoc := ormtest.MustBTM[ormtest.JdPost, ormtest.JdTag](db.Posts)
		var deleted []ormtest.JdLink
		db.Links.OnAfterDelete(func(_ context.Context, _ *event.Event, link *ormtest.JdLink) error {
			deleted = append(deleted, *link)
			return nil
		})
		refuse := true
		db.Tags.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[ormtest.JdTag]) error {
			rules.Add(orm.RuleInvoker[ormtest.JdTag]{
				Rule:       func(context.Context, *ormtest.JdTag) (bool, error) { return !refuse, nil },
				Name:       "rule",
				ErrorField: "name",
				Message:    "Bad data",
			})
			return nil
		})

		post := containedPost(t, db.Posts, 1)
		if ok, err := assoc.ReplaceLinks(ctx, post, []ormtest.JdTag{{Name: "tag99"}}); err != nil || ok {
			t.Fatalf("refused ReplaceLinks = %v, %v", ok, err)
		}
		if msg, _ := post.Tags[0].Errors()["name"].Get("rule"); len(post.Tags) != 1 || msg != "Bad data" {
			t.Errorf("property after a refused replace %+v", post.Tags)
		}
		fresh := containedPost(t, db.Posts, 1)
		if got := tagIDs2(fresh.Tags); !slices.Equal(got, []int{1, 2}) {
			t.Errorf("a refused replace changed the links: %v", got)
		}
		if n, err := db.Tags.Find().Count(ctx); err != nil || n != 3 {
			t.Errorf("%d tags, %v", n, err)
		}
		// Model.afterDelete runs inside the transaction, before the target
		// is refused and everything is rolled back (afterDeleteCommit does
		// not run).
		if len(deleted) != 2 {
			t.Errorf("junction deletes before the rollback %+v", deleted)
		}
		deleted = nil

		refuse = false
		post = containedPost(t, db.Posts, 1)
		if len(post.Tags) != 2 {
			t.Fatalf("tags %+v", post.Tags)
		}
		if ok, err := assoc.ReplaceLinks(ctx, post, nil); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if len(deleted) != 2 {
			t.Fatalf("%d junction deletes, want 2", len(deleted))
		}
		for _, link := range deleted {
			if link.ID == 0 || link.PostID != 1 || link.TagID == 0 || link.Active != 1 {
				t.Errorf("deleted junction entity %+v", link)
			}
		}
		if got := containedPost(t, db.Posts, 1).Tags; len(got) != 0 {
			t.Errorf("tags left %+v", got)
		}
	})
}

// RlAuthor writes RlPosts.
type RlAuthor struct {
	orm.Entity
	ID   int
	Name string
}

// RlPost is a post with a published flag and an author.
type RlPost struct {
	orm.Entity
	ID        int
	Title     string
	Published string
	AuthorID  *int
	Author    *RlAuthor
}

// RlTag has RlPosts through posts_tags.
type RlTag struct {
	orm.Entity
	ID    int
	Name  string
	Posts []RlPost
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinkWithFinderInJunctionAssociations, ORM/Association/BelongsToManyTest::testReplaceLinksFinderCondition, ORM/Association/BelongsToManyTest::testReplaceLinksFinderContain
// The links ReplaceLinks replaces are those the association's finder
// selects: a link to a post the finder hides stays, whether the finder
// filters by itself or by its arguments, and a finder that contains
// another association still reads the links.
func TestBelongsToManyReplaceLinksFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"ALTER TABLE posts ADD COLUMN published CHAR(1)",
			"ALTER TABLE posts ADD COLUMN author_id INTEGER",
			"CREATE TABLE rl_authors (id " + pk + ", name VARCHAR(50))",
			"INSERT INTO rl_authors (name) VALUES ('mariano')",
			"UPDATE posts SET published = 'Y', author_id = 1",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		name := conn.ConfigName()
		setUp := func(finder string, args ...any) (*orm.Table[RlTag], *orm.Table[RlPost], *orm.Table[ormtest.LkLink], *orm.BelongsToMany[RlTag, RlPost]) {
			t.Helper()
			for _, stmt := range []string{"DELETE FROM posts_tags", "INSERT INTO posts_tags (post_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)"} {
				if _, err := conn.Execute(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
			authors := orm.NewTable[RlAuthor](orm.TableConfig{Alias: "Authors", Table: "rl_authors", Connection: name})
			posts := orm.NewTable[RlPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
			orm.AddBelongsTo(posts, "Authors", authors, orm.BelongsToConfig{})
			posts.AddFinder("published", func(q *orm.Query[RlPost], _ ...any) (*orm.Query[RlPost], error) {
				return q.Where(map[string]any{"Posts.published": "Y"}), nil
			})
			posts.AddFinder("titled", func(q *orm.Query[RlPost], args ...any) (*orm.Query[RlPost], error) {
				return q.Where(map[string]any{"Posts.title": args[0]}), nil
			})
			posts.AddFinder("withAuthors", func(q *orm.Query[RlPost], _ ...any) (*orm.Query[RlPost], error) {
				return q.Contain("Authors"), nil
			})
			tags := orm.NewTable[RlTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
			assoc := orm.AddBelongsToMany(tags, "Posts", posts, orm.BelongsToManyConfig{
				ForeignKey: "tag_id", TargetForeignKey: "post_id", Through: links, Finder: finder, FinderArgs: args,
			})
			return tags, posts, links, assoc
		}
		contained := func(tags *orm.Table[RlTag]) *RlTag {
			t.Helper()
			tag, err := tags.Find().Contain("Posts").Where(map[string]any{"Tags.id": 1}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return tag
		}
		remaining := func(links *orm.Table[ormtest.LkLink]) []int {
			t.Helper()
			rows, err := links.Find().Where(map[string]any{"tag_id": 1}).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var out []int
			for _, row := range rows {
				out = append(out, row.PostID)
			}
			return out
		}

		// The finder hides post 1, which is not published.
		if _, err := conn.Execute(ctx, "UPDATE posts SET published = 'N' WHERE id = 1"); err != nil {
			t.Fatal(err)
		}
		tags, _, links, assoc := setUp("published")
		tag := contained(tags)
		if len(tag.Posts) != 1 || tag.Posts[0].ID != 2 {
			t.Fatalf("contained posts %+v", tag.Posts)
		}
		if ok, err := assoc.ReplaceLinks(ctx, tag, []RlPost{}, orm.SaveAssociated()); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if tag.Posts == nil || len(tag.Posts) != 0 || tag.IsDirty("posts") {
			t.Errorf("property %#v, dirty %v", tag.Posts, tag.IsDirty("posts"))
		}
		if got := contained(tags).Posts; len(got) != 0 {
			t.Errorf("posts left %+v", got)
		}
		if got := remaining(links); !slices.Equal(got, []int{1}) {
			t.Errorf("junction rows of tag 1 for posts %v, want [1]", got)
		}

		// The finder's argument selects post 1.
		tags, _, links, assoc = setUp("titled", "First Post")
		tag = contained(tags)
		if len(tag.Posts) != 1 || tag.Posts[0].ID != 1 {
			t.Fatalf("contained posts %+v", tag.Posts)
		}
		if ok, err := assoc.ReplaceLinks(ctx, tag, nil); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		if got := contained(tags).Posts; len(got) != 0 {
			t.Errorf("posts left %+v", got)
		}
		if got := remaining(links); !slices.Equal(got, []int{2}) {
			t.Errorf("junction rows of tag 1 for posts %v, want [2]", got)
		}

		// A finder that contains the posts' authors.
		tags, posts, _, assoc := setUp("withAuthors")
		tag, err := tags.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		post, err := posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.ReplaceLinks(ctx, tag, []RlPost{*post}); err != nil || !ok {
			t.Fatalf("ReplaceLinks = %v, %v", ok, err)
		}
		fresh := contained(tags)
		if len(fresh.Posts) != 1 || fresh.Posts[0].ID != 1 || fresh.Posts[0].Author == nil || fresh.Posts[0].Author.Name != "mariano" {
			t.Errorf("posts after the replace %+v", fresh.Posts)
		}
	})
}
