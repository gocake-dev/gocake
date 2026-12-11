package pagination

import (
	"context"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
)

// articles is the Articles table as the paginator sees it.
type articles struct{}

func (articles) Alias() string { return "Articles" }
func (articles) HasField(f string) bool {
	return slices.Contains([]string{"id", "title", "created", "score"}, f)
}

// query records the order and limit the paginator gives it and returns
// its rows up to the limit.
type query struct {
	order []paging.Order
	limit int
	rows  []string
}

func (q *query) Repository() datasource.Repository { return articles{} }
func (q *query) OrderByAsc(f string) *query {
	q.order = append(q.order, paging.Order{Field: f, Direction: paging.Asc})
	return q
}
func (q *query) OrderByDesc(f string) *query {
	q.order = append(q.order, paging.Order{Field: f, Direction: paging.Desc})
	return q
}
func (q *query) Limit(n int) *query                 { q.limit = n; return q }
func (q *query) Offset(int) *query                  { return q }
func (q *query) Count(context.Context) (int, error) { return len(q.rows), nil }
func (q *query) All(context.Context) ([]string, error) {
	return q.rows[:min(q.limit, len(q.rows))], nil
}

// TestArticleSettings checks the orders the page says ArticleSettings
// gives: newest first by default, a requested key first with the default
// after it, and an undeclared key sorting nothing.
func TestArticleSettings(t *testing.T) {
	o := func(pairs ...string) []paging.Order {
		var out []paging.Order
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, paging.Order{Field: pairs[i], Direction: pairs[i+1]})
		}
		return out
	}
	for _, c := range []struct {
		query, sort string
		want        []paging.Order
	}{
		{"", "newest", o("Articles.created", "desc", "Articles.title", "asc")},
		{"sort=author&direction=desc", "author", o("Users.name", "desc", "Articles.created", "desc", "Articles.title", "asc")},
		{"sort=password", "", nil},
	} {
		params, _ := url.ParseQuery(c.query)
		q := &query{}
		r, err := paging.Paginate(context.Background(), q, params, ArticleSettings())
		if err != nil {
			t.Fatal(err)
		}
		if p := r.PagingParams(); p.Sort != c.sort || !reflect.DeepEqual(q.order, c.want) {
			t.Errorf("%q: sort %q, order %v; want %q, %v", c.query, p.Sort, q.order, c.sort, c.want)
		}
	}
}

// TestLatestArticles checks what the page says of LatestArticles: five
// to a page from one extra row, no count, and its own scoped parameters.
func TestLatestArticles(t *testing.T) {
	rows := []string{"a", "b", "c", "d", "e", "f"}
	params := url.Values{"page": {"9"}, "latest[limit]": {"2"}}
	q := &query{rows: rows}
	r, err := LatestArticles(context.Background(), q, params)
	if err != nil {
		t.Fatal(err)
	}
	p := r.PagingParams()
	if !slices.Equal(r.Items(), []string{"a", "b"}) || q.limit != 3 || !p.HasNextPage || p.CurrentPage != 1 ||
		p.TotalCount != 0 || p.PageCount != 0 || p.Scope != "latest" {
		t.Errorf("items %v, limit %d, params %+v", r.Items(), q.limit, p)
	}
	q = &query{rows: rows}
	if r, err = LatestArticles(context.Background(), q, nil); err != nil || len(r.Items()) != 5 || !r.HasNextPage() {
		t.Errorf("default page: %v, %v", r, err)
	}
	if want := []paging.Order{{Field: "Articles.created", Direction: paging.Desc}}; !reflect.DeepEqual(q.order, want) {
		t.Errorf("order %v", q.order)
	}
}
