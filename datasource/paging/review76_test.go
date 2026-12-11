package paging_test

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

func TestRev76FloatOverflowClamped(t *testing.T) {
	// Finite out-of-range float strings clamp to int bounds (PHP's zend_dval_to_lval_cap).
	_, q, err := paginate(t, postsRepo, 3, "page=1e30", paging.Settings{})
	var oob *paging.PageOutOfBoundsError
	if !errors.As(err, &oob) || oob.RequestedPage != math.MaxInt || oob.StatusCode() != 404 || q.offset != math.MaxInt {
		t.Fatalf("page=1e30: err=%v oob=%+v offset=%d", err, oob, q.offset)
	}

	p, q := mustPaginate(t, postsRepo, 3, "limit=1e30", paging.Settings{MaxLimit: 50})
	if p.PerPage != 50 || q.limit != 50 {
		t.Fatalf("limit=1e30: perPage=%d queryLimit=%d, want 50", p.PerPage, q.limit)
	}

	// Negative out-of-range float clamps to MinInt, then clamped to 1 by page/limit bounds.
	p, q = mustPaginate(t, postsRepo, 3, "page=-1e30&limit=-1e30", paging.Settings{MaxLimit: 50})
	if p.CurrentPage != 1 || p.PerPage != 1 || q.limit != 1 {
		t.Fatalf("negative overflow: page=%d perPage=%d limit=%d", p.CurrentPage, p.PerPage, q.limit)
	}

	// Overflowing float64 to +Inf gives 0 (clamped to 1).
	p, _ = mustPaginate(t, postsRepo, 3, "page=1e400&limit=1e400", paging.Settings{MaxLimit: 50})
	if p.CurrentPage != 1 || p.PerPage != 1 {
		t.Fatalf("inf float: page=%d perPage=%d, want 1, 1", p.CurrentPage, p.PerPage)
	}
}

func TestRev76RepeatedParamsTakeLastValue(t *testing.T) {
	p, q := mustPaginate(t, postsRepo, 50, "page=2&page=5&limit=3&limit=4&sort=title&sort=body&direction=asc&direction=desc", paging.Settings{})
	if p.CurrentPage != 5 || p.PerPage != 4 || p.Sort != "body" || p.Direction != "desc" {
		t.Fatalf("params = %+v, want page=5 perPage=4 sort=body direction=desc", p)
	}
	if q.offset != 16 || q.limit != 4 || !reflect.DeepEqual(q.order, []paging.Order{{Field: "PaginatorPosts.body", Direction: "desc"}}) {
		t.Fatalf("query = offset:%d limit:%d order:%v", q.offset, q.limit, q.order)
	}
}

func TestRev76AllowedParametersPerCallAndSortDescDefault(t *testing.T) {
	// Settings.AllowedParameters is read per call in gocake.
	p1, _ := mustPaginate(t, postsRepo, 50, "page=2&limit=5", paging.Settings{AllowedParameters: []string{"page"}})
	if p1.CurrentPage != 2 || p1.PerPage != 20 {
		t.Fatalf("per-call allowed [page]: page=%d perPage=%d", p1.CurrentPage, p1.PerPage)
	}
	p2, _ := mustPaginate(t, postsRepo, 50, "page=2&limit=5", paging.Settings{AllowedParameters: []string{"limit"}})
	if p2.CurrentPage != 1 || p2.PerPage != 5 {
		t.Fatalf("per-call allowed [limit]: page=%d perPage=%d", p2.CurrentPage, p2.PerPage)
	}

	// SortDesc stores a SortField with DefaultDirection == "desc".
	sf := paging.NewSortableFields().Add("newest", paging.SortDesc("published"))
	p3, _ := mustPaginate(t, postsRepo, 3, "", paging.Settings{SortableFields: sf})
	fields, ok := p3.SortableFields.Fields("newest")
	if !ok || len(fields) != 1 || fields[0].DefaultDirection() != paging.Desc {
		t.Fatalf("Fields(newest) = %v, %v", fields, ok)
	}
}

func TestRev76NewSortFieldRejectsInvalidDirection(t *testing.T) {
	// Valid directions succeed (case-insensitive).
	for _, dir := range []string{"", "asc", "ASC", "desc", "Desc"} {
		_ = paging.NewSortField("title", dir, false)
	}

	for _, bad := range []string{"sideways", "ascending", "DESC ", " asc"} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("NewSortField(%q) did not panic", bad)
				}
			}()
			_ = paging.NewSortField("title", bad, false)
		}()
	}
}

func TestRev76EmptySortPreservesDefaultAndRejectedSort(t *testing.T) {
	def := []paging.Order{{Field: "PaginatorPosts.id", Direction: "desc"}}

	// Empty ?sort= must not hide the default sort.
	p, q := mustPaginate(t, postsRepo, 3, "sort=", paging.Settings{Order: def})
	if p.Sort != "PaginatorPosts.id" || p.Direction != "desc" {
		t.Errorf("empty sort without SortableFields: sort=%q dir=%q, want PaginatorPosts.id desc", p.Sort, p.Direction)
	}
	if !reflect.DeepEqual(q.order, []paging.Order{{Field: "PaginatorPosts.id", Direction: "desc"}}) {
		t.Errorf("empty sort query order = %v", q.order)
	}

	// Empty ?sort= with SortableFields also keeps the default sort.
	sf := paging.NewSortableFields().Add("newest", paging.SortDesc("published"))
	p, q = mustPaginate(t, postsRepo, 3, "sort=", paging.Settings{
		SortableFields: sf,
		Order:          []paging.Order{{Field: "newest", Direction: "asc"}},
	})
	if p.Sort != "newest" || p.Direction != "asc" {
		t.Errorf("empty sort with SortableFields: sort=%q dir=%q, want newest asc", p.Sort, p.Direction)
	}
	if !reflect.DeepEqual(q.order, []paging.Order{{Field: "PaginatorPosts.published", Direction: "desc"}}) {
		t.Errorf("empty sort with SortableFields query order = %v", q.order)
	}

	// A rejected sort key under SortableFields clears Params.Sort and order.
	p, q = mustPaginate(t, postsRepo, 3, "sort=unknown", paging.Settings{SortableFields: sf, Order: def})
	if p.Sort != "" || p.Direction != "" || len(q.order) != 0 {
		t.Errorf("rejected sortable key: sort=%q dir=%q order=%v", p.Sort, p.Direction, q.order)
	}
}

func TestRev76ParamsSortableFieldsIsolatedFromSettings(t *testing.T) {
	shared := paging.NewSortableFields().Add("newest", paging.SortDesc("published"))
	settings := paging.Settings{SortableFields: shared}

	r, _, err := paginate(t, postsRepo, 3, "sort=newest", settings)
	if err != nil {
		t.Fatal(err)
	}
	p1 := r.PagingParams()
	p1.SortableFields.Add("injected", paging.SortAsc("id"))

	// Neither shared Settings nor subsequent PagingParams() calls observe the mutation.
	if _, ok := shared.Fields("injected"); ok {
		t.Fatal("mutating Params.SortableFields mutated Settings.SortableFields")
	}
	if _, ok := r.PagingParams().SortableFields.Fields("injected"); ok {
		t.Fatal("mutating Params.SortableFields mutated PaginatedResultSet's stored params")
	}

	// Concurrent paginate + mutate on returned Params must be race-free under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _, err := paginate(t, postsRepo, 3, "sort=newest", settings)
			if err != nil {
				t.Errorf("paginate error: %v", err)
				return
			}
			res.PagingParams().SortableFields.Add("tmp", paging.SortAsc("title"))
		}()
	}
	wg.Wait()
	if _, ok := shared.Fields("tmp"); ok {
		t.Fatal("concurrent mutations leaked into shared Settings.SortableFields")
	}
}
