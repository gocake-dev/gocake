package view_test

import (
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// Ports: View/Helper/PaginatorHelperTest::testSortLinksWithSortableFieldsDirection, View/Helper/PaginatorHelperTest::testSortLinksWithSortableFieldsLock, View/Helper/PaginatorHelperTest::testSortLinksExplicitOptionsOverrideSortableFields
// A sort link for a sortable key starts in the direction of the key's
// first field and is marked locked when that field is, so the links a
// template writes agree with what the paginator will do with them;
// options given to Sort still win.
func TestSortLinksWithSortableFields(t *testing.T) {
	sortable := func(fields ...paging.SortField) func(*paging.Params) {
		return func(p *paging.Params) {
			p.SortableFields = paging.NewSortableFields().Add("title", fields...).Add("newest", fields...)
		}
	}
	h := paginatorFor("/accounts/", articlesPage(sortable(paging.NewSortField("title", "desc", false))))
	if got, err := h.Sort("title"); err != nil || got != `<a href="/accounts/?sort=title&amp;direction=desc">Title</a>` {
		t.Errorf("default direction: %s, %v", got, err)
	}
	locked := sortable(paging.NewSortField("id", "desc", true))
	h = paginatorFor("/accounts/", articlesPage(func(p *paging.Params) { locked(p); p.Sort = "newest" }))
	if got, err := h.Sort("newest"); err != nil || got != `<a class="desc locked" href="/accounts/?sort=newest&amp;direction=desc">Newest</a>` {
		t.Errorf("locked: %s, %v", got, err)
	}
	h = paginatorFor("/accounts/", articlesPage(sortable(paging.NewSortField("title", "desc", true))))
	if got, err := h.Sort("title", "direction", "asc", "lock", false); err != nil || got != `<a href="/accounts/?sort=title&amp;direction=asc">Title</a>` {
		t.Errorf("explicit options: %s, %v", got, err)
	}
}
