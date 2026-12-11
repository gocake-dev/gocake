package regressiontest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/orm"
)

type User struct {
	orm.Entity
	ID       int64      `orm:"id"`
	Username string     `orm:"username"`
	Password string     `orm:"password"`
	Created  *time.Time `orm:"created"`
	Updated  *time.Time `orm:"updated"`
	Post     *Article   `orm:"post"`
	Comment  *Comment   `orm:"comment"`
	Comments []Comment  `orm:"comments"`
	Articles []Article  `orm:"articles"`
	Matching UserMatch  `orm:"_matchingData"`
}

type UserMatch struct {
	Comments *Comment               `orm:"Comments"`
	Articles *ArticleWithUserAuthor `orm:"Articles"`
	Authors  *User                  `orm:"Authors"`
}

type Author struct {
	orm.Entity
	ID          int64     `orm:"id"`
	Name        *string   `orm:"name"`
	FavoriteTag *Tag      `orm:"favorite_tag"`
	Articles    []Article `orm:"articles"`
	Comments    []Comment `orm:"comments"`
	Tags        []Tag     `orm:"tags"`
}

type Profile struct {
	orm.Entity
	ID        int64  `orm:"id"`
	FirstName string `orm:"first_name"`
	LastName  string `orm:"last_name"`
}

type ArticleMatch struct {
	Tags    *Tag    `orm:"Tags"`
	Authors *Author `orm:"Authors"`
}

type Article struct {
	orm.Entity
	ID           int64            `orm:"id"`
	AuthorID     *int64           `orm:"author_id"`
	Title        string           `orm:"title"`
	Body         string           `orm:"body"`
	Published    string           `orm:"published"`
	Value        any              `orm:"value,virtual"`
	Score        int64            `orm:"score,virtual"`
	Author       *Author          `orm:"author"`
	User         *User            `orm:"user"`
	AuthorUser   *User            `orm:"author_user"`
	ArticlesTag  *ArticlesTag     `orm:"articles_tag"`
	ArticlesTags []ArticlesTag    `orm:"articles_tags"`
	Comments     []Comment        `orm:"comments"`
	Tags         []Tag            `orm:"tags"`
	SpecialTagL  []TagWithSpecial `orm:"special_tag_list"`
	Highlights   []TagWithSpecial `orm:"highlights"`
	SpecialTags  []SpecialTag     `orm:"special_tags"`
	Matching     ArticleMatch     `orm:"_matchingData"`
}

// ArticleExpr allows testing database.Expression assigned to a column field.
type ArticleExpr struct {
	orm.Entity
	ID        int64  `orm:"id"`
	AuthorID  *int64 `orm:"author_id"`
	Title     any    `orm:"title"`
	Body      string `orm:"body"`
	Published string `orm:"published"`
}

type ArticleWithUserAuthor struct {
	orm.Entity
	ID        int64  `orm:"id"`
	AuthorID  *int64 `orm:"author_id"`
	Title     string `orm:"title"`
	Body      string `orm:"body"`
	Published string `orm:"published"`
	Author    *User  `orm:"author"`
}

type CommentMatch struct {
	Articles *Article `orm:"Articles"`
	Tags     *Tag     `orm:"Tags"`
	Users    *User    `orm:"Users"`
}

type Comment struct {
	orm.Entity
	ID        int64                  `orm:"id"`
	ArticleID int64                  `orm:"article_id"`
	UserID    int64                  `orm:"user_id"`
	Comment   string                 `orm:"comment"`
	Published *string                `orm:"published"`
	Created   *time.Time             `orm:"created"`
	Updated   *time.Time             `orm:"updated"`
	Concat    string                 `orm:"concat,virtual"`
	Ratio     float64                `orm:"ratio,virtual"`
	Coalesced int64                  `orm:"coalesced,virtual"`
	MaxTime   *time.Time             `orm:"max,virtual"`
	Content   string                 `orm:"content,virtual"`
	Article   *Article               `orm:"article"`
	ArticleU  *ArticleWithUserAuthor `orm:"article_u"`
	User      *User                  `orm:"user"`
	Profile   *Profile               `orm:"profile"`
	Matching  CommentMatch           `orm:"_matchingData"`
}

type Tag struct {
	orm.Entity
	ID               int64            `orm:"id"`
	Name             string           `orm:"name"`
	Created          *time.Time       `orm:"created"`
	Author           *Author          `orm:"author"`
	Authors          []Author         `orm:"authors"`
	Articles         []Article        `orm:"articles"`
	TopArticles      []Article        `orm:"top_articles"`
	SpecialTags      []SpecialTag     `orm:"special_tags"`
	TagsTranslations []TagTranslation `orm:"tags_translations"`
}

type TagWithSpecial struct {
	orm.Entity
	ID          int64        `orm:"id"`
	Name        string       `orm:"name"`
	Created     *time.Time   `orm:"created"`
	JoinData    *SpecialTag  `orm:"_joinData"`
	Author      *Author      `orm:"author"`
	TopArticles []Article    `orm:"top_articles"`
	SpecialTags []SpecialTag `orm:"special_tags"`
}

type TagPlain struct {
	orm.Entity
	ID       int64        `orm:"id"`
	Name     string       `orm:"name"`
	Created  *time.Time   `orm:"created"`
	JoinData *ArticlesTag `orm:"_joinData"`
	Authors  []Author     `orm:"authors"`
	Articles []Article    `orm:"articles"`
}

type ArticlesTag struct {
	orm.Entity
	ArticleID int64    `orm:"article_id"`
	TagID     int64    `orm:"tag_id"`
	Article   *Article `orm:"article"`
	Tag       *Tag     `orm:"tag"`
	Foo       *Tag     `orm:"foo"`
	Author    *Author  `orm:"author"`
}

type AuthorsTag struct {
	orm.Entity
	AuthorID int64 `orm:"author_id"`
	TagID    int64 `orm:"tag_id"`
}

type SpecialTag struct {
	orm.Entity
	ID              int64           `orm:"id"`
	ArticleID       int64           `orm:"article_id"`
	TagID           int64           `orm:"tag_id"`
	Highlighted     *bool           `orm:"highlighted"`
	HighlightedTime *time.Time      `orm:"highlighted_time"`
	AuthorID        *int64          `orm:"author_id"`
	Author          *Author         `orm:"author"`
	Article         *Article        `orm:"article"`
	Tag             *Tag            `orm:"tag"`
	TagS            *TagWithSpecial `orm:"tag_s"`
}

type FeaturedTag struct {
	orm.Entity
	TagID    int64 `orm:"tag_id"`
	Priority int64 `orm:"priority"`
	Tag      *Tag  `orm:"tag"`
}

type TagTranslation struct {
	orm.Entity
	ID     int64  `orm:"id"`
	Locale string `orm:"locale"`
	Name   string `orm:"name"`
}

type AuthorAliased struct {
	orm.Entity
	ID          int64  `orm:"id"`
	Name        string `orm:"name"`
	AliasedName string `orm:"aliased_name,virtual"`
}

type ArticleAliasedAuthor struct {
	orm.Entity
	ID       int64          `orm:"id"`
	AuthorID *int64         `orm:"author_id"`
	Title    string         `orm:"title"`
	Author   *AuthorAliased `orm:"author"`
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

func dtColType(driver string) string {
	if driver == "postgres" {
		return "TIMESTAMP"
	}
	return "DATETIME"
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

func seedRegressionDB(t *testing.T, kind, dsn string) (*database.Connection, string) {
	t.Helper()
	conn, name := ormdb.OpenDB(t, kind, dsn)
	pk := idColDDL(kind)
	dt := dtColType(kind)

	execDDL(t, conn,
		fmt.Sprintf(`CREATE TABLE users (id %s, username VARCHAR(255) DEFAULT '', password VARCHAR(255) DEFAULT '', created %s NULL, updated %s NULL)`, pk, dt, dt),
		fmt.Sprintf(`CREATE TABLE authors (id %s, name VARCHAR(255) NULL)`, pk),
		fmt.Sprintf(`CREATE TABLE profiles (id %s, first_name VARCHAR(255) DEFAULT '', last_name VARCHAR(255) DEFAULT '')`, pk),
		fmt.Sprintf(`CREATE TABLE articles (id %s, author_id INTEGER NULL, title VARCHAR(255) DEFAULT '', body TEXT, published VARCHAR(1) DEFAULT 'N')`, pk),
		fmt.Sprintf(`CREATE TABLE comments (id %s, article_id INTEGER NOT NULL, user_id INTEGER NOT NULL, comment TEXT, published VARCHAR(1) NULL DEFAULT 'Y', created %s NULL, updated %s NULL)`, pk, dt, dt),
		fmt.Sprintf(`CREATE TABLE tags (id %s, name VARCHAR(255) DEFAULT '', created %s NULL)`, pk, dt),
		`CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))`,
		`CREATE TABLE authors_tags (author_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (author_id, tag_id))`,
		fmt.Sprintf(`CREATE TABLE special_tags (id %s, article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, highlighted BOOLEAN NULL, highlighted_time %s NULL, author_id INTEGER NULL)`, pk, dt),
		`CREATE TABLE featured_tags (tag_id INTEGER NOT NULL, priority INTEGER NOT NULL, PRIMARY KEY (tag_id))`,
		`CREATE TABLE tags_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, name VARCHAR(255), PRIMARY KEY (id, locale))`,
		`CREATE TABLE articles_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, title VARCHAR(255), body TEXT, PRIMARY KEY (id, locale))`,
		fmt.Sprintf(`CREATE TABLE i18n (id %s, locale VARCHAR(6) NOT NULL, model VARCHAR(255) NOT NULL, foreign_key INTEGER NOT NULL, field VARCHAR(255) NOT NULL, content TEXT)`, pk),
	)

	execDDL(t, conn,
		`INSERT INTO users (id, username, password, created, updated) VALUES
			(1, 'mariano', 'pass', '2007-03-17 01:16:23', '2007-03-17 01:18:31'),
			(2, 'nate', 'pass', '2008-03-17 01:18:23', '2008-03-17 01:20:31'),
			(3, 'larry', 'pass', '2010-05-10 01:20:23', '2010-05-10 01:22:31'),
			(4, 'garrett', 'pass', '2012-06-10 01:22:23', '2012-06-10 01:24:31')`,
		`INSERT INTO authors (id, name) VALUES (1, 'mariano'), (2, 'nate'), (3, 'larry'), (4, 'garrett')`,
		`INSERT INTO profiles (id, first_name, last_name) VALUES (1, 'mariano', 'iglesias'), (2, 'larry', 'masters'), (3, 'nate', 'abele'), (4, 'garrett', 'woodworth')`,
		`INSERT INTO articles (id, author_id, title, body, published) VALUES
			(1, 1, 'First Article', 'First Article Body', 'Y'),
			(2, 3, 'Second Article', 'Second Article Body', 'Y'),
			(3, 1, 'Third Article', 'Third Article Body', 'Y')`,
		`INSERT INTO comments (id, article_id, user_id, comment, published, created, updated) VALUES
			(1, 1, 2, 'First Comment for First Article', 'Y', '2007-03-18 10:45:23', '2007-03-18 10:47:31'),
			(2, 1, 4, 'Second Comment for First Article', 'Y', '2007-03-18 10:47:23', '2007-03-18 10:49:31'),
			(3, 1, 1, 'Third Comment for First Article', 'Y', '2007-03-18 10:49:23', '2007-03-18 10:51:31'),
			(4, 1, 1, 'Fourth Comment for First Article', 'N', '2007-03-18 10:51:23', '2007-03-18 10:53:31'),
			(5, 2, 1, 'First Comment for Second Article', 'Y', '2007-03-18 10:53:23', '2007-03-18 10:55:31'),
			(6, 2, 2, 'Second Comment for Second Article', 'Y', '2007-03-18 10:55:23', '2007-03-18 10:57:31')`,
		`INSERT INTO tags (id, name, created) VALUES
			(1, 'tag1', '2016-01-01 00:00:00'),
			(2, 'tag2', '2016-01-01 00:00:00'),
			(3, 'tag3', '2016-01-01 00:00:00')`,
		`INSERT INTO articles_tags (article_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)`,
		`INSERT INTO authors_tags (author_id, tag_id) VALUES (3, 1), (3, 2), (1, 1), (1, 2)`,
		`INSERT INTO special_tags (id, article_id, tag_id, highlighted, highlighted_time, author_id) VALUES
			(1, 1, 3, FALSE, NULL, 1),
			(2, 2, 1, TRUE, '2014-06-01 10:10:00', 2)`,
		`INSERT INTO featured_tags (tag_id, priority) VALUES (1, 1), (2, 2)`,
		`INSERT INTO tags_translations (id, locale, name) VALUES
			(1, 'en_us', 'tag 1 translated into en_us'),
			(2, 'en_us', 'tag 2 translated into en_us')`,
		`INSERT INTO articles_translations (id, locale, title, body) VALUES
			(1, 'eng', 'Title #1', 'Content #1'),
			(2, 'eng', 'Title #2', 'Content #2'),
			(3, 'eng', 'Title #3', 'Content #3')`,
		`INSERT INTO i18n (locale, model, foreign_key, field, content) VALUES
			('eng', 'Articles', 1, 'title', 'Title #1'),
			('eng', 'Articles', 1, 'body', 'Content #1'),
			('eng', 'Articles', 2, 'title', 'Title #2'),
			('eng', 'Articles', 2, 'body', 'Content #2'),
			('eng', 'Articles', 3, 'title', 'Title #3'),
			('eng', 'Articles', 3, 'body', 'Content #3')`,
	)

	for _, tbl := range []string{"users", "authors", "profiles", "articles", "comments", "tags", "special_tags", "i18n"} {
		syncSeq(t, conn, kind, tbl)
	}
	return conn, name
}
