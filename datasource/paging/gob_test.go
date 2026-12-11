package paging_test

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// Ports: Datasource/Paging/PaginatedResultSetTest::testSerialization
// PHP's serialize()/unserialize() is gob in Go: a page stored somewhere
// (a cache) and read back must keep its items and every paging parameter,
// sortable fields included, or the pagination links drawn from it change.
func TestPaginatedResultSetGobRoundTrip(t *testing.T) {
	params := paging.Params{
		Count: 3, TotalCount: 30, PerPage: 3, PageCount: 10, CurrentPage: 2, RequestedPage: 2,
		Start: 4, End: 6, HasPrevPage: true, HasNextPage: true,
		Sort: "title", Direction: "asc", Alias: "Articles", Scope: "a",
		CompleteSort:   []paging.Order{{Field: "Articles.title", Direction: "asc"}},
		SortableFields: paging.NewSortableFields().Add("title", paging.NewSortField("Articles.title", "DESC", true)),
	}
	in := paging.NewPaginatedResultSet([]string{"a", "b", "c"}, params)

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(in); err != nil {
		t.Fatal(err)
	}
	var out paging.PaginatedResultSet[string]
	if err := gob.NewDecoder(&buf).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Items(), in.Items()) {
		t.Errorf("items %v, want %v", out.Items(), in.Items())
	}
	if !reflect.DeepEqual(out.PagingParams(), in.PagingParams()) {
		t.Errorf("params %+v, want %+v", out.PagingParams(), in.PagingParams())
	}
	if fields, ok := out.PagingParams().SortableFields.Fields("title"); !ok || len(fields) != 1 || fields[0] != paging.NewSortField("Articles.title", "desc", true) {
		t.Errorf("sortable fields %v", fields)
	}
}
