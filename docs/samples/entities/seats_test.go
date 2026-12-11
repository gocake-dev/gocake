package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestReassign saves seats by their composite key and reassigns one,
// leaving the seat with the same number in another row alone, on every
// database.
func TestReassign(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_seats_" + kind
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
		for _, s := range []Seat{{Row: "A", Number: 1, Holder: "ana"}, {Row: "B", Number: 1, Holder: "bo"}} {
			if ok, err := seats.Save(ctx, &s); !ok || err != nil {
				t.Fatalf("Save %+v = %v, %v", s, ok, err)
			}
		}
		seat, err := Reassign(ctx, seats, "A", 1, "cy")
		if err != nil || seat.Holder != "cy" {
			t.Fatalf("Reassign = %+v, %v", seat, err)
		}
		other, err := seats.Get(ctx, []any{"B", 1})
		if err != nil || other.Holder != "bo" {
			t.Errorf("B1 = %+v, %v; want bo's seat unchanged", other, err)
		}

		// A ticket for B1 finds bo's seat, not A1, which has the same
		// number: the join matches both columns.
		if _, err := conn.Execute(ctx, "CREATE TABLE tickets (id INTEGER NOT NULL PRIMARY KEY, seat_row VARCHAR(2) NOT NULL, seat_number INTEGER NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, "INSERT INTO tickets (id, seat_row, seat_number) VALUES (1, 'B', 1)"); err != nil {
			t.Fatal(err)
		}
		tickets := NewTicketsTable(name, seats)
		ticket, err := tickets.Find().Contain("Seats").First(ctx)
		if err != nil || ticket == nil || ticket.Seat == nil || ticket.Seat.Holder != "bo" {
			t.Errorf("ticket = %+v, %v; want bo's seat", ticket, err)
		}
	})
}
