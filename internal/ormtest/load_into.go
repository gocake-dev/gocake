package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// LiAuthor is CakePHP's Authors fixture with its articles and site
// articles.
type LiAuthor struct {
	orm.Entity
	ID           int
	Name         string
	Articles     []LiArticle
	SiteArticles []LiSiteArticle
}

// LiSiteArticle is CakePHP's SiteArticles fixture.
type LiSiteArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	SiteID   int
	Title    string
	Body     string
}

// LiArticle is CakePHP's Articles fixture, with its author and tags.
type LiArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Author    *LiAuthor
	Tags      []LiTag
}

// LiTag is CakePHP's Tags fixture.
type LiTag struct {
	orm.Entity
	ID   int
	Name string
}

// LiComment is CakePHP's Comments fixture, with its article.
type LiComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Comment   string
	Published string
	Article   *LiArticle
}

type LiTables struct {
	Authors  *orm.Table[LiAuthor]
	Articles *orm.Table[LiArticle]
	Comments *orm.Table[LiComment]
	// conn is the connection name the tables use.
	Conn string
}

// SeedLoadInto makes CakePHP's authors, articles, site_articles, tags,
// articles_tags and comments fixtures, with the associations TableTest's
// Authors, Articles and Comments tables have: Authors hasMany Articles
// and SiteArticles, Articles belongsTo Authors and belongsToMany Tags,
// Comments belongsTo Articles. Lists are sorted by id, so that two reads
// of one association can be compared.
func SeedLoadInto(t *testing.T, kind, dsn string) LiTables {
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
		"CREATE TABLE site_articles (id " + pk + ", author_id INTEGER NULL, site_id INTEGER NOT NULL, title VARCHAR(255), body TEXT)",
		"INSERT INTO site_articles (author_id, site_id, title, body) VALUES (1, 1, 'First Article', 'First Article Body'), " +
			"(3, 2, 'Second Article', 'Second Article Body'), (1, 2, 'Third Article', 'Third Article Body'), (3, 1, 'Fourth Article', 'Fourth Article Body')",
		"CREATE TABLE tags (id " + pk + ", name VARCHAR(50))",
		"INSERT INTO tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
		"INSERT INTO articles_tags (article_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)",
		"CREATE TABLE comments (id " + pk + ", article_id INTEGER NOT NULL, user_id INTEGER NOT NULL, comment TEXT, published VARCHAR(1))",
		"INSERT INTO comments (article_id, user_id, comment, published) VALUES " +
			"(1, 2, 'First Comment for First Article', 'Y'), (1, 4, 'Second Comment for First Article', 'Y'), " +
			"(1, 1, 'Third Comment for First Article', 'Y'), (1, 1, 'Fourth Comment for First Article', 'N'), " +
			"(2, 1, 'First Comment for Second Article', 'Y'), (2, 2, 'Second Comment for Second Article', 'Y')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tables := LiTables{
		Authors:  orm.NewTable[LiAuthor](orm.TableConfig{Alias: "Authors", Connection: name}),
		Articles: orm.NewTable[LiArticle](orm.TableConfig{Alias: "Articles", Connection: name}),
		Comments: orm.NewTable[LiComment](orm.TableConfig{Alias: "Comments", Connection: name}),
		Conn:     name,
	}
	siteArticles := orm.NewTable[LiSiteArticle](orm.TableConfig{Alias: "SiteArticles", Connection: name})
	tags := orm.NewTable[LiTag](orm.TableConfig{Alias: "Tags", Connection: name})
	orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Sort: "Articles.id"})
	orm.AddHasMany(tables.Authors, "SiteArticles", siteArticles, orm.HasManyConfig{Sort: "SiteArticles.id"})
	orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{})
	orm.AddBelongsToMany(tables.Articles, "Tags", tags, orm.BelongsToManyConfig{Sort: "Tags.id"})
	orm.AddBelongsTo(tables.Comments, "Articles", tables.Articles, orm.BelongsToConfig{})
	return tables
}
