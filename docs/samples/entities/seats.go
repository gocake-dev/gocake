package entities

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Seat is a seat of a festival's stage: the row and the number together
// name it, so the table's primary key has both columns.
type Seat struct {
	orm.Entity
	Row    string
	Number int
	Holder string
}

// NewSeatsTable builds the seats' table with its composite primary key.
func NewSeatsTable(connection string) *orm.Table[Seat] {
	return orm.NewTable[Seat](orm.TableConfig{
		Alias:      "Seats",
		Connection: connection,
		PrimaryKey: []string{"row", "number"},
	})
}

// Reassign gives the seat in row at number to holder: Get takes the key's
// values in the key's order, and Save updates the one row both match.
func Reassign(ctx context.Context, seats *orm.Table[Seat], row string, number int, holder string) (*Seat, error) {
	seat, err := seats.Get(ctx, []any{row, number})
	if err != nil {
		return nil, err
	}
	seat.Holder = holder
	seat.SetDirty("holder", true)
	if _, err := seats.Save(ctx, seat); err != nil {
		return nil, err
	}
	return seat, nil
}

// Ticket is a ticket for a seat, which it names by the seat's row and
// number: its foreign key has the two columns of the seat's key.
type Ticket struct {
	orm.Entity
	ID         int
	SeatRow    string
	SeatNumber int
	Seat       *Seat
}

// NewTicketsTable builds the tickets' table: each ticket belongs to the
// seat whose row and number its seat_row and seat_number hold.
func NewTicketsTable(connection string, seats *orm.Table[Seat]) *orm.Table[Ticket] {
	tickets := orm.NewTable[Ticket](orm.TableConfig{Alias: "Tickets", Connection: connection})
	orm.AddBelongsTo(tickets, "Seats", seats, orm.BelongsToConfig{
		ForeignKey: []string{"seat_row", "seat_number"},
	})
	return tickets
}
