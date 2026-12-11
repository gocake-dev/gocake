package marshaltest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// EvUser is an article's author.
type EvUser struct {
	orm.Entity
	ID       int
	Username string
	Password string
	Secret   string
}

// EvComment is a comment on an article.
type EvComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Comment   string
}

// EvLink is a row of the articles-tags junction table.
type EvLink struct {
	orm.Entity
	ID         int
	ArticleID  int
	TagID      int
	Active     int
	ModifiedBy int
}

// EvTag is a tag carrying its junction row.
type EvTag struct {
	orm.Entity
	ID       int
	Tag      string
	JoinData *EvLink `orm:"_joinData"`
	Articles []EvArticle
}

// EvArticle has an author, comments and tags.
type EvArticle struct {
	orm.Entity
	ID       int
	Title    string
	Body     string
	AuthorID int
	User     *EvUser
	Comments []EvComment
	Tags     []EvTag
}

// evTables are articles (Users, Comments, Tags through links) and tags
// (Articles through links), on connection (none when it is "").
type evTables struct {
	articles *orm.Table[EvArticle]
	users    *orm.Table[EvUser]
	comments *orm.Table[EvComment]
	tags     *orm.Table[EvTag]
	links    *orm.Table[EvLink]
}

func newEvTables(connection string) evTables {
	cfg := func(alias, table string) orm.TableConfig {
		return orm.TableConfig{Alias: alias, Table: table, Connection: connection}
	}
	ts := evTables{
		articles: orm.NewTable[EvArticle](cfg("Articles", "ev_articles")),
		users:    orm.NewTable[EvUser](cfg("Users", "ev_users")),
		comments: orm.NewTable[EvComment](cfg("Comments", "ev_comments")),
		tags:     orm.NewTable[EvTag](cfg("Tags", "ev_tags")),
		links:    orm.NewTable[EvLink](cfg("ArticlesTags", "ev_articles_tags")),
	}
	orm.AddBelongsTo(ts.articles, "Users", ts.users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
	orm.AddHasMany(ts.articles, "Comments", ts.comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}})
	orm.AddBelongsToMany(ts.articles, "Tags", ts.tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: ts.links})
	orm.AddBelongsToMany(ts.tags, "Articles", ts.articles, orm.BelongsToManyConfig{ForeignKey: "tag_id", TargetForeignKey: "article_id", Through: ts.links})
	return ts
}

// Ports: ORM/MarshallerTest::testBeforeMarshalEventOnAssociations
// Each table's Model.beforeMarshal runs on the data marshalled into its
// entities, associated ones and junction rows included, so that a table
// can prepare its data wherever it comes from; an association's entities
// see their options: validated, no associations of their own, and the
// association they are marshalled through.
func TestBeforeMarshalEventOnAssociations(t *testing.T) {
	ts := newEvTables("")
	data := map[string]any{
		"title": "My title", "body": "My content", "author_id": 1,
		"user": map[string]any{"username": "mark", "password": "secret"},
		"comments": []any{
			map[string]any{"comment": "First post", "user_id": 2},
			map[string]any{"comment": "Second post", "user_id": 2},
		},
		"tags": []any{
			map[string]any{"tag": "news", "_joinData": map[string]any{"active": 1}},
			map[string]any{"tag": "cakephp", "_joinData": map[string]any{"active": 0}},
		},
	}
	var userOptions []*orm.MarshalEventOptions
	ts.users.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, options *orm.MarshalEventOptions) error {
		userOptions = append(userOptions, options)
		data["secret"] = "h45h3d"
		return nil
	})
	ts.comments.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, _ *orm.MarshalEventOptions) error {
		data["comment"] = data["comment"].(string) + " (modified)"
		return nil
	})
	ts.tags.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, _ *orm.MarshalEventOptions) error {
		data["tag"] = data["tag"].(string) + " (modified)"
		return nil
	})
	ts.links.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, _ *orm.MarshalEventOptions) error {
		data["modified_by"] = 1
		return nil
	})
	a, err := ts.articles.NewEntity(t.Context(), data, orm.Associated("Users", "Comments", "Tags"))
	if err != nil {
		t.Fatal(err)
	}
	if len(userOptions) != 1 {
		t.Fatalf("the user's beforeMarshal ran %d times", len(userOptions))
	}
	o := userOptions[0]
	if !o.Validate || o.Validator != "" || len(o.Associated) != 0 || o.Association == nil || o.Association.Name() != "Users" {
		t.Errorf("the user's options = %+v", o)
	}
	if a.User == nil || a.User.Secret != "h45h3d" {
		t.Errorf("user = %+v", a.User)
	}
	if len(a.Comments) != 2 || a.Comments[0].Comment != "First post (modified)" || a.Comments[1].Comment != "Second post (modified)" {
		t.Errorf("comments = %+v", a.Comments)
	}
	if len(a.Tags) != 2 || a.Tags[0].Tag != "news (modified)" || a.Tags[1].Tag != "cakephp (modified)" {
		t.Fatalf("tags = %+v", a.Tags)
	}
	for i, tag := range a.Tags {
		if tag.JoinData == nil || tag.JoinData.ModifiedBy != 1 {
			t.Errorf("tag %d junction = %+v", i, tag.JoinData)
		}
	}
}

// A Model.beforeMarshal listener may change the options it is given:
// the marshalling then runs with them, here without validation and
// without the user, while the caller's options, used again, are as
// they were.
func TestBeforeMarshalChangesOptions(t *testing.T) {
	ts := newEvTables("")
	ts.articles.SetValidator("strict", validation.NewValidator().NotBlank("title"))
	change := true
	ts.articles.OnBeforeMarshal(func(_ context.Context, _ *event.Event, _ map[string]any, options *orm.MarshalEventOptions) error {
		if options.Validator != "strict" || len(options.Associated) != 2 {
			t.Errorf("options = %+v", options)
		}
		if change {
			options.Validate = false
			options.Associated = []string{"Comments"}
		}
		return nil
	})
	data := map[string]any{"title": "", "user": map[string]any{"username": "mark"}, "comments": []any{map[string]any{"comment": "hi"}}}
	opts := []orm.MarshalOption{orm.ValidateWith("strict"), orm.Associated("Users", "Comments")}
	a, err := ts.articles.NewEntity(t.Context(), data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if a.HasErrors() || a.User != nil || len(a.Comments) != 1 {
		t.Errorf("changed options: errors %v, user %+v, comments %+v", a.Errors(), a.User, a.Comments)
	}
	change = false
	if a, err = ts.articles.NewEntity(t.Context(), data, opts...); err != nil {
		t.Fatal(err)
	}
	if !a.HasErrors() || a.User == nil || len(a.Comments) != 1 {
		t.Errorf("caller's options: errors %v, user %+v, comments %+v", a.Errors(), a.User, a.Comments)
	}
}

// Ports: ORM/MarshallerTest::testOneBelongsToManyWithNestedAssociations, ORM/MarshallerTest::testOneBelongsToManyWithNestedAssociationsWithoutDotNotation
// A form for a tag can update an article it links to and give that
// article an author and new comments, named by a dotted path or by the
// article's own Associated: the article is read from the database and
// patched, the author and the comments are built from the data. (PHP
// asserts the author isNew() although the data gives it id 1; gocake has
// no new flag, so it checks that the author was built from the data, its
// key dirty, where the stored article's key is not; Save decides whether
// to insert by asking the database.)
func TestBelongsToManyNestedAssociations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50), body VARCHAR(50), author_id INTEGER", "ev_articles")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE ev_tags (id " + pk + ", tag VARCHAR(50))",
			"CREATE TABLE ev_users (id " + pk + ", username VARCHAR(50), password VARCHAR(50), secret VARCHAR(50))",
			"CREATE TABLE ev_comments (id " + pk + ", article_id INTEGER, user_id INTEGER, comment VARCHAR(50))",
			"CREATE TABLE ev_articles_tags (id " + pk + ", article_id INTEGER, tag_id INTEGER, active INTEGER, modified_by INTEGER)",
			"INSERT INTO ev_users (username) VALUES ('mariano')",
			"INSERT INTO ev_articles (title, body, author_id) VALUES ('First Article', 'First Article Body', 1)",
		} {
			if _, err := conn.Execute(t.Context(), stmt); err != nil {
				t.Fatal(err)
			}
		}
		ts := newEvTables(name)
		data := map[string]any{
			"name": "new tag",
			"articles": []any{map[string]any{
				"id": 1, "title": "New tagged article", "body": "New tagged article",
				"user": map[string]any{"id": 1, "username": "newuser"},
				"comments": []any{
					map[string]any{"comment": "New comment", "user_id": 1},
					map[string]any{"comment": "Second comment", "user_id": 1},
				},
			}},
		}
		for label, opt := range map[string]orm.MarshalOption{
			"dotted": orm.Associated("Articles.Users", "Articles.Comments"),
			"nested": orm.AssociatedWith("Articles", orm.Associated("Users", "Comments")),
		} {
			tag, err := ts.tags.NewEntity(t.Context(), data, opt)
			if err != nil {
				t.Fatal(label, err)
			}
			if len(tag.Articles) != 1 || !tag.IsDirty("articles") {
				t.Fatalf("%s: articles %+v, dirty %v", label, tag.Articles, tag.Dirty())
			}
			a := tag.Articles[0]
			if a.Title != "New tagged article" || a.IsDirty("id") || a.AuthorID != 1 {
				t.Errorf("%s: article %+v, dirty %v: want the stored article patched", label, a, a.Dirty())
			}
			if a.User == nil || !a.IsDirty("user") || a.User.Username != "newuser" || !a.User.IsDirty("id") {
				t.Errorf("%s: user %+v, article dirty %v: want a user built from the data", label, a.User, a.Dirty())
			}
			if len(a.Comments) != 2 || !a.IsDirty("comments") || !ts.comments.IsNew(&a.Comments[0]) || !ts.comments.IsNew(&a.Comments[1]) {
				t.Errorf("%s: comments %+v, article dirty %v", label, a.Comments, a.Dirty())
			}
		}
	})
}

// A Model.beforeMarshal listener that edits the Associated list in place,
// rather than assigning a new one, changes what is marshalled too: PHP's
// Marshaller builds its property map from the options the event leaves,
// however the listener changed them. Each marshalling's listener gets a
// list of its own, so an edit made in one cannot leak into another.
func TestBeforeMarshalEditsAssociatedInPlace(t *testing.T) {
	ts := newEvTables("")
	var seen [][]string
	edit := true
	ts.articles.OnBeforeMarshal(func(_ context.Context, _ *event.Event, _ map[string]any, options *orm.MarshalEventOptions) error {
		seen = append(seen, options.Associated)
		if edit {
			for i, name := range options.Associated {
				if name == "Users" {
					options.Associated[i] = "Comments"
				}
			}
		}
		return nil
	})
	data := map[string]any{"title": "t", "user": map[string]any{"username": "mark"}, "comments": []any{map[string]any{"comment": "hi"}}}
	for _, opts := range [][]orm.MarshalOption{nil, {orm.Associated("Users", "Comments")}} {
		a, err := ts.articles.NewEntity(t.Context(), data, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if a.User != nil || len(a.Comments) != 1 {
			t.Errorf("options %d: user %+v, comments %+v", len(opts), a.User, a.Comments)
		}
	}
	edit = false
	for _, opts := range [][]orm.MarshalOption{nil, {orm.Associated("Users", "Comments")}} {
		a, err := ts.articles.NewEntity(t.Context(), data, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if a.User == nil || len(a.Comments) != 1 {
			t.Errorf("unedited, options %d: user %+v, comments %+v", len(opts), a.User, a.Comments)
		}
	}
	if len(seen) != 4 {
		t.Fatalf("beforeMarshal ran %d times", len(seen))
	}
	for i := 2; i < 4; i++ {
		if len(seen[i]) == 0 || seen[i][0] != "Users" {
			t.Errorf("call %d saw %v after an earlier call's edit", i, seen[i])
		}
	}
	seen[2][0] = "Tags"
	if seen[3][0] != "Users" {
		t.Errorf("two marshallings share their Associated list: %v", seen[3])
	}
}
