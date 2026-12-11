package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// seedReviews makes the performers and reviews tables on the database of
// dsn and returns the tables of the sample on them.
func seedReviews(t *testing.T, kind, dsn string) (*orm.Table[Performer], *orm.HasMany[Performer, Review]) {
	t.Helper()
	ctx := context.Background()
	name := "entities_reviews_" + kind + "_" + t.Name()
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	yes, no := "TRUE", "FALSE"
	if kind == "sqlite" {
		yes, no = "1", "0"
	}
	for _, stmt := range []string{
		"CREATE TABLE performers (id INTEGER PRIMARY KEY, name VARCHAR(20))",
		"INSERT INTO performers VALUES (1, 'The Lanterns'), (2, 'Mira')",
		"CREATE TABLE reviews (id INTEGER PRIMARY KEY, performer_id INTEGER NOT NULL, body VARCHAR(50), approved BOOLEAN NOT NULL)",
		"INSERT INTO reviews VALUES (1, 1, 'Loved it', " + yes + "), (2, 1, 'Too short', " + no + "), (3, 1, 'Encore!', " + yes + "), (4, 2, 'Lovely', " + yes + ")",
	} {
		if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return NewPerformersTable(name)
}

// TestWithdraw reads a performer's approved reviews only and sends them
// back to moderation through the association, on every database.
func TestWithdraw(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		performers, approved := seedReviews(t, kind, dsn)
		lanterns, err := performers.Find().Where(map[string]any{"Performers.id": 1}).Contain("Reviews").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(lanterns.Reviews) != 2 {
			t.Fatalf("reviews %+v, want the 2 approved", lanterns.Reviews)
		}
		n, err := Withdraw(ctx, approved, 1)
		if err != nil || n != 2 {
			t.Fatalf("Withdraw = %d, %v; want 2", n, err)
		}
		left, err := approved.Find().Count(ctx)
		if err != nil || left != 1 {
			t.Fatalf("%d approved reviews left (%v), want Mira's", left, err)
		}
	})
}

// TestMoveAndTakeDown moves a review to another performer, then takes
// one of that performer's reviews down, on every database.
func TestMoveAndTakeDown(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		performers, approved := seedReviews(t, kind, dsn)
		lanterns, err := performers.Find().Where(map[string]any{"Performers.id": 1}).Contain("Reviews").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mira, err := performers.Find().Where(map[string]any{"Performers.id": 2}).Contain("Reviews").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := Move(ctx, approved, mira, lanterns.Reviews[:1]); err != nil || !ok {
			t.Fatalf("Move = %v, %v", ok, err)
		}
		if len(mira.Reviews) != 2 {
			t.Fatalf("Mira's reviews %+v, want 2", mira.Reviews)
		}
		if n, err := approved.Find().Where(map[string]any{"performer_id": 2}).Count(ctx); err != nil || n != 2 {
			t.Fatalf("%d approved reviews of Mira's stored (%v), want 2", n, err)
		}
		if ok, err := TakeDown(ctx, approved, mira, mira.Reviews[1:]); err != nil || !ok {
			t.Fatalf("TakeDown = %v, %v", ok, err)
		}
		if n, err := approved.Find().Where(map[string]any{"performer_id": 2}).Count(ctx); err != nil || n != 1 || len(mira.Reviews) != 1 {
			t.Fatalf("%d of Mira's reviews stored (%v), %d held, want 1 and 1", n, err, len(mira.Reviews))
		}
	})
}
