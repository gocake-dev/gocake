package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// JdUser is a user a junction row belongs to.
type JdUser struct {
	orm.Entity
	ID       int
	Username string
	Password string
}

// JdLink is a row of the junction table jd_posts_tags.
type JdLink struct {
	orm.Entity
	ID          int
	PostID      int
	TagID       int
	Active      int
	Foo         string
	Crazy       *string
	UserID      *int
	User        *JdUser
	Highlighted bool
	AuthorID    int
}

// JdTag is a tag that carries its junction row in _joinData.
type JdTag struct {
	orm.Entity
	ID       int
	Name     string
	JoinData *JdLink `orm:"_joinData"`
	// PostsTags are the junction rows of the tag (Tags hasMany PostsTags),
	// an association of the target that an Associated option can name.
	PostsTags []JdLink
}

// JdPost has tags through jd_posts_tags.
type JdPost struct {
	orm.Entity
	ID    int
	Title string
	Body  string
	Tags  []JdTag
}

// KdTag carries its junction row in a property of another name.
type KdTag struct {
	orm.Entity
	ID       int
	Name     string
	Junction *JdLink `orm:"junction"`
}

// KdPost has KdTags, whose junction property is "junction".
type KdPost struct {
	orm.Entity
	ID    int
	Title string
	Body  string
	Tags  []KdTag
}

// JoinDataTables are the tables of CakePHP's articles/tags/articles_tags
// fixture with a junction table of its own (ArticlesTags belongsTo Users).
type JoinDataTables struct {
	Posts  *orm.Table[JdPost]
	Tags   *orm.Table[JdTag]
	Links  *orm.Table[JdLink]
	Kposts *orm.Table[KdPost]
	// conn is the name of the connection the tables use.
	Conn string
}

// SeedJoinData makes jd_posts (1 to 3), jd_tags (tag1 to tag3), jd_users
// and jd_posts_tags (post 1 has tags 1 and 2, post 2 tags 1 and 3), with
// Posts belongsToMany Tags through PostsTags, Tags hasMany PostsTags, and
// the same with KdPost.
func SeedJoinData(t *testing.T, kind, dsn string) JoinDataTables {
	t.Helper()
	name := CreateTable(t, kind, dsn, "title VARCHAR(50), body VARCHAR(50)", "jd_posts")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE jd_tags (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE jd_users (id " + pk + ", username VARCHAR(50), password VARCHAR(50))",
		"CREATE TABLE jd_posts_tags (id " + pk + ", post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, active INTEGER, foo VARCHAR(50), crazy VARCHAR(50), user_id INTEGER, highlighted BOOLEAN, author_id INTEGER)",
		"INSERT INTO jd_posts (title, body) VALUES ('First Post', 'First Body'), ('Second Post', 'Second Body'), ('Third Post', 'Third Body')",
		"INSERT INTO jd_tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"INSERT INTO jd_posts_tags (post_id, tag_id, active) VALUES (1, 1, 1), (1, 2, 1), (2, 1, 1), (2, 3, 1)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	links := orm.NewTable[JdLink](orm.TableConfig{Alias: "PostsTags", Table: "jd_posts_tags", Connection: name})
	users := orm.NewTable[JdUser](orm.TableConfig{Alias: "Users", Table: "jd_users", Connection: name})
	orm.AddBelongsTo(links, "Users", users, orm.BelongsToConfig{})
	config := orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links}
	out := JoinDataTables{
		Posts:  orm.NewTable[JdPost](orm.TableConfig{Alias: "Posts", Table: "jd_posts", Connection: name}),
		Tags:   orm.NewTable[JdTag](orm.TableConfig{Alias: "Tags", Table: "jd_tags", Connection: name}),
		Links:  links,
		Kposts: orm.NewTable[KdPost](orm.TableConfig{Alias: "Posts", Table: "jd_posts", Connection: name}),
		Conn:   name,
	}
	orm.AddBelongsToMany(out.Posts, "Tags", out.Tags, config)
	orm.AddHasMany(out.Tags, "PostsTags", links, orm.HasManyConfig{ForeignKey: []string{"tag_id"}})
	ktags := orm.NewTable[KdTag](orm.TableConfig{Alias: "Tags", Table: "jd_tags", Connection: name})
	config.JunctionProperty = "junction"
	orm.AddBelongsToMany(out.Kposts, "Tags", ktags, config)
	return out
}

// NewPost is NewEntity on posts that fails the test on an error.
func NewPost(t *testing.T, posts *orm.Table[JdPost], data map[string]any, opts ...orm.MarshalOption) *JdPost {
	t.Helper()
	e, err := posts.NewEntity(t.Context(), data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
