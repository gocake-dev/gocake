package associationtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// count returns how many rows of table meet conditions.
func countRows[E any](t *testing.T, table *orm.Table[E], conditions any) int {
	t.Helper()
	n, err := table.Find().Where(conditions).Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Ports: ORM/AssociationProxyTest::testFindEmptyConditions
// An association with empty conditions still gives a valid query when
// its targets are listed through it.
func TestAssociationFindEmptyConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Users, "Articles", tables.Articles, orm.HasManyConfig{ForeignKey: []string{"author_id"}, Conditions: map[string]any{}})
		list, err := articles.Find().Limit(2).List(context.Background(), orm.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 {
			t.Fatalf("list %v, want 2 entries", list)
		}
	})
}

// Ports: ORM/AssociationProxyTest::testUpdateAllFromAssociation, ORM/AssociationProxyTest::testDeleteAllFromAssociationConditions
// Writing through an association touches only the rows the association
// covers: its conditions are added to the caller's, so an unpublished
// comment is neither changed nor deleted.
func TestAssociationWritesKeepConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		comments := orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{Conditions: map[string]any{"published": "Y"}})
		changed, err := comments.UpdateAll(ctx, map[string]any{"comment": "changed"}, map[string]any{"article_id": 1})
		if err != nil {
			t.Fatal(err)
		}
		if changed != 3 || countRows(t, tables.Comments, map[string]any{"comment": "changed"}) != 3 {
			t.Fatalf("UpdateAll changed %d, %d rows say changed, want 3", changed, countRows(t, tables.Comments, map[string]any{"comment": "changed"}))
		}
		deleted, err := comments.DeleteAll(ctx, map[string]any{"article_id": 1})
		if err != nil {
			t.Fatal(err)
		}
		if remaining := countRows(t, tables.Comments, map[string]any{"article_id": 1}); deleted != 3 || remaining != 1 {
			t.Fatalf("DeleteAll deleted %d, %d left, want 3 and 1", deleted, remaining)
		}
	})
}

// Ports: ORM/AssociationProxyTest::testUpdateAllFromAssociationFinder, ORM/AssociationProxyTest::testDeleteAllFromAssociationFinder
// An association's finder scopes the writes made through it as its
// conditions do: an article outside the "published" finder is neither
// updated nor deleted, whatever SQL the caller's conditions are.
func TestAssociationWritesKeepFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Finder: "published"})
		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := articles.UpdateAll(ctx, map[string]any{"published": "?"}, "1=1"); err != nil {
			t.Fatal(err)
		}
		if missed := countRows(t, tables.Articles, map[string]any{"published": "Y"}); missed != 0 {
			t.Fatalf("%d published articles missed", missed)
		}
		if remaining := countRows(t, tables.Articles, map[string]any{"published": "N"}); remaining != 1 {
			t.Fatalf("%d unpublished articles, want 1", remaining)
		}

		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "Y"}, map[string]any{"published": "?"}); err != nil {
			t.Fatal(err)
		}
		if _, err := articles.DeleteAll(ctx, "1=1"); err != nil {
			t.Fatal(err)
		}
		rest, err := tables.Articles.Find().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rest) != 1 || rest[0].Published != "N" {
			t.Fatalf("left %+v, want the one unpublished article", rest)
		}
	})
}

// A finder that does not exist is the error of a write or Exists through
// the association, before anything is written: without the finder's
// conditions the write would reach rows the association does not cover.
func TestAssociationWritesUnknownFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Finder: "missing"})
		if _, err := articles.DeleteAll(ctx, nil); err == nil {
			t.Fatal("DeleteAll with an unknown finder succeeded")
		}
		if _, err := articles.UpdateAll(ctx, map[string]any{"title": "x"}, nil); err == nil {
			t.Fatal("UpdateAll with an unknown finder succeeded")
		}
		if _, err := articles.Exists(ctx, nil); err == nil {
			t.Fatal("Exists with an unknown finder succeeded")
		}
		if n := countRows(t, tables.Articles, nil); n != 3 {
			t.Fatalf("%d articles left, want 3", n)
		}
	})
}

// Exists through an association sees only the rows its conditions cover
// (Association::exists), so a published-comments association does not
// find the unpublished comment.
func TestAssociationExists(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		comments := orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{Conditions: map[string]any{"Comments.published": "Y"}})
		for comment, want := range map[string]bool{"Third Comment for First Article": true, "Fourth Comment for First Article": false} {
			got, err := comments.Exists(ctx, map[string]any{"comment": comment})
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("Exists(%q) = %v, want %v", comment, got, want)
			}
		}
	})
}

// Ports: ORM/Association/HasManyTest::testCascadeDelete
// A dependent hasMany deletes only the rows its conditions cover when the
// source goes: a row outside them is not the association's, and stays.
func TestHasManyCascadeDeleteKeepsConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Dependent: true, Conditions: map[string]any{"Articles.published": "Y"}})
		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 3}); err != nil {
			t.Fatal(err)
		}
		author, err := tables.Authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Delete(ctx, author); err != nil || !ok {
			t.Fatalf("delete: %v %v", ok, err)
		}
		if n := countRows(t, tables.Articles, map[string]any{"published": "Y", "author_id": 1}); n != 0 {
			t.Fatalf("%d published articles of author 1 left", n)
		}
		if n := countRows(t, tables.Articles, map[string]any{"author_id": 1}); n != 1 {
			t.Fatalf("%d articles of author 1 left, want the unpublished one", n)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testCascadeDeleteFinder
// A dependent hasMany with a finder deletes, one by one with
// CascadeCallbacks, only the rows the finder finds.
func TestHasManyCascadeDeleteKeepsFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true, Finder: "published"})
		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"author_id": 1, "title": "First Article"}); err != nil {
			t.Fatal(err)
		}
		author, err := tables.Authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Delete(ctx, author); err != nil || !ok {
			t.Fatalf("delete: %v %v", ok, err)
		}
		published, err := tables.Articles.Find().Find("published").Where(map[string]any{"author_id": 1}).Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if published != 0 || countRows(t, tables.Articles, map[string]any{"author_id": 1}) != 1 {
			t.Fatalf("published %d, all %d; want 0 and 1", published, countRows(t, tables.Articles, map[string]any{"author_id": 1}))
		}
	})
}

// Ports: ORM/Association/HasOneTest::testCascadeDelete
// A dependent hasOne with conditions deletes the source's target only
// when it meets them, and never another source's.
func TestHasOneCascadeDeleteKeepsConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasOne(tables.Users, "Profiles", tables.Profiles, orm.HasOneConfig{Property: "profile", Dependent: true, Conditions: map[string]any{"Profiles.is_active": true}})
		tables.Profiles.EventManager().On(orm.EventBeforeDelete, event.Func(func(context.Context, *event.Event) error {
			t.Error("callbacks ran without CascadeCallbacks")
			return nil
		}))
		for _, id := range []int{1, 3} {
			user, err := tables.Users.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := tables.Users.Delete(ctx, user); err != nil || !ok {
				t.Fatalf("delete %d: %v %v", id, ok, err)
			}
		}
		if n := countRows(t, tables.Profiles, map[string]any{"user_id": 1}); n != 1 {
			t.Fatalf("%d profiles of user 1, want the inactive one left", n)
		}
		if n := countRows(t, tables.Profiles, map[string]any{"user_id": 3}); n != 0 {
			t.Fatalf("%d profiles of user 3, want the active one deleted", n)
		}
		if n := countRows(t, tables.Profiles, nil); n != 3 {
			t.Fatalf("%d profiles, want 3", n)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testHasManyNonCascadingUnlinkDeleteUsesAssociationConditions
// The replace strategy deletes (dependent) only the dropped rows the
// association's conditions cover: an unpublished comment of the article
// is not one of its comments, and stays.
func TestHasManyReplaceDeleteKeepsConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{
			Dependent: true, SaveStrategy: orm.SaveReplace, Conditions: map[string]any{"Comments.published": "Y"},
		})
		article, err := tables.Articles.NewEntity(ctx, map[string]any{"title": "Title", "body": "Body", "comments": []any{
			map[string]any{"user_id": 1, "comment": "First comment", "published": "Y"},
			map[string]any{"user_id": 1, "comment": "Second comment", "published": "Y"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Articles.Save(ctx, article); err != nil || !ok {
			t.Fatalf("save: %v %v", ok, err)
		}
		third := &ormtest.ProxyComment{ArticleID: article.ID, UserID: 1, Comment: "Third comment", Published: "N"}
		if ok, err := tables.Comments.Save(ctx, third); err != nil || !ok {
			t.Fatalf("save third: %v %v", ok, err)
		}
		if n := countRows(t, tables.Comments, map[string]any{"Comments.article_id": article.ID}); n != 3 {
			t.Fatalf("%d comments, want 3", n)
		}
		article.Comments = article.Comments[:1]
		article.SetDirty("comments", true)
		if ok, err := tables.Articles.Save(ctx, article); err != nil || !ok {
			t.Fatalf("save again: %v %v", ok, err)
		}
		if n := countRows(t, tables.Comments, map[string]any{"Comments.article_id": article.ID}); n != 2 {
			t.Fatalf("%d comments, want 2 (the kept one and the unpublished one)", n)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testHasManyNonDependentNonCascadingUnlinkUpdateUsesAssociationConditions
// The replace strategy unlinks (nulls the foreign key of) only the
// dropped rows the association's conditions cover.
func TestHasManyReplaceUnlinkKeepsConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{
			SaveStrategy: orm.SaveReplace, Conditions: map[string]any{"Articles.published": "Y"},
		})
		author, err := tables.Authors.NewEntity(ctx, map[string]any{"name": "Name", "articles": []any{
			map[string]any{"title": "First article", "body": "First article", "published": "Y"},
			map[string]any{"title": "Second article", "body": "Second article", "published": "Y"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Save(ctx, author); err != nil || !ok {
			t.Fatalf("save: %v %v", ok, err)
		}
		third := &ormtest.ProxyArticle{AuthorID: &author.ID, Title: "Third article", Body: "Third article", Published: "N"}
		if ok, err := articles.Target().Save(ctx, third); err != nil || !ok {
			t.Fatalf("save third: %v %v", ok, err)
		}
		if n := countRows(t, tables.Articles, map[string]any{"Articles.author_id": author.ID}); n != 3 {
			t.Fatalf("%d articles, want 3", n)
		}
		second := author.Articles[1].ID
		author.Articles = author.Articles[:1]
		author.SetDirty("articles", true)
		if ok, err := tables.Authors.Save(ctx, author); err != nil || !ok {
			t.Fatalf("save again: %v %v", ok, err)
		}
		if n := countRows(t, tables.Articles, map[string]any{"Articles.author_id": author.ID}); n != 2 {
			t.Fatalf("%d articles, want 2", n)
		}
		unlinked, err := tables.Articles.Get(ctx, second)
		if err != nil {
			t.Fatal(err)
		}
		kept, err := tables.Articles.Get(ctx, third.ID)
		if err != nil {
			t.Fatal(err)
		}
		if unlinked.AuthorID != nil || kept.AuthorID == nil || *kept.AuthorID != author.ID {
			t.Fatalf("unlinked author %v, kept author %v", unlinked.AuthorID, kept.AuthorID)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveReplaceSaveStrategyDependentWithConditions
// Replacing a dependent hasMany through its finder deletes the old rows
// the finder covers and leaves the one outside it.
func TestHasManyReplaceDependentKeepsFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{
			SaveStrategy: orm.SaveReplace, Dependent: true, Finder: "published",
		})
		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"author_id": 1, "title": "Third Article"}); err != nil {
			t.Fatal(err)
		}
		author, err := tables.Authors.Find().Where(map[string]any{"Authors.id": 1}).Contain("Articles").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = tables.Authors.PatchEntity(ctx, author, map[string]any{"name": "updated", "articles": []any{
			map[string]any{"title": "New First", "body": "New First", "published": "Y"},
		}}, orm.Associated("Articles"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Save(ctx, author, orm.SaveAssociated("Articles")); err != nil || !ok {
			t.Fatalf("save: %v %v", ok, err)
		}
		if len(author.Articles) != 1 {
			t.Fatalf("%d articles in the entity, want 1", len(author.Articles))
		}
		if n, err := articles.Find().Where(map[string]any{"author_id": 1}).Count(ctx); err != nil || n != 1 {
			t.Fatalf("%d articles through the association (%v), want 1", n, err)
		}
		others, err := tables.Articles.Find().Where(map[string]any{"Articles.author_id": 1, "published": "N"}).OrderBy("title").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(others) != 1 || others[0].Title != "Third Article" {
			t.Fatalf("others %+v, want the Third Article", others)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSaveReplaceSaveStrategyClosureConditions
// Conditions given as a function are applied as a map is: a saved row
// they do not cover is not counted, and replacing the property leaves it.
func TestHasManyReplaceFunctionConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		articles := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{
			Dependent: true, SaveStrategy: orm.SaveReplace,
			Conditions: func(_, _ *database.QueryExpression) any { return map[string]any{"published": "Y"} },
		})
		author, err := tables.Authors.NewEntity(ctx, map[string]any{"name": "mylux", "articles": []any{
			map[string]any{"title": "Not matching conditions", "body": "", "published": "N"},
			map[string]any{"title": "Random Post", "body": "The cake is nice", "published": "Y"},
			map[string]any{"title": "Another Random Post", "body": "The cake is yummy", "published": "Y"},
			map[string]any{"title": "One more random post", "body": "The cake is forever", "published": "Y"},
		}}, orm.Associated("Articles"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Save(ctx, author, orm.SaveAssociated("Articles")); err != nil || !ok {
			t.Fatalf("save: %v %v", ok, err)
		}
		size := len(author.Articles)
		if n, err := articles.Find().Where(map[string]any{"author_id": author.ID}).Count(ctx); err != nil || n != size-1 {
			t.Fatalf("%d articles through the association (%v), want %d", n, err, size-1)
		}
		notMatching := author.Articles[0].ID
		author.Articles = author.Articles[2:]
		author.SetDirty("articles", true)
		if ok, err := tables.Authors.Save(ctx, author, orm.SaveAssociated("Articles")); err != nil || !ok {
			t.Fatalf("save again: %v %v", ok, err)
		}
		if n, err := articles.Find().Where(map[string]any{"author_id": author.ID}).Count(ctx); err != nil || n != size-2 {
			t.Fatalf("%d articles through the association (%v), want %d", n, err, size-2)
		}
		if ok, err := tables.Articles.Exists(ctx, map[string]any{"id": notMatching}); err != nil || !ok {
			t.Fatalf("the article outside the conditions is gone (%v)", err)
		}
	})
}

// A hasMany's and a hasOne's conditions and finder filter what Contain
// loads, by a select or a join, as they do for a belongsTo.
func TestHasConditionsFilterContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{Conditions: map[string]any{"Comments.published": "Y"}})
		orm.AddHasOne(tables.Users, "Profiles", tables.Profiles, orm.HasOneConfig{Property: "profile", Conditions: map[string]any{"Profiles.is_active": true}})
		orm.AddHasMany(tables.Users, "Articles", tables.Articles, orm.HasManyConfig{ForeignKey: []string{"author_id"}, Finder: "published"})
		if _, err := tables.Articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 3}); err != nil {
			t.Fatal(err)
		}
		article, err := tables.Articles.Find().Where(map[string]any{"Articles.id": 1}).Contain("Comments").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(article.Comments) != 3 {
			t.Fatalf("%d comments, want the 3 published", len(article.Comments))
		}
		users, err := tables.Users.Find().Contain("Profiles", "Articles").OrderBy("Users.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range users {
			if (u.Profile != nil) != (u.ID == 3) {
				t.Fatalf("user %d profile %+v; only user 3's is active", u.ID, u.Profile)
			}
		}
		if len(users[0].Articles) != 1 || users[0].Articles[0].ID != 1 {
			t.Fatalf("user 1 articles %+v, want the published article 1", users[0].Articles)
		}
		matched, err := tables.Users.Find().InnerJoinWith("Profiles").Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if matched != 1 {
			t.Fatalf("%d users joined to an active profile, want 1", matched)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testCascadeDeleteCallbacks
// With CascadeCallbacks the dependent rows the conditions cover are
// deleted one by one; another source's rows stay.
func TestHasManyCascadeDeleteCallbacksConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{
			Dependent: true, CascadeCallbacks: true, Conditions: map[string]any{"Articles.published": "Y"},
		})
		author, err := tables.Authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := tables.Authors.Delete(ctx, author); err != nil || !ok {
			t.Fatalf("delete: %v %v", ok, err)
		}
		if n := countRows(t, tables.Articles, map[string]any{"author_id": 1}); n != 0 {
			t.Fatalf("%d articles of author 1 left", n)
		}
		if n := countRows(t, tables.Articles, map[string]any{"author_id": 3}); n != 1 {
			t.Fatalf("%d articles of author 3, want 1", n)
		}
	})
}
