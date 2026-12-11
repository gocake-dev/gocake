// Package pagination is the sample of the Pagination page: the sort keys
// of a list of articles.
package pagination

import (
	"context"
	"net/url"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// ArticleSorts are the sort keys of the article list: two columns as they
// are, the author's name from the joined Users table, a "newest" key over
// two fields that one link toggles, and a "ranked" key whose score always
// runs from the highest down.
func ArticleSorts() *paging.SortableFields {
	return paging.NewSortableFields().
		Add("title").
		Add("created").
		Add("author", paging.SortBy("Users.name")).
		Add("newest", paging.SortDesc("Articles.created"), paging.SortAsc("Articles.title")).
		Add("ranked", paging.SortDesc("Articles.score").Lock(), paging.SortBy("Articles.title"))
}

// ArticleSettings page the article list ten at a time. The default order
// names the "newest" key, so the page opens newest first and marks that
// link as the sort in effect until the reader picks another key.
func ArticleSettings() paging.Settings {
	return paging.Settings{
		Limit:          10,
		SortableFields: ArticleSorts(),
		Order:          []paging.Order{{Field: "newest", Direction: paging.Asc}},
	}
}

// LatestArticles pages the "latest articles" box that sits beside another
// list: five at a time, newest first, without counting them, so the box
// has previous and next links only. Its parameters are read under
// "latest" (?latest[page]=2), so the other list keeps its own page.
func LatestArticles[Q paging.Query[string, Q]](ctx context.Context, q Q, params url.Values) (*paging.PaginatedResultSet[string], error) {
	return paging.PaginateSimple(ctx, q, params, paging.Settings{
		Limit: 5,
		Scope: "latest",
		Order: []paging.Order{{Field: "Articles.created", Direction: paging.Desc}},
	})
}
