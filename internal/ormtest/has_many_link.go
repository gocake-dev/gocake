package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// AuthorWithArticles reads an author of the proxy fixtures with its
// articles, ordered by id.
func AuthorWithArticles(t *testing.T, authors *orm.Table[ProxyAuthor], id int) *ProxyAuthor {
	t.Helper()
	author, err := authors.Find().ContainWithOptions("Articles", orm.ContainOptions{Sort: "Articles.id"}).
		Where(map[string]any{"Authors.id": id}).First(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return author
}

// ProxyArticleIDs returns the ids of articles in order.
func ProxyArticleIDs(articles []ProxyArticle) []int {
	ids := make([]int, len(articles))
	for i, a := range articles {
		ids[i] = a.ID
	}
	return ids
}
