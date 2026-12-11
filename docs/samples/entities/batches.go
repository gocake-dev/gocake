package entities

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/orm"
)

// ImportSeats stores a whole seating plan or none of it: SaveManyOrFail
// saves the seats in one transaction, and when one is refused it says
// which, with the seat's validation errors in the message.
func ImportSeats(ctx context.Context, seats *orm.Table[Seat], plan []*Seat) error {
	err := seats.SaveManyOrFail(ctx, plan)
	var failed *orm.PersistenceFailedError
	if errors.As(err, &failed) {
		seat := failed.Entity.(*Seat)
		return fmt.Errorf("seat %s%d: %w", seat.Row, seat.Number, err)
	}
	return err
}

// ReleaseSeats frees seats together: DeleteManyOrFail deletes them in one
// transaction, and when one cannot be deleted none is, and the error
// names it.
func ReleaseSeats(ctx context.Context, seats *orm.Table[Seat], release []*Seat) error {
	return seats.DeleteManyOrFail(ctx, release)
}

// HoldSeat returns the seat row/number, adding it to the plan for holder
// when it is not there yet; a seat that exists keeps its holder.
// FindOrCreate finds and creates in one transaction, so the new seat
// gets the search values and NewData's holder.
func HoldSeat(ctx context.Context, seats *orm.Table[Seat], row string, number int, holder string) (*Seat, error) {
	return seats.FindOrCreate(ctx, map[string]any{"row": row, "number": number}, nil,
		orm.NewData(map[string]any{"holder": holder}))
}
