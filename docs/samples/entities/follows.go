package entities

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Fan is a visitor who follows performers to hear about their shows.
type Fan struct {
	orm.Entity
	ID      int
	Name    string
	Follows []Performer
}

// NewFansTable builds the fans table, whose Follows are linked through
// the follows table (fan_id, performer_id).
func NewFansTable(connection string) (*orm.Table[Fan], *orm.BelongsToMany[Fan, Performer]) {
	fans := orm.NewTable[Fan](orm.TableConfig{Alias: "Fans", Connection: connection})
	performers := orm.NewTable[Performer](orm.TableConfig{Alias: "Performers", Connection: connection})
	follows := orm.AddBelongsToMany(fans, "Follows", performers, orm.BelongsToManyConfig{
		JoinTable: "follows", ForeignKey: "fan_id", TargetForeignKey: "performer_id",
	})
	return fans, follows
}

// Follow links a fan to performers that are already stored, without
// saving either: the missing follows rows are inserted in one
// transaction, and the performers are appended to the fan's Follows.
func Follow(ctx context.Context, follows *orm.BelongsToMany[Fan, Performer], fan *Fan, performers []Performer) (bool, error) {
	return follows.Link(ctx, fan, performers)
}

// Unfollow deletes the follows rows between a fan and performers and
// takes the performers out of the fan's Follows; the performers stay.
func Unfollow(ctx context.Context, follows *orm.BelongsToMany[Fan, Performer], fan *Fan, performers []Performer) (bool, error) {
	return follows.Unlink(ctx, fan, performers)
}

// FollowOnly makes performers the only ones a fan follows: the follows
// rows of the others are deleted, the missing ones inserted, and a
// performer that is not stored yet is saved first, in one transaction.
func FollowOnly(ctx context.Context, follows *orm.BelongsToMany[Fan, Performer], fan *Fan, performers []Performer) (bool, error) {
	return follows.ReplaceLinks(ctx, fan, performers)
}
