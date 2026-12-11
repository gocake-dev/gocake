package entities

import (
	"context"
	"errors"

	"github.com/gocake-dev/gocake/orm"
)

// Exhibition is an exhibition of paintings.
type Exhibition struct {
	orm.Entity
	ID        int
	Title     string
	Paintings []Painting
}

// Painting is a painting that hangs in many exhibitions.
type Painting struct {
	orm.Entity
	ID    int
	Title string
	// Hanging is the painting's row of exhibitions_paintings, when the
	// data it was built from had one.
	Hanging *Hanging `orm:"_joinData"`
}

// Hanging is a row of exhibitions_paintings: where an exhibition hangs a
// painting.
type Hanging struct {
	orm.Entity
	ID           int
	ExhibitionID int
	PaintingID   int
	Room         string
}

// NewExhibitionsTable builds the Exhibitions table; its paintings are
// linked through the exhibitions_paintings table, which has a table of
// its own.
func NewExhibitionsTable(connection string) *orm.Table[Exhibition] {
	t := orm.NewTable[Exhibition](orm.TableConfig{Alias: "Exhibitions", Connection: connection})
	paintings := orm.NewTable[Painting](orm.TableConfig{Alias: "Paintings", Connection: connection})
	hangings := orm.NewTable[Hanging](orm.TableConfig{Alias: "ExhibitionsPaintings", Table: "exhibitions_paintings", Connection: connection})
	orm.AddBelongsToMany(t, "Paintings", paintings, orm.BelongsToManyConfig{
		ForeignKey: "exhibition_id", TargetForeignKey: "painting_id", Through: hangings,
	})
	return t
}

// Hang builds an exhibition from a form whose paintings say, under
// _joinData, which room each hangs in; only the room is taken from it.
func Hang(ctx context.Context, exhibitions *orm.Table[Exhibition], form map[string]any) (*Exhibition, error) {
	return exhibitions.NewEntity(ctx, form, orm.AssociatedWith("Paintings._joinData", orm.Fields("room")))
}

// Rooms reads an exhibition with its paintings and returns the room each
// painting hangs in, from the junction row Contain puts in each painting.
func Rooms(ctx context.Context, exhibitions *orm.Table[Exhibition], id int) (map[string]string, error) {
	e, err := exhibitions.Find().Contain("Paintings").Where(map[string]any{"Exhibitions.id": id}).FirstOrFail(ctx)
	if err != nil {
		return nil, err
	}
	rooms := map[string]string{}
	for _, p := range e.Paintings {
		rooms[p.Title] = p.Hanging.Room
	}
	return rooms, nil
}

// Rehang moves a painting of an exhibition to another room: the room is
// merged into the junction row Contain read, and Save writes that row
// back to exhibitions_paintings.
func Rehang(ctx context.Context, exhibitions *orm.Table[Exhibition], id, painting int, room string) error {
	e, err := exhibitions.Find().Contain("Paintings").Where(map[string]any{"Exhibitions.id": id}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	rows := []any{}
	for _, p := range e.Paintings {
		row := map[string]any{"id": p.ID}
		if p.ID == painting {
			row["_joinData"] = map[string]any{"room": room}
		}
		rows = append(rows, row)
	}
	if err := exhibitions.PatchEntity(ctx, e, map[string]any{"paintings": rows}); err != nil {
		return err
	}
	saved, err := exhibitions.Save(ctx, e)
	if err == nil && !saved {
		err = errors.New("entities: the exhibition was not saved")
	}
	return err
}
