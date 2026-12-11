package entities

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Performer is someone on the festival's bill, with the reviews visitors
// wrote about them.
type Performer struct {
	orm.Entity
	ID      int
	Name    string
	Reviews []Review
}

// Review is a visitor's review of a performer; a moderator approves it
// before it is shown.
type Review struct {
	orm.Entity
	ID          int
	PerformerID int
	Body        string
	Approved    bool
}

// NewPerformersTable builds the performers table. Its Reviews are the
// approved reviews only: the condition holds for every read and write
// made through the association, which it returns.
func NewPerformersTable(connection string) (*orm.Table[Performer], *orm.HasMany[Performer, Review]) {
	performers := orm.NewTable[Performer](orm.TableConfig{Alias: "Performers", Connection: connection})
	reviews := orm.NewTable[Review](orm.TableConfig{Alias: "Reviews", Connection: connection})
	approved := orm.AddHasMany(performers, "Reviews", reviews, orm.HasManyConfig{
		Conditions: map[string]any{"Reviews.approved": true},
	})
	return performers, approved
}

// Withdraw sends a performer's approved reviews back to moderation in one
// UPDATE and returns how many it changed; reviews still waiting are not
// the association's, so they are not counted.
func Withdraw(ctx context.Context, approved *orm.HasMany[Performer, Review], performer int) (int64, error) {
	return approved.UpdateAll(ctx, map[string]any{"approved": false}, map[string]any{"performer_id": performer})
}

// Move credits reviews to another performer: Link saves each with the
// performer's id in performer_id, in one transaction, and appends it to
// the performer's Reviews.
func Move(ctx context.Context, approved *orm.HasMany[Performer, Review], to *Performer, reviews []Review) (bool, error) {
	return approved.Link(ctx, to, reviews)
}

// TakeDown takes reviews off a performer. performer_id is NOT NULL, so
// Unlink deletes the rows instead of leaving them without a performer,
// and takes them out of the performer's Reviews.
func TakeDown(ctx context.Context, approved *orm.HasMany[Performer, Review], performer *Performer, reviews []Review) (bool, error) {
	return approved.Unlink(ctx, performer, reviews)
}
