package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// ProxyAuthor is CakePHP's Authors fixture with its articles.
type ProxyAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []ProxyArticle
}

// ProxyUser is CakePHP's Users fixture, whose articles are found by
// author_id, and whose profile is a hasOne.
type ProxyUser struct {
	orm.Entity
	ID       int
	Username string
	Articles []ProxyArticle
	Profile  *ProxyProfile
}

// ProxyArticle is CakePHP's Articles fixture with its comments.
type ProxyArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Comments  []ProxyComment
}

// ProxyComment is CakePHP's Comments fixture.
type ProxyComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Comment   string
	Published string
}

// ProxyProfile is CakePHP's Profiles fixture.
type ProxyProfile struct {
	orm.Entity
	ID        int
	UserID    int
	FirstName string
	LastName  string
	IsActive  bool
}

// ProxyTables are the fixture tables of the association proxy tests,
// without associations.
type ProxyTables struct {
	Authors  *orm.Table[ProxyAuthor]
	Users    *orm.Table[ProxyUser]
	Articles *orm.Table[ProxyArticle]
	Comments *orm.Table[ProxyComment]
	Profiles *orm.Table[ProxyProfile]
	// name is the connection's name.
	Name string
}

// SeedProxy makes CakePHP's authors, users, articles, comments and
// profiles fixtures: articles 1 and 3 by author 1, 2 by author 3, all
// published; article 1 has four comments (the fourth unpublished),
// article 2 two; only user 3's profile is active. The articles table has
// a "published" finder, as TestApp's ArticlesTable::findPublished.
func SeedProxy(t *testing.T, kind, dsn string) ProxyTables {
	t.Helper()
	name := Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"DROP TABLE articles",
		"CREATE TABLE authors (id " + pk + ", name VARCHAR(50))",
		"INSERT INTO authors (name) VALUES ('mariano'), ('nate'), ('larry'), ('garrett')",
		"CREATE TABLE users (id " + pk + ", username VARCHAR(50))",
		"INSERT INTO users (username) VALUES ('mariano'), ('nate'), ('larry'), ('garrett')",
		"CREATE TABLE articles (id " + pk + ", author_id INTEGER NULL, title VARCHAR(255), body TEXT, published VARCHAR(1))",
		"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'First Article', 'First Article Body', 'Y'), " +
			"(3, 'Second Article', 'Second Article Body', 'Y'), (1, 'Third Article', 'Third Article Body', 'Y')",
		"CREATE TABLE comments (id " + pk + ", article_id INTEGER NOT NULL, user_id INTEGER NOT NULL, comment TEXT, published VARCHAR(1))",
		"INSERT INTO comments (article_id, user_id, comment, published) VALUES " +
			"(1, 2, 'First Comment for First Article', 'Y'), (1, 4, 'Second Comment for First Article', 'Y'), " +
			"(1, 1, 'Third Comment for First Article', 'Y'), (1, 1, 'Fourth Comment for First Article', 'N'), " +
			"(2, 1, 'First Comment for Second Article', 'Y'), (2, 2, 'Second Comment for Second Article', 'Y')",
		"CREATE TABLE profiles (id " + pk + ", user_id INTEGER NOT NULL, first_name VARCHAR(50), last_name VARCHAR(50), is_active BOOLEAN NOT NULL)",
		"INSERT INTO profiles (user_id, first_name, last_name, is_active) VALUES (1, 'mariano', 'iglesias', " + BoolSQL(kind, false) + "), " +
			"(2, 'nate', 'abele', " + BoolSQL(kind, false) + "), (3, 'larry', 'masters', " + BoolSQL(kind, true) + "), (4, 'garrett', 'woodworth', " + BoolSQL(kind, false) + ")",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tables := ProxyTables{
		Authors:  orm.NewTable[ProxyAuthor](orm.TableConfig{Alias: "Authors", Connection: name}),
		Users:    orm.NewTable[ProxyUser](orm.TableConfig{Alias: "Users", Connection: name}),
		Articles: orm.NewTable[ProxyArticle](orm.TableConfig{Alias: "Articles", Connection: name}),
		Comments: orm.NewTable[ProxyComment](orm.TableConfig{Alias: "Comments", Connection: name}),
		Profiles: orm.NewTable[ProxyProfile](orm.TableConfig{Alias: "Profiles", Connection: name}),
		Name:     name,
	}
	tables.Articles.AddFinder("published", func(q *orm.Query[ProxyArticle], _ ...any) (*orm.Query[ProxyArticle], error) {
		return q.Where(map[string]any{tables.Articles.AliasField("published"): "Y"}), nil
	})
	return tables
}
