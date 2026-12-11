package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// JoinAuthor is CakePHP's Authors fixture, with the virtual fields the
// join tests select into.
type JoinAuthor struct {
	orm.Entity
	ID             int
	Name           string
	Articles       []JoinArticle
	TotalArticles  int `orm:"total_articles,virtual"`
	TaggedArticles int `orm:"tagged_articles,virtual"`
}

// JoinArticle is CakePHP's Articles fixture.
type JoinArticle struct {
	orm.Entity
	ID          int
	AuthorID    *int
	Title       string
	Body        string
	Published   string
	Author      *JoinAuthor
	Tags        []JoinTag
	Translation *JoinTranslation
}

// JoinTag is CakePHP's Tags fixture.
type JoinTag struct {
	orm.Entity
	ID   int
	Name string
}

// JoinTranslation is an article's translation, keyed by the article's id.
type JoinTranslation struct {
	orm.Entity
	ID     int
	Locale string
	Title  string
}

// JoinComment is CakePHP's Comments fixture.
type JoinComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Comment   string
	Author    *JoinAuthor
	Article   *JoinArticle
}

// JoinTables are the fixture tables of the join tests, without
// associations.
type JoinTables struct {
	Authors  *orm.Table[JoinAuthor]
	Articles *orm.Table[JoinArticle]
	Tags     *orm.Table[JoinTag]
	Comments *orm.Table[JoinComment]
	Name     string
}

// SeedJoins makes CakePHP's authors, articles, tags, articles_tags and
// comments fixtures: articles 1 and 3 by mariano (1), 2 by larry (3);
// article 1 tagged tag1 and tag2, article 2 tag1 and tag3.
func SeedJoins(t *testing.T, kind, dsn string) JoinTables {
	t.Helper()
	name := Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"DROP TABLE articles",
		"CREATE TABLE authors (id " + pk + ", name VARCHAR(50))",
		"INSERT INTO authors (name) VALUES ('mariano'), ('nate'), ('larry'), ('garrett')",
		"CREATE TABLE articles (id " + pk + ", author_id INTEGER NULL, title VARCHAR(255), body TEXT, published VARCHAR(1))",
		"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'First Article', 'First Article Body', 'Y'), " +
			"(3, 'Second Article', 'Second Article Body', 'Y'), (1, 'Third Article', 'Third Article Body', 'Y')",
		"CREATE TABLE tags (id " + pk + ", name VARCHAR(50))",
		"INSERT INTO tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
		"INSERT INTO articles_tags VALUES (1, 1), (1, 2), (2, 1), (2, 3)",
		"CREATE TABLE comments (id " + pk + ", article_id INTEGER, user_id INTEGER, comment VARCHAR(255), created TIMESTAMP NULL)",
		"INSERT INTO comments (article_id, user_id, comment) VALUES (1, 2, 'First Comment for First Article'), (2, 1, 'First Comment for Second Article')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return JoinTables{
		Authors:  orm.NewTable[JoinAuthor](orm.TableConfig{Alias: "Authors", Connection: name}),
		Articles: orm.NewTable[JoinArticle](orm.TableConfig{Alias: "Articles", Connection: name}),
		Tags:     orm.NewTable[JoinTag](orm.TableConfig{Alias: "Tags", Connection: name}),
		Comments: orm.NewTable[JoinComment](orm.TableConfig{Alias: "Comments", Connection: name}),
		Name:     name,
	}
}

// TagArticles adds Articles belongsToMany Tags through articles_tags.
func TagArticles(tables JoinTables) {
	orm.AddBelongsToMany(tables.Articles, "Tags", tables.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id"})
}

// RowIDs returns the "id" of each row, in order.
func RowIDs(rows []map[string]any) []int64 {
	ids := []int64{}
	for _, r := range rows {
		ids = append(ids, r["id"].(int64))
	}
	return ids
}
