package ormtest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Tag is the target of the Posts belongsToMany Tags association.
type Tag struct {
	orm.Entity
	ID   int
	Name string
}

// Post is an entity with a belongsToMany property and a virtual field.
type Post struct {
	orm.Entity
	ID       int
	Title    string
	Tags     []Tag
	TagNames string `orm:"tag_names,virtual"`
}

// SeedPostsTags makes CakePHP's articles/tags/articles_tags fixture as
// posts, tags and posts_tags: post 1 has tags 1 and 2, post 2 tags 1 and
// 3, post 3 none. It returns the tables, with the association added, and
// the connection.
func SeedPostsTags(t *testing.T, kind, dsn string, config orm.BelongsToManyConfig) (*orm.Table[Post], *orm.Table[Tag], *database.Connection) {
	t.Helper()
	name := CreateTable(t, kind, dsn, "title VARCHAR(50)", "posts")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	ctx := context.Background()
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE tags (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE posts_tags (post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (post_id, tag_id))",
		"INSERT INTO posts (title) VALUES ('First Post'), ('Second Post'), ('Third Post')",
		"INSERT INTO tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"INSERT INTO posts_tags (post_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	posts := orm.NewTable[Post](orm.TableConfig{Alias: "Posts", Connection: name})
	tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Connection: name})
	config.ForeignKey, config.TargetForeignKey = "post_id", "tag_id"
	orm.AddBelongsToMany(posts, "Tags", tags, config)
	return posts, tags, conn
}

// TagIDs returns the sorted ids of tags.
func TagIDs(tags []Tag) []int {
	var out []int
	for _, tag := range tags {
		out = append(out, tag.ID)
	}
	slices.Sort(out)
	return out
}
