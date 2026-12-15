package paging_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type tiedItem struct {
	ID     int    `orm:"id"`
	Status string `orm:"status"`
}

func TestPaginationDeterministicPrimaryKeyTieBreakerAllDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := fmt.Sprintf("paging_tie_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
		datasource.Drop(name)
		if err := datasource.SetConfig(name, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		raw, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		if _, err := conn.Execute(ctx, "CREATE TABLE tied_items (id INTEGER PRIMARY KEY, status VARCHAR(32) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 15; i++ {
			if _, err := conn.InsertQuery("tied_items").Insert("id", "status").Values(map[string]any{"id": i, "status": "open"}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
		}

		items := orm.NewTable[tiedItem](orm.TableConfig{Alias: "TiedItems", Table: "tied_items", Connection: name})

		// Paginate with non-unique order status DESC across 5 pages of 3 rows.
		// Primary key tie-breaker (TiedItems.id DESC) guarantees deterministic order 15..1 with zero duplicates/skips.
		settings := paging.Settings{
			Order: []paging.Order{{Field: "TiedItems.status", Direction: paging.Desc}},
			Limit: 3,
		}
		var seen []int
		for pageNum := 1; pageNum <= 5; pageNum++ {
			params, _ := url.ParseQuery(fmt.Sprintf("page=%d", pageNum))
			res, err := paging.Paginate(ctx, items.Find(), params, settings)
			if err != nil {
				t.Fatalf("page %d: %v", pageNum, err)
			}
			if pageNum == 1 {
				wantOrder := []paging.Order{
					{Field: "TiedItems.status", Direction: paging.Desc},
					{Field: "TiedItems.id", Direction: paging.Desc},
				}
				if !slices.Equal(res.PagingParams().CompleteSort, wantOrder) {
					t.Fatalf("CompleteSort = %+v, want %+v", res.PagingParams().CompleteSort, wantOrder)
				}
			}
			for _, it := range res.Items() {
				seen = append(seen, it.ID)
			}
		}

		want := []int{15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
		if !slices.Equal(seen, want) {
			t.Fatalf("seen IDs across pages = %v, want %v", seen, want)
		}
	})
}
