package entities

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// TestImportSeats saves a plan whole, and refuses a plan with an invalid
// seat without saving any of it, naming the seat, on every database.
func TestImportSeats(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_batches_" + kind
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
		conn := c.(*database.Connection)
		stmt := "CREATE TABLE seats (" + conn.QuoteIdentifier("row") + " VARCHAR(2) NOT NULL, " + conn.QuoteIdentifier("number") + " INTEGER NOT NULL, holder VARCHAR(20), PRIMARY KEY (" + conn.QuoteIdentifier("row") + ", " + conn.QuoteIdentifier("number") + "))"
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
		seats := NewSeatsTable(name)
		if err := ImportSeats(ctx, seats, []*Seat{{Row: "A", Number: 1, Holder: "ana"}, {Row: "A", Number: 2}}); err != nil {
			t.Fatal(err)
		}
		bad := &Seat{Row: "C", Number: 2}
		bad.SetFieldErrors("holder", validation.FieldErrors{{Rule: "maxLength", Message: "too long"}}, false)
		err = ImportSeats(ctx, seats, []*Seat{{Row: "C", Number: 1}, bad})
		if err == nil || !strings.Contains(err.Error(), `seat C2: entity saveMany failure: found the following errors (holder.maxLength: "too long")`) {
			t.Fatalf("ImportSeats = %v", err)
		}
		if n, err := seats.Find().Count(ctx); err != nil || n != 2 {
			t.Errorf("%d seats (%v), want the first plan's 2", n, err)
		}
		stored, err := seats.Find().All(ctx)
		if err != nil || len(stored) != 2 {
			t.Fatal(len(stored), err)
		}
		held, err := HoldSeat(ctx, seats, "B", 7, "eve")
		if err != nil || held.Holder != "eve" {
			t.Fatalf("HoldSeat of a new seat = %+v, %v", held, err)
		}
		again, err := HoldSeat(ctx, seats, "B", 7, "joe")
		if err != nil || again.Holder != "eve" {
			t.Fatalf("HoldSeat of a held seat = %+v, %v", again, err)
		}
		if _, err := seats.Delete(ctx, again); err != nil {
			t.Fatal(err)
		}
		ghost := &Seat{Row: "Z", Number: 9}
		err = ReleaseSeats(ctx, seats, []*Seat{&stored[0], ghost})
		var failed *orm.PersistenceFailedError
		if !errors.As(err, &failed) || failed.Entity != ghost {
			t.Fatalf("ReleaseSeats with a new seat = %v", err)
		}
		if n, _ := seats.Find().Count(ctx); n != 2 {
			t.Errorf("%d seats after a refused release, want 2", n)
		}
		if err := ReleaseSeats(ctx, seats, []*Seat{&stored[0], &stored[1]}); err != nil {
			t.Fatal(err)
		}
		if n, _ := seats.Find().Count(ctx); n != 0 {
			t.Errorf("%d seats after the release, want 0", n)
		}
	})
}
