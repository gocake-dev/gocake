package translatetest

import (
	"context"
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/orm"
)

type Author struct {
	orm.Entity
	ID       int64     `orm:"id"`
	Name     string    `orm:"name"`
	Article  *Article  `orm:"article"`
	Articles []Article `orm:"articles"`
}

type ArticleMatching struct {
	Comments *Comment `orm:"Comments"`
	Authors  *Author  `orm:"Authors"`
	Tags     *Tag     `orm:"Tags"`
}

type Article struct {
	orm.Entity
	ID          int64           `orm:"id"`
	AuthorID    *int64          `orm:"author_id"`
	Title       string          `orm:"title"`
	Body        string          `orm:"body"`
	Published   string          `orm:"published"`
	Description *string         `orm:"description,virtual"`
	Subtitle    string          `orm:"subtitle,virtual"`
	First       string          `orm:"first,virtual"`
	Second      string          `orm:"second,virtual"`
	FuncExpr    string          `orm:"function_expression,virtual"`
	Author      *Author         `orm:"author"`
	Copy        *Article        `orm:"copy"`
	Comments    []Comment       `orm:"comments"`
	Tags        []Tag           `orm:"tags"`
	Matching    ArticleMatching `orm:"_matchingData"`
}

// BakedArticle mirrors CakePHP's TranslateBakedArticle with restrictive Accessible().
type BakedArticle struct {
	orm.Entity
	ID        int64  `orm:"id"`
	AuthorID  *int64 `orm:"author_id"`
	Title     string `orm:"title"`
	Body      string `orm:"body"`
	Published string `orm:"published"`
}

func (BakedArticle) Accessible() map[string]bool {
	return map[string]bool{
		"*":     false,
		"title": true,
		"body":  true,
	}
}

type Comment struct {
	orm.Entity
	ID        int64    `orm:"id"`
	ArticleID int64    `orm:"article_id"`
	UserID    int64    `orm:"user_id"`
	Comment   string   `orm:"comment"`
	Published string   `orm:"published"`
	Article   *Article `orm:"article"`
	Author    *Author  `orm:"author"`
}

type Tag struct {
	orm.Entity
	ID   int64  `orm:"id"`
	Name string `orm:"name"`
}

type ArticlesTag struct {
	orm.Entity
	ArticleID int64 `orm:"article_id"`
	TagID     int64 `orm:"tag_id"`
}

type Section struct {
	orm.Entity
	ID    int64  `orm:"id"`
	Title string `orm:"title"`
}

type NumberTree struct {
	orm.Entity
	ID       int64        `orm:"id"`
	Name     string       `orm:"name"`
	ParentID *int64       `orm:"parent_id"`
	Lft      int64        `orm:"lft"`
	Rght     int64        `orm:"rght"`
	Children []NumberTree `orm:"children"`
}

func resetLocale(t *testing.T) {
	t.Helper()
	origLocale := i18n.GetLocale()
	origDefault := i18n.DefaultLocale()
	i18n.SetDefaultLocale("en_US")
	i18n.SetLocale("en_US")
	t.Cleanup(func() {
		i18n.SetDefaultLocale(origDefault)
		i18n.SetLocale(origLocale)
	})
}

func idColDDL(driver string) string {
	switch driver {
	case "postgres":
		return "SERIAL PRIMARY KEY"
	case "mysql":
		return "INTEGER AUTO_INCREMENT PRIMARY KEY"
	default:
		return "INTEGER PRIMARY KEY AUTOINCREMENT"
	}
}

func execDDL(t *testing.T, conn *database.Connection, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	for _, s := range stmts {
		if _, err := conn.Execute(ctx, s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}
}

func syncSeq(t *testing.T, conn *database.Connection, driver, table string) {
	t.Helper()
	if driver != "postgres" {
		return
	}
	ctx := context.Background()
	q := fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', 'id'), COALESCE((SELECT MAX(id) FROM %s), 1))", table, table)
	if _, err := conn.Execute(ctx, q); err != nil {
		t.Fatalf("syncSeq %s: %v", table, err)
	}
}

func seedTranslateFixtures(t *testing.T, kind, dsn string) (*database.Connection, string) {
	t.Helper()
	conn, name := ormdb.OpenDB(t, kind, dsn)
	pk := idColDDL(kind)

	execDDL(t, conn,
		fmt.Sprintf(`CREATE TABLE authors (id %s, name VARCHAR(255) DEFAULT '')`, pk),
		fmt.Sprintf(`CREATE TABLE articles (id %s, author_id INTEGER NULL, title VARCHAR(255) DEFAULT '', body TEXT, published VARCHAR(1) DEFAULT 'N')`, pk),
		fmt.Sprintf(`CREATE TABLE comments (id %s, article_id INTEGER NOT NULL, user_id INTEGER NOT NULL, comment TEXT, published VARCHAR(1) DEFAULT 'Y')`, pk),
		fmt.Sprintf(`CREATE TABLE tags (id %s, name VARCHAR(255) DEFAULT '')`, pk),
		`CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))`,
		fmt.Sprintf(`CREATE TABLE sections (id %s, title VARCHAR(255) DEFAULT '')`, pk),
		fmt.Sprintf(`CREATE TABLE i18n (id %s, locale VARCHAR(6) NOT NULL, model VARCHAR(255) NOT NULL, foreign_key INTEGER NOT NULL, field VARCHAR(255) NOT NULL, content TEXT)`, pk),
		`CREATE TABLE articles_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, title VARCHAR(255), body TEXT, PRIMARY KEY (id, locale))`,
		`CREATE TABLE articles_more_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, title VARCHAR(255), subtitle VARCHAR(255), body TEXT, PRIMARY KEY (id, locale))`,
		`CREATE TABLE authors_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, name VARCHAR(255), PRIMARY KEY (id, locale))`,
		`CREATE TABLE tags_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, name VARCHAR(255), PRIMARY KEY (id, locale))`,
	)

	execDDL(t, conn,
		`INSERT INTO authors (id, name) VALUES (1, 'mariano'), (2, 'nate'), (3, 'larry'), (4, 'garrett')`,
		`INSERT INTO articles (id, author_id, title, body, published) VALUES
			(1, 1, 'First Article', 'First Article Body', 'Y'),
			(2, 3, 'Second Article', 'Second Article Body', 'Y'),
			(3, 1, 'Third Article', 'Third Article Body', 'Y')`,
		`INSERT INTO comments (id, article_id, user_id, comment, published) VALUES
			(1, 1, 2, 'First Comment for First Article', 'Y'),
			(2, 1, 4, 'Second Comment for First Article', 'Y'),
			(3, 1, 1, 'Third Comment for First Article', 'Y'),
			(4, 1, 1, 'Fourth Comment for First Article', 'N'),
			(5, 2, 1, 'First Comment for Second Article', 'Y'),
			(6, 2, 2, 'Second Comment for Second Article', 'Y')`,
		`INSERT INTO tags (id, name) VALUES (1, 'tag1'), (2, 'tag2'), (3, 'tag3')`,
		`INSERT INTO articles_tags (article_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)`,
		`INSERT INTO i18n (locale, model, foreign_key, field, content) VALUES
			('eng', 'Articles', 1, 'title', 'Title #1'),
			('eng', 'Articles', 1, 'body', 'Content #1'),
			('eng', 'Articles', 1, 'description', 'Description #1'),
			('spa', 'Articles', 1, 'body', 'Contenido #1'),
			('spa', 'Articles', 1, 'description', ''),
			('deu', 'Articles', 1, 'title', 'Titel #1'),
			('deu', 'Articles', 1, 'body', 'Inhalt #1'),
			('cze', 'Articles', 1, 'title', 'Titulek #1'),
			('cze', 'Articles', 1, 'body', 'Obsah #1'),
			('eng', 'Articles', 2, 'title', 'Title #2'),
			('eng', 'Articles', 2, 'body', 'Content #2'),
			('deu', 'Articles', 2, 'title', 'Titel #2'),
			('deu', 'Articles', 2, 'body', 'Inhalt #2'),
			('cze', 'Articles', 2, 'title', 'Titulek #2'),
			('cze', 'Articles', 2, 'body', 'Obsah #2'),
			('eng', 'Articles', 3, 'title', 'Title #3'),
			('eng', 'Articles', 3, 'body', 'Content #3'),
			('deu', 'Articles', 3, 'title', 'Titel #3'),
			('deu', 'Articles', 3, 'body', 'Inhalt #3'),
			('cze', 'Articles', 3, 'title', 'Titulek #3'),
			('cze', 'Articles', 3, 'body', 'Obsah #3'),
			('eng', 'Comments', 1, 'comment', 'Comment #1'),
			('eng', 'Comments', 2, 'comment', 'Comment #2'),
			('eng', 'Comments', 3, 'comment', 'Comment #3'),
			('eng', 'Comments', 4, 'comment', 'Comment #4'),
			('spa', 'Comments', 4, 'comment', 'Comentario #4'),
			('eng', 'Authors', 1, 'name', 'May-rianoh')`,
		`INSERT INTO articles_translations (locale, id, title, body) VALUES
			('eng', 1, 'Title #1', 'Content #1'),
			('deu', 1, 'Titel #1', 'Inhalt #1'),
			('cze', 1, 'Titulek #1', 'Obsah #1'),
			('spa', 1, 'First Article', 'Contenido #1'),
			('zzz', 1, '', ''),
			('eng', 2, 'Title #2', 'Content #2'),
			('deu', 2, 'Titel #2', 'Inhalt #2'),
			('cze', 2, 'Titulek #2', 'Obsah #2'),
			('eng', 3, 'Title #3', 'Content #3'),
			('deu', 3, 'Titel #3', 'Inhalt #3'),
			('cze', 3, 'Titulek #3', 'Obsah #3')`,
		`INSERT INTO articles_more_translations (locale, id, title, subtitle, body) VALUES
			('eng', 1, 'Title #1', 'SubTitle #1', 'Content #1'),
			('deu', 1, 'Titel #1', 'SubTitel #1', 'Inhalt #1'),
			('cze', 1, 'Titulek #1', 'SubTitulek #1', 'Obsah #1'),
			('eng', 2, 'Title #2', 'SubTitle #2', 'Content #2'),
			('deu', 2, 'Titel #2', 'SubTitel #2', 'Inhalt #2'),
			('cze', 2, 'Titulek #2', 'SubTitulek #2', 'Obsah #2'),
			('eng', 3, 'Title #3', 'SubTitle #3', 'Content #3'),
			('deu', 3, 'Titel #3', 'SubTitel #3', 'Inhalt #3'),
			('cze', 3, 'Titulek #3', 'SubTitulek #3', 'Obsah #3')`,
		`INSERT INTO authors_translations (locale, id, name) VALUES
			('eng', 1, 'May-rianoh')`,
		`INSERT INTO tags_translations (locale, id, name) VALUES
			('eng', 1, 'Tag #1'),
			('eng', 2, 'Tag #2'),
			('eng', 3, 'Tag #3')`,
	)

	syncSeq(t, conn, kind, "authors")
	syncSeq(t, conn, kind, "articles")
	syncSeq(t, conn, kind, "comments")
	syncSeq(t, conn, kind, "tags")
	syncSeq(t, conn, kind, "i18n")

	return conn, name
}

func newArticlesTable(connName string) *orm.Table[Article] {
	return orm.NewTable[Article](orm.TableConfig{
		Alias:      "Articles",
		Table:      "articles",
		Connection: connName,
	})
}

func newAuthorsTable(connName string) *orm.Table[Author] {
	return orm.NewTable[Author](orm.TableConfig{
		Alias:      "Authors",
		Table:      "authors",
		Connection: connName,
	})
}

func newCommentsTable(connName string) *orm.Table[Comment] {
	return orm.NewTable[Comment](orm.TableConfig{
		Alias:      "Comments",
		Table:      "comments",
		Connection: connName,
	})
}

func newTagsTable(connName string) *orm.Table[Tag] {
	return orm.NewTable[Tag](orm.TableConfig{
		Alias:      "Tags",
		Table:      "tags",
		Connection: connName,
	})
}

func newArticlesTagsTable(connName string) *orm.Table[ArticlesTag] {
	return orm.NewTable[ArticlesTag](orm.TableConfig{
		Alias:      "ArticlesTags",
		Table:      "articles_tags",
		PrimaryKey: []string{"article_id", "tag_id"},
		Connection: connName,
	})
}

func countRows(t *testing.T, conn *database.Connection, table string, where map[string]any) int {
	t.Helper()
	ctx := context.Background()
	sq := conn.SelectQuery().From(table)
	if len(where) > 0 {
		sq.Where(where)
	}
	n, err := sq.Count(ctx)
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return int(n)
}
