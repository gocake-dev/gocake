package tabletest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// asArticle is an article of the proxy fixtures that belongs to an author.
type asArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Body     string
	Author   *ormtest.ProxyAuthor
}

// asUser is a user of the proxy fixtures with its comments.
type asUser struct {
	orm.Entity
	ID       int
	Username string
	Comments []ormtest.ProxyComment
}

// Ports: ORM/TableTest::testSaveBelongsTo
// Saving a new article with a new author saves the author first and
// writes its key into the article: the author becomes row 5 of the
// fixture's four, and the article's author_id is 5.
func TestTableSaveBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.NewTable[asArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: tables.Name})
		orm.AddBelongsTo(articles, "Authors", tables.Authors, orm.BelongsToConfig{})
		article := &asArticle{Title: "A Title", Body: "A body", Author: &ormtest.ProxyAuthor{Name: "Jose"}}
		article.SetDirty("author", true) // PHP's $entity->author = ...
		if ok, err := articles.Save(ctx, article); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if articles.IsNew(article) || tables.Authors.IsNew(article.Author) {
			t.Fatal("the article or its author is still new after the save")
		}
		if article.Author.ID != 5 || article.AuthorID == nil || *article.AuthorID != 5 {
			t.Fatalf("author id %d, article author_id %v; want 5 and 5", article.Author.ID, article.AuthorID)
		}
	})
}

// Ports: ORM/TableTest::testSaveHasMany
// Saving a new author with two new articles inserts the articles after
// the author, each with the author's new key.
func TestTableSaveHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := &ormtest.ProxyAuthor{Name: "Jose", Articles: []ormtest.ProxyArticle{{Title: "A Title", Body: "A body"}, {Title: "Another Title", Body: "Another body"}}}
		author.SetDirty("articles", true) // PHP's $entity->articles = [...]
		if ok, err := tables.Authors.Save(ctx, author); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if tables.Authors.IsNew(author) || author.ID != 5 {
			t.Fatalf("author id %d (new %v), want 5 and stored", author.ID, tables.Authors.IsNew(author))
		}
		for i, want := range []int{4, 5} {
			a := &author.Articles[i]
			if tables.Articles.IsNew(a) || a.ID != want || a.AuthorID == nil || *a.AuthorID != 5 {
				t.Fatalf("article %d: id %d, author_id %v (new %v); want %d, 5, stored", i, a.ID, a.AuthorID, tables.Articles.IsNew(a), want)
			}
		}
	})
}

// Ports: ORM/TableTest::testSaveHasManyOverwrite
// Patching a read author with new data for its stored article (by id)
// and saving it writes both: the author's name and the article's title.
func TestTableSaveHasManyOverwrite(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 3)
		err := tables.Authors.PatchEntity(ctx, author, map[string]any{
			"name":     "big jose",
			"articles": []any{map[string]any{"id": 2, "title": "New title"}},
		}, orm.Associated("Articles"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Save(ctx, author); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		again := ormtest.AuthorWithArticles(t, tables.Authors, 3)
		if again.Name != "big jose" {
			t.Fatalf("author name %q, want the patched one", again.Name)
		}
		if len(again.Articles) != 1 || again.Articles[0].Title != "New title" {
			t.Fatalf("articles %+v, want article 2 with the new title", again.Articles)
		}
	})
}

// Ports: ORM/TableTest::testSaveBelongsToMany
// Saving a new post with two new tags inserts the post, the tags and a
// junction row for each, and every tag holds its junction row with both
// keys.
func TestTableSaveBelongsToMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := ormtest.SeedJoinData(t, kind, dsn)
		post := &ormtest.JdPost{Title: "A Title", Body: "A body", Tags: []ormtest.JdTag{{Name: "Something New"}, {Name: "Another Something"}}}
		post.SetDirty("tags", true) // PHP's $entity->tags = [...]
		if ok, err := db.Posts.Save(ctx, post); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if db.Posts.IsNew(post) || post.ID != 4 {
			t.Fatalf("post id %d (new %v), want 4 and stored", post.ID, db.Posts.IsNew(post))
		}
		for i, want := range []int{4, 5} {
			tag := &post.Tags[i]
			if db.Tags.IsNew(tag) || tag.ID != want {
				t.Fatalf("tag %d: id %d (new %v), want %d and stored", i, tag.ID, db.Tags.IsNew(tag), want)
			}
			if j := tag.JoinData; j == nil || j.PostID != 4 || j.TagID != want {
				t.Fatalf("tag %d: junction %+v, want post 4 and tag %d", i, j, want)
			}
		}
	})
}

// Ports: ORM/TableTest::testSaveHasManyWithIds
// A new user marshalled with comments: {_ids: [1, 2]} links those stored
// comments when saved: each gets the user's key, as reading the user back
// with its comments shows.
func TestTableSaveHasManyWithIDs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		users := orm.NewTable[asUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: tables.Name})
		orm.AddHasMany(users, "Comments", tables.Comments, orm.HasManyConfig{})
		user, err := users.NewEntity(ctx, map[string]any{
			"username": "lux",
			"comments": map[string]any{"_ids": []any{1, 2}},
		}, orm.Associated("Comments"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		read, err := users.Find().ContainWithOptions("Comments", orm.ContainOptions{Sort: "Comments.id"}).Where(map[string]any{"Users.id": user.ID}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(user.Comments) != 2 || len(read.Comments) != 2 {
			t.Fatalf("saved %d comments, read %d; want 2 and 2", len(user.Comments), len(read.Comments))
		}
		for i := range 2 {
			if user.Comments[i].UserID != read.Comments[i].UserID || read.Comments[i].UserID != user.ID {
				t.Fatalf("comment %d: saved user_id %d, read %d; want %d", i, user.Comments[i].UserID, read.Comments[i].UserID, user.ID)
			}
		}
	})
}

// Ports: ORM/TableTest::testSaveHasManyNoWasteSave
// Saving a user again after adding one stored comment to its saved
// comments writes only that comment: the others are clean and are not
// saved, so the transaction holds no needless statements.
func TestTableSaveHasManyNoWasteSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		users := orm.NewTable[asUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: tables.Name})
		orm.AddHasMany(users, "Comments", tables.Comments, orm.HasManyConfig{})
		user, err := users.NewEntity(ctx, map[string]any{
			"username": "lux",
			"comments": map[string]any{"_ids": []any{1, 2}},
		}, orm.Associated("Comments"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		dirtySaves := 0
		tables.Comments.EventManager().On(orm.EventAfterSave, event.Func(func(_ context.Context, e *event.Event) error {
			if len(e.Data("entity").(*ormtest.ProxyComment).Dirty()) > 0 {
				dirtySaves++
			}
			return nil
		}))
		fifth, err := tables.Comments.Get(ctx, 5)
		if err != nil {
			t.Fatal(err)
		}
		user.Comments = append(user.Comments, *fifth)
		user.SetDirty("comments", true)
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("second Save = %v, %v", ok, err)
		}
		if dirtySaves != 1 {
			t.Fatalf("%d comments saved with changes, want 1", dirtySaves)
		}
	})
}

// Ports: ORM/TableTest::testSaveBelongsToManyNoWasteSave
// Saving a post again after adding one stored tag to its saved tags
// writes one junction row: the existing links are clean and not saved.
func TestTableSaveBelongsToManyNoWasteSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := ormtest.SeedJoinData(t, kind, dsn)
		post := ormtest.NewPost(t, db.Posts, map[string]any{
			"title": "foo",
			"body":  "bar",
			"tags":  map[string]any{"_ids": []any{1, 2}},
		}, orm.Associated("Tags"))
		if ok, err := db.Posts.Save(ctx, post); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		dirtySaves := 0
		db.Links.EventManager().On(orm.EventAfterSave, event.Func(func(_ context.Context, e *event.Event) error {
			if len(e.Data("entity").(*ormtest.JdLink).Dirty()) > 0 {
				dirtySaves++
			}
			return nil
		}))
		third, err := db.Tags.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		post.Tags = append(post.Tags, *third)
		post.SetDirty("tags", true)
		if ok, err := db.Posts.Save(ctx, post); err != nil || !ok {
			t.Fatalf("second Save = %v, %v", ok, err)
		}
		if dirtySaves != 1 {
			t.Fatalf("%d junction rows saved with changes, want 1", dirtySaves)
		}
	})
}
