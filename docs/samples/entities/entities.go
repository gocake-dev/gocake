// Package entities is the sample of the Entities page: an entity with a
// nullable column, a date without a time and a column type of the
// application's own.
package entities

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Concert is a row of the concerts table.
type Concert struct {
	orm.Entity
	ID    int
	Title string
	// Venue is NULL until one is booked.
	Venue sql.Null[string]
	// Day is a date without a time of day or a zone.
	Day database.Date
	// Doors is when the doors open; nil when not announced yet.
	Doors *database.TimeOfDay
	// Price is stored as a whole number of cents.
	Price Cents
	// Notes is stored but never shown in JSON.
	Notes string `json:"-"`
	// Support holds associated entities, not a column.
	Support []Band
}

// Band is a band playing at a concert.
type Band struct {
	orm.Entity
	ID        int
	ConcertID int
	Name      string
}

// Cents is an amount of money in cents. Value and Scan make it a column
// type: the ORM writes what Value returns and reads with Scan.
type Cents int64

// Value writes the amount as an integer.
func (c Cents) Value() (driver.Value, error) {
	return int64(c), nil
}

// Scan reads an integer column; NULL is no money at all.
func (c *Cents) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*c = 0
	case int64:
		*c = Cents(v)
	default:
		return fmt.Errorf("cents: cannot read %T", src)
	}
	return nil
}

// String formats the amount as "12.50".
func (c Cents) String() string {
	return fmt.Sprintf("%d.%02d", c/100, c%100)
}

// NewConcertsTable builds the Concerts table; a title is at most 40
// characters long, and a concert has many support bands.
func NewConcertsTable(connection string) *orm.Table[Concert] {
	t := orm.NewTable[Concert](orm.TableConfig{Alias: "Concerts", Connection: connection})
	t.SetValidator(orm.DefaultValidator, validation.NewValidator().MaxLength("title", 40))
	bands := orm.NewTable[Band](orm.TableConfig{Alias: "Bands", Connection: connection})
	orm.AddHasMany(t, "Support", bands, orm.HasManyConfig{Property: "support", ForeignKey: []string{"concert_id"}})
	return t
}

// Retitle patches a concert's title from a form and describes what
// happened: the old title when it changed, the rejected text when the
// validator refused it.
func Retitle(ctx context.Context, concerts *orm.Table[Concert], c *Concert, title string) (string, error) {
	if err := concerts.PatchEntity(ctx, c, map[string]any{"title": title}); err != nil {
		return "", err
	}
	if rejected := c.InvalidField("title"); rejected != nil {
		return fmt.Sprintf("kept %q, rejected %q", c.Title, rejected), nil
	}
	if !c.HasOriginal("title") {
		return "unchanged", nil
	}
	before, _ := orm.Original(c, "title")
	return fmt.Sprintf("renamed %q to %q", before, c.Title), nil
}

// Missing lists what a concert's announcement still lacks: each field
// without a value, then the name errors of each support band by its
// position, as a form shows them beside "support.0.name".
func Missing(c *Concert) []string {
	var out []string
	for _, field := range []string{"title", "venue", "doors", "support"} {
		if !orm.HasValue(c, field) {
			out = append(out, field)
		}
	}
	for i := range c.Support {
		path := fmt.Sprintf("support.%d.name", i)
		for _, msg := range orm.FieldErrorsAt(c, path).Messages() {
			out = append(out, path+": "+msg)
		}
	}
	return out
}

// Announce closes an announced concert's venue to the public edit form,
// applies the form, and returns the concert as plain data for the
// listings feed: the hidden notes are left out and each support band
// becomes a map of its own.
func Announce(ctx context.Context, concerts *orm.Table[Concert], c *Concert, form map[string]any) (map[string]any, error) {
	c.SetAccess(false, "venue")
	if err := concerts.PatchEntity(ctx, c, form); err != nil {
		return nil, err
	}
	return orm.ToArray(c), nil
}

// EditTitles applies a form that edits the titles of several concerts at
// once: each row is matched to the concert with its id, and only the
// title is taken from it, whatever else the rows carry.
func EditTitles(ctx context.Context, concerts *orm.Table[Concert], stored []*Concert, rows []any) ([]*Concert, error) {
	return concerts.PatchEntities(ctx, stored, rows, orm.Fields("title"))
}

// Rebill applies a form that edits a concert's support bands: a row with
// the id of a band the concert holds renames that band, a row without an
// id adds one, and only the names are taken from the rows.
func Rebill(ctx context.Context, concerts *orm.Table[Concert], c *Concert, form map[string]any) error {
	return concerts.PatchEntity(ctx, c, form, orm.Fields("support"), orm.AssociatedWith("Support", orm.Fields("name")))
}
