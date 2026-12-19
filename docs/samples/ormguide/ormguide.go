// Package ormguide holds tested samples for the ORM documentation pages
// (tables & saving, finding & querying, associations, and behaviors).
package ormguide

import (
	"context"
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// Author owns many articles and tracks how many it has published.
type Author struct {
	orm.Entity
	ID           int    `orm:"id"`
	Name         string `orm:"name"`
	ArticleCount int    `orm:"article_count"`
	Articles     []Article
}

// Article belongs to an author and has many tags through articles_tags.
type Article struct {
	orm.Entity
	ID        int       `orm:"id"`
	AuthorID  int       `orm:"author_id"`
	Title     string    `orm:"title"`
	Published bool      `orm:"published"`
	Created   time.Time `orm:"created"`
	Modified  time.Time `orm:"modified"`
	Author    *Author
	Tags      []Tag
}

// Accessible opens title, author_id, and published for request marshaling.
func (Article) Accessible() map[string]bool {
	return map[string]bool{
		"author_id": true,
		"title":     true,
		"published": true,
	}
}

// Tag is associated with many articles.
type Tag struct {
	orm.Entity
	ID   int    `orm:"id"`
	Name string `orm:"name"`
}

// Category is a nested-set node managed by TreeBehavior.
type Category struct {
	orm.Entity
	ID       int    `orm:"id"`
	ParentID *int   `orm:"parent_id"`
	Lft      int    `orm:"lft"`
	Rght     int    `orm:"rght"`
	Name     string `orm:"name"`
}

// NewTables builds Authors, Articles, Tags, and Categories tables on connName
// with associations and behaviors wired.
func NewTables(connName string) (*orm.Table[Author], *orm.Table[Article], *orm.Table[Tag], *orm.Table[Category]) {
	authors := orm.NewTable[Author](orm.TableConfig{
		Alias: "Authors", Table: "authors", Connection: connName,
	})
	articles := orm.NewTable[Article](orm.TableConfig{
		Alias: "Articles", Table: "articles", Connection: connName,
	})
	tags := orm.NewTable[Tag](orm.TableConfig{
		Alias: "Tags", Table: "tags", Connection: connName,
	})
	categories := orm.NewTable[Category](orm.TableConfig{
		Alias: "Categories", Table: "categories", Connection: connName,
	})

	orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{
		ForeignKey: []string{"author_id"},
		Property:   "articles",
		Dependent:  true,
	})
	orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{
		ForeignKey: []string{"author_id"},
		Property:   "author",
	})
	orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
		JoinTable:        "articles_tags",
		ForeignKey:       "article_id",
		TargetForeignKey: "tag_id",
		Property:         "tags",
	})

	articles.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	articles.AddBehavior("CounterCache", &orm.CounterCacheBehavior{
		Counters: map[string][]orm.Counter{
			"Authors": {{Field: "article_count"}},
		},
	})
	categories.AddBehavior("Tree", &orm.TreeBehavior{})

	return authors, articles, tags, categories
}

// CreateArticle marshals request data into a new Article and saves it.
func CreateArticle(ctx context.Context, articles *orm.Table[Article], data map[string]any) (*Article, error) {
	article, err := articles.NewEntity(ctx, data)
	if err != nil {
		return nil, err
	}
	if _, err := articles.Save(ctx, article); err != nil {
		return nil, err
	}
	return article, nil
}

// PublishArticle loads an existing article, mutates a Go field directly, and
// saves it; Table.Save detects the change automatically against its hydrated snapshot.
func PublishArticle(ctx context.Context, articles *orm.Table[Article], id int) (*Article, error) {
	article, err := articles.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	article.Published = true
	if _, err := articles.Save(ctx, article); err != nil {
		return nil, err
	}
	return article, nil
}

// CreateDraftArticle inserts a hand-built Article while explicitly writing
// zero-valued columns into NOT NULL columns that have no database default.
func CreateDraftArticle(ctx context.Context, articles *orm.Table[Article], authorID int) (*Article, error) {
	article := &Article{AuthorID: authorID, Title: "", Published: false}
	if err := articles.SaveOrFail(ctx, article, orm.WriteZero("title", "published")); err != nil {
		return nil, err
	}
	return article, nil
}

// PublishedWithAuthor queries published articles eager-loading their author and tags.
func PublishedWithAuthor(ctx context.Context, articles *orm.Table[Article]) ([]Article, error) {
	return articles.Find().
		Contain("Authors", "Tags").
		Where(map[string]any{"Articles.published": true}).
		OrderBy(map[string]string{"Articles.id": "ASC"}).
		All(ctx)
}

// LinkTag attaches an existing tag to an article via BelongsToMany.Link.
func LinkTag(ctx context.Context, articles *orm.Table[Article], article *Article, tag *Tag) error {
	raw, err := articles.GetAssociation("Tags")
	if err != nil {
		return err
	}
	assoc, ok := raw.(*orm.BelongsToMany[Article, Tag])
	if !ok {
		return nil
	}
	_, err = assoc.Link(ctx, article, []Tag{*tag})
	return err
}

// ChildNames queries all descendants of parentID using TreeBehavior's children finder.
func ChildNames(ctx context.Context, categories *orm.Table[Category], parentID int) ([]string, error) {
	rows, err := categories.Find().
		Find("children", orm.TreeChildrenOptions{For: parentID}).
		All(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, c := range rows {
		names[i] = c.Name
	}
	return names, nil
}
