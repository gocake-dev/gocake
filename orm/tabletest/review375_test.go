package tabletest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Review 375: linking no targets is a successful no-op, as
// BelongsToMany::link with [] loops over nothing and returns true. Before
// the fix the junction lookup without Through built "tag_id IN ()" and
// Link returned the database layer's empty-list error, which a page that
// links the tags a user selected (possibly none) would answer with a 500.
func TestBelongsToManyLinkNoTargets(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{SaveStrategy: orm.SaveAppend})
		assoc := ormtest.MustBTM[ormtest.Post, ormtest.Tag](posts)
		post, err := posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		before := ormtest.JunctionCount(t, posts)
		if ok, err := assoc.Link(ctx, post, nil); err != nil || !ok {
			t.Fatalf("Link with no targets = %v, %v; want true, nil", ok, err)
		}
		if after := ormtest.JunctionCount(t, posts); after[1] != before[1] {
			t.Errorf("junction rows of post 1 = %d, want %d", after[1], before[1])
		}
	})
}
