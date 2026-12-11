package containtest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A table associated with itself (categories belong to their parent
// category) is joined under the association's name, and a scope its
// beforeFind adds for the joined rows, written with the table's
// AliasField, must filter the parents, not the children: in CakePHP the
// target table's alias is the association's name, so AliasField names
// the joined alias. Otherwise the parent scope silently filters (or, on a
// LEFT join, fails to filter) the wrong rows.
func TestSelfJoinBeforeFindUsesAssociationAlias(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.SeedCategories(t, kind, dsn)
		categories := orm.NewTable[ormtest.Category](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: name})
		orm.AddBelongsTo(categories, "Parents", categories, orm.BelongsToConfig{ForeignKey: []string{"parent_id"}, Property: "parent"})
		categories.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Category], primary bool) error {
			if !primary {
				q.Where(map[string]any{categories.AliasField("name") + " !=": "Category 1"})
			}
			return nil
		})

		// Contain with the join strategy: a LEFT join, so every category
		// is found; those whose parent is "Category 1" have none.
		all, err := categories.Find().Contain("Parents").OrderByAsc("Categories.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		parents := map[int]string{}
		for _, c := range all {
			if c.Parent != nil {
				parents[c.ID] = c.Parent.Name
			}
		}
		want := map[int]string{6: "Category 3", 7: "Category 1.1", 8: "Category 1.1"}
		if len(all) != 8 || len(parents) != len(want) {
			t.Errorf("contain: %d categories, parents %v; want 8 categories, parents %v", len(all), parents, want)
		}
		for id, p := range want {
			if parents[id] != p {
				t.Errorf("contain: parent of %d = %q, want %q", id, parents[id], p)
			}
		}

		// InnerJoinWith and Matching keep only children of a visible parent.
		for _, join := range []string{"InnerJoinWith", "Matching"} {
			q := categories.Find()
			if join == "Matching" {
				q = q.Matching("Parents")
			} else {
				q = q.InnerJoinWith("Parents")
			}
			found, err := q.OrderByAsc("Categories.id").All(ctx)
			if err != nil {
				t.Fatalf("%s: %v", join, err)
			}
			var ids []int
			for _, c := range found {
				ids = append(ids, c.ID)
			}
			if !slices.Equal(ids, []int{6, 7, 8}) {
				t.Errorf("%s: ids %v, want [6 7 8]", join, ids)
			}
		}
	})
}
