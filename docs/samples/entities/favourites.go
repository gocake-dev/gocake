package entities

import "github.com/gocake-dev/gocake/orm"

// Visitor is someone with a festival account, who marks performers as
// favourites and stars the ones they must not miss.
type Visitor struct {
	orm.Entity
	ID         int
	Name       string
	Performers []Performer
}

// NewVisitorsTable builds the visitors table. A visitor's Performers are
// the favourites they starred: the condition names the junction, so it
// joins the favourites table wherever the performers are read, and saving
// a visitor's list leaves the favourites without a star alone.
func NewVisitorsTable(connection string) (*orm.Table[Visitor], *orm.BelongsToMany[Visitor, Performer]) {
	visitors := orm.NewTable[Visitor](orm.TableConfig{Alias: "Visitors", Connection: connection})
	performers := orm.NewTable[Performer](orm.TableConfig{Alias: "Performers", Connection: connection})
	starred := orm.AddBelongsToMany(visitors, "Performers", performers, orm.BelongsToManyConfig{
		JoinTable: "favourites", ForeignKey: "visitor_id", TargetForeignKey: "performer_id",
		Conditions: map[string]any{"Favourites.starred": true},
	})
	return visitors, starred
}
