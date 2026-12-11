package entities

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Festival is a festival with acts that play at many festivals.
type Festival struct {
	orm.Entity
	ID   int
	Name string
	Acts []Act
}

// Act is a band or artist on a festival's bill.
type Act struct {
	orm.Entity
	ID   int
	Name string
}

// NewFestivalsTable builds the Festivals table; its acts are linked
// through the acts_festivals table.
func NewFestivalsTable(connection string) *orm.Table[Festival] {
	t := orm.NewTable[Festival](orm.TableConfig{Alias: "Festivals", Connection: connection})
	acts := orm.NewTable[Act](orm.TableConfig{Alias: "Acts", Connection: connection})
	orm.AddBelongsToMany(t, "Acts", acts, orm.BelongsToManyConfig{ForeignKey: "festival_id", TargetForeignKey: "act_id"})
	return t
}

// Lineup builds a festival from a form whose acts are rows: a row with
// the id of a stored act books that act, a row without an id is a new
// act, and a row with an id nobody has is ignored.
func Lineup(ctx context.Context, festivals *orm.Table[Festival], form map[string]any) (*Festival, error) {
	return festivals.NewEntity(ctx, form)
}

// Book applies a form that picks which stored acts play a festival: only
// "_ids" is read, so rows the form sends beside them can neither rename
// an act nor create one.
func Book(ctx context.Context, festivals *orm.Table[Festival], f *Festival, form map[string]any) error {
	return festivals.PatchEntity(ctx, f, form, orm.AssociatedWith("Acts", orm.OnlyIDs()))
}
