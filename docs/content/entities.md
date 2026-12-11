---
title: "Entities"
linkTitle: "Entities"
group: "ORM"
weight: 5
description: "A row is a plain Go struct: which fields are columns, how NULL and dates are held, and how a type of your own becomes a column."
---

An entity is one row of a table, held in a struct of your own. Package
`github.com/gocake-dev/gocake/orm` reads rows into it, and writes
its fields back when a table saves it. There is no generic entity
class and no array access: the struct's fields are the columns.

| CakePHP | gocake |
|---|---|
| `class Article extends Entity` | `type Article struct { orm.Entity; ... }` |
| `$article->title` | `article.Title` |
| a column the schema reports | an exported field, named in snake case (`UserID` is `user_id`) or by an `orm:"name"` tag |
| `protected array $_hidden = ['password']` | `json:"-"` on the field |
| a virtual field | a field tagged `orm:"name,virtual"`: set from request data, never stored |
| `$article->tags` (associated data) | a field holding a struct, a pointer to one or a slice of either |
| `null` in a column | a pointer field (nil) or `sql.Null[T]` |
| `Cake\I18n\Date`, `Cake\I18n\Time` | `database.Date`, `database.TimeOfDay` |
| a custom database type class | a Go type with `Value` and `Scan` methods |
| `$article->getOriginal('title')` | `orm.Original(article, "title")` |
| `$article->getInvalid()` | `article.Invalid()` |
| `$article->setAccess('venue', false)` | `article.SetAccess(false, "venue")` |
| `$article->toArray()` | `orm.ToArray(article)` |

Embedding `orm.Entity` gives the struct what CakePHP's entity keeps
besides its fields: validation errors and the fields that changed. It
has no exported fields, so it adds nothing to the columns or to JSON.

## Columns and associations

Each exported field is a column unless it is tagged `orm:"-"`, is
virtual, or holds associated entities. A field whose type is a struct
(or a pointer to one, or a slice of either) holds associated entities,
with one exception: a value type. `time.Time`, and every type
`database/sql` reads with a `Scan` method or writes with a `Value`
method, is a column, whatever its kind. That is what makes the fields
below columns although they are structs:

```go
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
```

`Support` is filled only when a query contains the association that
loads it; see the table's associations.

### Composite primary keys

A table's primary key is the `id` column unless `TableConfig.PrimaryKey`
names others. With several columns, `Get` takes the key's values in the
key's order, and `Save` and `Delete` match the row by every one of them:

```go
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
```

An entity is new while any key column is zero. A new entity is inserted
with the key columns it has; a column it lacks must be one the database
numbers (an auto-increment or serial column, which SQLite does not allow
in a composite key), or `Save` fails without writing anything. The ORM
makes no ids for a composite key.

An entity built in code with its key set (an imported row, a natural
key) may or may not have a row yet, so `Save` first asks the database
whether a row has that key: it updates that row, or inserts one with the
key. When the caller knows the row is new, `orm.CheckExisting(false)`
skips the question and inserts. An entity that was read or saved is
updated without asking.

An association's `ForeignKey` and `BindingKey` are lists of columns, so
a belongsTo, hasOne or hasMany can refer to a composite key: the foreign
key names one column for each key column, in the key's order, and joins,
contained queries, saves and dependent deletes match every pair:

```go
// NewTicketsTable builds the tickets' table: each ticket belongs to the
// seat whose row and number its seat_row and seat_number hold.
func NewTicketsTable(connection string, seats *orm.Table[Seat]) *orm.Table[Ticket] {
	tickets := orm.NewTable[Ticket](orm.TableConfig{Alias: "Tickets", Connection: connection})
	orm.AddBelongsTo(tickets, "Seats", seats, orm.BelongsToConfig{
		ForeignKey: []string{"seat_row", "seat_number"},
	})
	return tickets
}
```

A foreign key with another number of columns than the key it refers to
(the one-column default against a composite key, say) panics when the
association is added. A belongsToMany still needs one-column keys on
both sides, and a scaffold a one-column key and association keys.

A belongsToMany's junction usually holds the primary keys of both
sides. `BelongsToManyConfig.BindingKey` names another column of the
source for `ForeignKey` to hold; Contain, the join calls, saves and
`Link` then read and write that column:

```go
// NewGenresTable builds the genres table. The junction performer_genres
// holds a genre's code in genre_code, so BindingKey names the column of
// genres that ForeignKey refers to.
func NewGenresTable(connection string) (*orm.Table[Genre], *orm.BelongsToMany[Genre, Performer]) {
	genres := orm.NewTable[Genre](orm.TableConfig{Alias: "Genres", Connection: connection})
	performers := orm.NewTable[Performer](orm.TableConfig{Alias: "Performers", Connection: connection})
	byCode := orm.AddBelongsToMany(genres, "Performers", performers, orm.BelongsToManyConfig{
		JoinTable: "performer_genres", ForeignKey: "genre_code", BindingKey: "code",
	})
	return genres, byCode
}
```

On the target's side the column comes from the junction table: when
`Through` has a belongsTo association named like the target, the
junction's `TargetForeignKey` refers to that association's `BindingKey`
(otherwise to the target's primary key). Such an association with
another foreign key than `TargetForeignKey`, or of another table, panics
when the belongsToMany is added.

### A table's associations

`Table.Associations()` returns the table's associations as an
`*orm.AssociationCollection`: `Get` and `Has` look one up by its exact
name ("Stages", never "stages"), `Keys` lists the names in the order
they were added, `GetByProperty` finds the association that fills an
entity field, `GetByType("BelongsTo")` selects by kind, and `All`
iterates over them by name. `Table.GetAssociation("Stages.Slots")`
follows a dotted path from table to table. A name given to `AddBelongsTo`
and the others with a plugin prefix ("Festival.Stages") is registered
without it.

An association does not change once it is added. The value `AddBelongsTo`
and the others return has `Source()` and `Target()`, the two tables, and
`Config()`, the configuration it was given with every default filled in:
the foreign and binding keys, the property, the strategy and join type,
the conditions and the finder (`"all"` when none was named).

```go
// AssociationsByProperty maps the entity property of each of the table's
// associations to the association's name ("stage" to "Stages"): what a
// generic page (an export, a form) needs to tell associated data apart
// from columns.
func AssociationsByProperty[E any](table *orm.Table[E]) map[string]string {
	out := map[string]string{}
	for name, a := range table.Associations().All() {
		out[a.Property()] = name
	}
	return out
}
```

### Saving some associations only

`Save` saves every association whose property is dirty, and each
associated entity with its own associations. `orm.SaveAssociated` names
the ones to save instead: `SaveAssociated("Stages")` saves the stage
with its associations, `SaveAssociated("Stages.Slots")` saves the stage
with its slots only, and `SaveAssociated()` saves none, so that only the
entity's own validation errors stop the save. `orm.SaveAssociatedWith`
gives one association options of its own, as in
`SaveAssociatedWith("Stages", orm.SaveAssociated())`. A name the table
has no association for makes `Save` fail with `orm.ErrUnknownAssociation`
and write nothing.

```go
// SaveSlotOnly saves the slot's own columns and none of its
// associations, even when the stage it holds was changed: a form editing
// one slot cannot create or rename a stage through it.
func SaveSlotOnly(ctx context.Context, slots *orm.Table[Slot], slot *Slot) (bool, error) {
	return slots.Save(ctx, slot, orm.SaveAssociated())
}
```

### Saving several entities at once

`SaveMany` saves a list of entities in one transaction, each as `Save`
would, and returns false when one of them cannot be saved; the rows
already written are then rolled back and every entity is as it was
before, new ones without a key, so the list can be corrected and saved
again. The `Model.afterSaveCommit` listeners run for each entity once
the whole list is committed, and see it still dirty. `SaveManyOrFail`
returns an `*orm.PersistenceFailedError` instead of false, naming the
entity that failed, and `SaveOrFail` does the same for one entity; the
error's message lists the entity's validation errors:

```go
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
```

`DeleteMany` and `DeleteManyOrFail` do the same for deletes: the list is
deleted in one transaction, the first entity that cannot be deleted (a
new one, a broken delete rule, a row already gone) stops it and undoes
the deletes before it, and `Model.afterDeleteCommit` runs for each entity
after the commit. With `orm.Atomic(false)` there is no transaction, and
the rows deleted before a failure stay deleted.

```go
// ReleaseSeats frees seats together: DeleteManyOrFail deletes them in one
// transaction, and when one cannot be deleted none is, and the error
// names it.
func ReleaseSeats(ctx context.Context, seats *orm.Table[Seat], release []*Seat) error {
	return seats.DeleteManyOrFail(ctx, release)
}
```

`FindOrCreate` returns the first row matching a set of conditions, or
creates it: the new entity gets the conditions as its values, then
whatever `orm.NewData` adds and the optional fill callback sets, and is
saved. The find and the save share one transaction (none with
`orm.Atomic(false)`); a new entity that cannot be saved is an
`*orm.PersistenceFailedError` with the operation `findOrCreate`.
`FindOrCreateQuery` searches with a query instead of a map;
`orm.NoDefaults()` leaves the conditions out of the new entity.

```go
// HoldSeat returns the seat row/number, adding it to the plan for holder
// when it is not there yet; a seat that exists keeps its holder.
// FindOrCreate finds and creates in one transaction, so the new seat
// gets the search values and NewData's holder.
func HoldSeat(ctx context.Context, seats *orm.Table[Seat], row string, number int, holder string) (*Seat, error) {
	return seats.FindOrCreate(ctx, map[string]any{"row": row, "number": number}, nil,
		orm.NewData(map[string]any{"holder": holder}))
}
```

## NULL

A column that may be NULL needs a field that can say so. Two kinds do:

- A pointer: `*string`, `*int`, `*time.Time`, `*database.TimeOfDay`.
  NULL reads as nil, and nil is written as NULL.
- `sql.Null[T]`: NULL reads as `Valid: false`, and a value that is not
  valid is written as NULL. It reads and writes through `Scan` and
  `Value` like any other value type.

A plain `string` or `int` reads NULL as its zero value, and a zero
`time.Time` or `database.Date` is written as NULL.

## Dates and times

A `time.Time` field holds a date and time column. A `DATE` column fits
`database.Date`, a day without a time or a zone, and a `TIME` column
fits `database.TimeOfDay`. A `database.TimeOfDay` has no NULL of its
own (its zero value is midnight), so a nullable time column is a
`*database.TimeOfDay` or a `sql.Null[database.TimeOfDay]`.

Saving writes every column through its database type, as the table's
schema names it. A `time.Time` is written as its wall clock in the
connection's session time zone (the `timezone` key of the connection's
configuration; UTC when it has none), whatever zone the value is in, and
a column without a zone is read back in that same zone, so you get the
instant you saved. A `time.Time` in the conditions of a find,
`UpdateAll` or `DeleteAll`, or in the values of the table's own insert
and update queries, is written the same way, so a condition matches the
row saved for the same instant whatever zone you give it in. Configure `timezone` when the database fills columns
itself (`CURRENT_TIMESTAMP`, MySQL `TIMESTAMP`), so that its times and
yours agree. A bare offset such as `+05:30` means east of UTC on every
database; gocake rewrites it for PostgreSQL, which reads offsets the
other way round.

`NewEntity` and `PatchEntity` read form text for a `time.Time` field
through the same column type: `2026-03-04 05:06`, `2026-03-04T05:06`
(what a `datetime-local` input sends), with seconds, a fraction or an
offset such as `+02:00`, or a bare date `2026-03-04`. Text without an
offset is read in the process's local zone. Text in any other form
leaves the field empty, and validation is where you reject it.

## Types of your own

A type becomes a column type by implementing `driver.Valuer` and
`sql.Scanner`, as for `database/sql`. Saving writes what `Value`
returns; reading calls `Scan` with the database's value, NULL
included, and so does request data that `NewEntity` and `PatchEntity`
set on the field:

```go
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
```

`Scan` receives what the driver returned for the column: `int64`,
`float64`, `bool`, `[]byte`, `string`, `time.Time` or nil. An error
from `Scan` fails the query that read the row; an error from `Value`
fails the save.

## Hidden fields

A field tagged `json:"-"` is left out of the entity's JSON, as
CakePHP's hidden fields are. Generic pages such as the scaffold read
the list from `table.HiddenFields()` and neither show nor write those
fields; any other `json` tag leaves a field shown.

Hiding belongs to the type, not to one entity: there is no
`setHidden` per entity, so the JSON encoder and `orm.ToArray` always
agree. `orm.Visible(e)` lists the fields that are shown.

## Opening fields to a form, entity by entity

A type's `Accessible()` method says which fields `PatchEntity` may set
from request data. One entity can change that for itself with
`e.SetAccess(open, fields...)`; the name `"*"` stands for every field.
`orm.IsAccessible(e, field)` and `orm.AccessRules(e)` read the result.
Only request data is guarded: assigning a field, or
`orm.SetColumnValue`, always sets it. The rules stay with the entity
when it is saved or cleaned.

## Choosing what a form sets

`NewEntity`, `PatchEntity` and their list forms take options after the
data. `orm.Fields(names...)` sets exactly the named fields, whatever the
access rules say, and ignores the rest of the data; the whole of the data
is still validated unless `orm.StrictFields()` is given too.
`orm.AccessibleFields(map)` opens or closes fields of the entity being
marshalled. `orm.SkipValidation()` and `orm.ValidateWith(name)` choose
the validator. `orm.Associated(paths...)` names the associations whose
data is read (`"Articles.Users"` goes one level deeper than the default),
and `orm.AssociatedWith(name, options...)` gives an association options
of its own.

`NewEntities` builds one entity per object of a list. `PatchEntities`
matches each object to the entity with the same primary key, reads the
ones it cannot match from the table, and makes the rest new. Keys are
read as the key field's type, so `"02"` names row 2, and a key that
cannot be one (`"abc"` for an integer key) is an `*orm.IDConversionError`:

```go
// EditTitles applies a form that edits the titles of several concerts at
// once: each row is matched to the concert with its id, and only the
// title is taken from it, whatever else the rows carry.
func EditTitles(ctx context.Context, concerts *orm.Table[Concert], stored []*Concert, rows []any) ([]*Concert, error) {
	return concerts.PatchEntities(ctx, stored, rows, orm.Fields("title"))
}
```

Data posted under the table's alias, as a form's `Concerts[title]`
gives it, is read as if it were at the top level.

## Editing a list of associated rows

A list of objects under the property of a hasMany association becomes
entities of the target table. When the property is empty, each object is
a new entity. When it holds entities, each object with the primary key of
one of them is patched into it, an object with a key the property does
not hold is read from the table and patched, and the objects without a
key are added as new entities; entities that no object names are dropped
from the property. Options given with `orm.AssociatedWith` apply to the
rows:

```go
// Rebill applies a form that edits a concert's support bands: a row with
// the id of a band the concert holds renames that band, a row without an
// id adds one, and only the names are taken from the rows.
func Rebill(ctx context.Context, concerts *orm.Table[Concert], c *Concert, form map[string]any) error {
	return concerts.PatchEntity(ctx, c, form, orm.Fields("support"), orm.AssociatedWith("Support", orm.Fields("name")))
}
```

`{"_ids": [3, 5]}` instead of rows replaces the property with the stored
rows that have those keys. With `orm.OnlyIDs()` among the association's
options, `_ids` is the only form accepted: rows are ignored, so a form
that picks existing rows cannot create or edit any. Data that is not a
list or an object empties the property.

## Rows of a many-to-many association

Rows under the property of a belongsToMany association pick and create
targets. Into an empty property, a row without the target's primary key
becomes a new entity, and the rows with a key are read from the target
table in one query, each patched with the rest of its row. A key that no
stored row has is ignored, so a form cannot invent targets; with
`orm.ForceNew()` such a row becomes a new entity with that key instead.
Into a property that holds entities, rows are merged by key as they are
for a hasMany. The result keeps the order of the rows:

```go
// Lineup builds a festival from a form whose acts are rows: a row with
// the id of a stored act books that act, a row without an id is a new
// act, and a row with an id nobody has is ignored.
func Lineup(ctx context.Context, festivals *orm.Table[Festival], form map[string]any) (*Festival, error) {
	return festivals.NewEntity(ctx, form)
}
```

Saving the festival inserts the new acts, saves changes to the stored
ones and links them all. `_ids` and `orm.OnlyIDs()` work as they do for a
hasMany.

## Data about each link

A junction table can hold more than the two keys: the room a painting
hangs in at an exhibition. Give the junction table a table of its own as
`Through`, and the target entity a pointer to its entity under the
junction property, `_joinData` unless `JunctionProperty` names another:

```go
// Painting is a painting that hangs in many exhibitions.
type Painting struct {
	orm.Entity
	ID    int
	Title string
	// Hanging is the painting's row of exhibitions_paintings, when the
	// data it was built from had one.
	Hanging *Hanging `orm:"_joinData"`
}
```

```go
	hangings := orm.NewTable[Hanging](orm.TableConfig{Alias: "ExhibitionsPaintings", Table: "exhibitions_paintings", Connection: connection})
	orm.AddBelongsToMany(t, "Paintings", paintings, orm.BelongsToManyConfig{
		ForeignKey: "exhibition_id", TargetForeignKey: "painting_id", Through: hangings,
	})
```

An object under `_joinData` in a row becomes a junction entity, marshalled
by the junction table with the options given under the property:
`orm.Associated("Paintings._joinData.Rooms")` marshals its associations,
and `orm.AssociatedWith("Paintings._joinData", ...)` its fields and
validation. When a stored entity is patched, the data is merged into the
junction entity a target already holds; a row without `_joinData` leaves
it as it is, and one whose `_joinData` is not an object clears it.

```go
// Hang builds an exhibition from a form whose paintings say, under
// _joinData, which room each hangs in; only the room is taken from it.
func Hang(ctx context.Context, exhibitions *orm.Table[Exhibition], form map[string]any) (*Exhibition, error) {
	return exhibitions.NewEntity(ctx, form, orm.AssociatedWith("Paintings._joinData", orm.Fields("room")))
}
```

`Contain` reads the junction rows too: each target it loads holds the
row that links it, a clean junction entity, under the junction property.

```go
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
```

`Save` writes the junction rows through the junction table, so its rules
and events run on each one. A target that holds its row, as `Contain`
gives it, has that row saved with whatever changed in it. A target
without one that is not linked yet gets a new row; one already linked
keeps its row untouched. A row marshalled from a request for a target
already linked replaces the stored one. A row the junction table refuses
makes the whole save return false and leaves everything as it was.

```go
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
```

A target type with a junction property needs `Through`; leaving it out is
a set-up mistake that panics. Writing the junction entity on save is not
ported yet.

## What nested data can reach

Access rules guard the fields of each entity, not which stored rows a
form may name. Opening an association's property opens every row its
data names by key:

- a belongsToMany row with the target's primary key is read from the
  table and patched with the target's open fields, and saving the parent
  saves that target;
- a hasMany row or an `_ids` entry with a key loads that stored row,
  whoever it belongs to, and saving the parent moves it under the parent;
- an open `id` on a junction entity or on a nested belongsTo or hasOne
  entity makes saving update the row with that key.

This is what CakePHP does too: the application decides. When a form only
picks which rows to link, give the hasMany or belongsToMany association
`orm.OnlyIDs()`; the key of their rows is read whatever the target's
access rules say. For a nested belongsTo or hasOne entity or a junction
entity, close the primary key (`"id": false` in `Accessible`), so that a
form cannot point it at a stored row:

```go
// Book applies a form that picks which stored acts play a festival: only
// "_ids" is read, so rows the form sends beside them can neither rename
// an act nor create one.
func Book(ctx context.Context, festivals *orm.Table[Festival], f *Festival, form map[string]any) error {
	return festivals.PatchEntity(ctx, f, form, orm.AssociatedWith("Acts", orm.OnlyIDs()))
}
```

Naming one association with `orm.AssociatedWith` or `orm.Associated`
leaves out the ones not named, so list every association the form fills.

## Reading some columns, or more than the columns

A query reads every column field of the entity. `Select` names the
columns to read instead (`"name"`, or `"Festivals.name"`), and the
entity's other fields keep their zero value, so do not save such an
entity expecting the rest to be there. `SelectAllExcept` reads every
column but the ones named, which keeps a large text column out of a list.

`SelectAs` reads a value under an alias: SQL, a subquery or another
column. It fills the field of that name, which for a value no column
holds is a virtual field (`orm:"name,virtual"`). A value whose alias no
field has is read and dropped. Once something is selected, only that is
read; `EnableAutoFields(true)`, or `SelectAlso` in place of `Select`,
reads every column as well:

```go
// Headline is a festival as a list of festivals shows it: its name, and
// how many acts it books, which no column holds.
type Headline struct {
	orm.Entity
	ID   int
	Name string
	// ActCount is not stored: a query that selects it fills it.
	ActCount int `orm:"act_count,virtual"`
}

// Headlines lists the festivals by name with the number of acts each
// books: every column of the entity, and one value the database computes
// with a subquery.
func Headlines(ctx context.Context, connection string) ([]Headline, error) {
	festivals := orm.NewTable[Headline](orm.TableConfig{Alias: "Festivals", Table: "festivals", Connection: connection})
	conn, err := festivals.Connection()
	if err != nil {
		return nil, err
	}
	acts := conn.SelectQuery().
		Select(conn.SelectQuery().Func().Count("*")).
		From("acts_festivals").
		Where(map[string]any{"festival_id": database.NewIdentifierExpression("Festivals.id")})
	return festivals.Find().
		SelectAs("act_count", acts).
		EnableAutoFields(true).
		OrderByAsc("Festivals.name").
		All(ctx)
}
```

A column read under another alias is converted with that column's type:
`SelectAs("updated", "created")` into a `time.Time` field reads the
timestamp as `created` would be. `Query.SQL(ctx)` shows the statement a
query runs. Strings given to `Select` and `SelectAs` are SQL, so they
come from your code, never from a request.

Selecting a value with auto fields still reads the associations a query
contains, columns and all. A contain's builder may itself `SelectAs` a
value with `EnableAutoFields(true)`; for a joined association (a
belongsTo or hasOne) that value is read under its alias beside the
query's own columns, not inside the associated entity.

### Subqueries

A query reads `Select("name")` as `Festivals.name AS Festivals__name`,
which is how its rows find their way into entities. Inside another
query, a column should keep its own name: `table.Subquery()` is a query
on the table that runs no finder and writes its fields as given
(`DisableAutoAliasing` does the same for any query). A table given to
`Select`, and `SelectAllExcept`, select bare column names there.
`DatabaseQuery(ctx)` builds it for a condition, a join or a selected
value:

```go
// FestivalsOfActs finds the festivals that book any of the acts with the
// ids given. The links' Subquery selects festival_id by its bare name,
// not under an alias, so it is the list the IN compares the ids with.
func FestivalsOfActs(ctx context.Context, festivals *orm.Table[Festival], bookings *orm.Table[Booking], acts ...int) ([]Festival, error) {
	booked, err := bookings.Subquery().
		Select("festival_id").
		Where(map[string]any{"act_id IN": acts}).
		DatabaseQuery(ctx)
	if err != nil {
		return nil, err
	}
	return festivals.Find().
		Where(map[string]any{"Festivals.id IN": booked}).
		OrderByAsc("Festivals.name").
		All(ctx)
}
```

## Counting

`Count` returns how many entities a query finds, ignoring its order,
limit and offset, so a paginator counts every page of the query it
limits to one. A query that groups its rows (`GroupBy`, with `Having`
conditions on the groups), combines queries (`Union`, `Intersect`),
is `Distinct` or selects a computed value is counted by the rows it
returns, through a wrapping `SELECT COUNT(*)`:

```go
// BusyFestivalCount counts the festivals that book at least `least`
// acts: the query finds one row per festival with enough acts, and Count
// counts those rows, not the links read to find them.
func BusyFestivalCount(ctx context.Context, festivals *orm.Table[Festival], least int) (int, error) {
	return festivals.Find().
		InnerJoinWith("Acts").
		Select("Festivals.id").
		GroupBy("Festivals.id").
		Having(map[string]any{"COUNT(*) >=": least}).
		Count(ctx)
}
```

The count is kept: asking again runs no query until the query changes,
and any builder method, `Bind` included, counts as a change. `Counter`
replaces the count query with a function of your own, which gets a copy
of the query to change (`Reset(database.ClauseGroup)` drops the
grouping, say) and count. `UseReadRole` runs a query, and its count, on
the connection's `read` configuration, and so do the queries that load
the associations it contains; `ConnectionRole` reports the role.

A query keeps its entities too: `All` called again returns the same
slice without reading the database, and `First` after `All` is the
first of those entities. Any builder method drops what the query kept,
and `ClearResult` drops it (and the count) without changing the query,
for a query asked again after its rows changed. `First` on a query that
has not run sets `Limit(1)` on that query before running it, so a query
you call `First` on and then `All` finds one entity at most; build a
second query for the full list. `CleanCopy` returns a copy without
order, limit, offset and formatters, keeping conditions, bound values,
contain and joins: the query `Count` runs, and a start for a subquery.

## Narrowing what Contain loads

`ContainWith` contains an association as `Contain` does and passes the
query that reads its rows through a builder function, which gets it as
an `orm.AnyQuery`. Conditions the builder adds filter the associated
rows, not the entities found; `OrderByAsc` sorts them; `Select` reads
fewer columns (the key that links each row to its entity is read anyway);
`Contain` or `ContainWith` inside it loads the next level:

```go
// FestivalsWithActs lists every festival by name with only those of its
// acts whose names start with prefix, sorted by name: a festival booking
// none still appears, with an empty list.
func FestivalsWithActs(ctx context.Context, festivals *orm.Table[Festival], prefix string) ([]Festival, error) {
	return festivals.Find().
		ContainWith("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name LIKE": prefix + "%"}).OrderByAsc("Acts.name")
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}
```

With a dotted path the builder applies to the last step, and builders
given for the same association in several calls run one after another.
The builder's query reports `IsEagerLoaded()`, and `Model.beforeFind`
gets `primary` false for it, so a listener can tell it from the main
query. `Contained()` lists the associations a query contains, and
`ClearContain()` drops them before containing others.

## Loading associations later

`LoadInto` loads associations into entities that were read without
them, when the code learns only afterwards what it needs. It finds the
entities again by their primary keys with the associations contained,
and copies the association fields across, so each entity gets what a
find with the same `Contain` would have read; the fields are left clean,
and the entities' other fields are not touched:

```go
// AddActs loads the acts of festivals that were read without them, the
// way a find containing "Acts" reads them: one query for all of them,
// and the Acts field of each is replaced.
func AddActs(ctx context.Context, festivals *orm.Table[Festival], list []Festival) error {
	entities := make([]*Festival, len(list))
	for i := range list {
		entities[i] = &list[i]
	}
	return festivals.LoadInto(ctx, entities, "Acts")
}
```

Dotted paths load deeper levels. `LoadIntoWith` takes a function that
adds the contain to the query instead, for `ContainWith` builders and
`ContainWithOptions`.

## How Contain reads belongsTo and hasOne

A contained belongsTo or hasOne association is joined into the query
that finds the entities (a LEFT join under the association's name), so
one query reads both, and the query can order, filter and select by the
associated table's columns:

```go
// RunningOrder lists the slots by stage name, then by act, each with
// its stage: the stage is joined into the same query, so the order can
// use its columns. A slot without a stage comes with Stage nil.
func RunningOrder(ctx context.Context, slots *orm.Table[Slot]) ([]Slot, error) {
	return slots.Find().
		Contain("Stages").
		OrderByAsc("Stages.name").
		OrderByAsc("Slots.act").
		All(ctx)
}
```

A source without an associated row gets a nil property. When the query
selects columns of its own, only the associated columns it selects too
(`Select("Stages.name")`) are read; `ContainWith`'s builder adds its
conditions to the join, and its `Select` chooses the columns read. Deeper
paths are joined too as long as each step is a belongsTo or hasOne; a
hasMany or belongsToMany below them is read afterwards by a query of its
own. A hasOne with several rows for one source finds the source once per
row. `BelongsToConfig.Strategy` (and `HasOneConfig.Strategy`) set to
`orm.StrategySelect` reads the association with a second query instead,
as hasMany and belongsToMany always are, and `JoinType:
database.JoinInner` finds only the sources that have an associated row.
`NoForeignKey: true` joins the associated table on the association's
`Conditions` alone, without comparing keys, so every entity gets the one
row the conditions pick (a site-wide default, say); such an association
can only be joined.

`Dependent: true` on a hasOne (as on a hasMany) deletes the associated
row when its entity is deleted, with one DELETE statement; with
`CascadeCallbacks: true` the row is read and deleted through its own
table, so its delete rules, events and associations take part, and a
refused delete makes the entity's `Delete` return false and roll back.

## Formatting results

`FormatResults` gives a query a formatter, a function that gets the
entities the query found (with their contained associations loaded) and
the query, and returns the entities to give on. It is the place to fill
fields no column holds, or to reorder and filter what a list shows;
`orm.FormatAppend`, `orm.FormatPrepend` and `orm.FormatOverwrite` say
where it goes among the query's other formatters. A formatter on the
query of a contained association formats that association's entities.
A contain's builder gets the query as an `orm.AnyQuery`; `orm.QueryOf`
gives it back typed so that a formatter can be added:

```go
// signStages fills each stage's Sign from its name.
func signStages(stages []Stage, _ orm.AnyQuery) []Stage {
	for i := range stages {
		stages[i].Sign = "-> " + strings.ToUpper(stages[i].Name)
	}
	return stages
}
```

```go
// SignedRunningOrder is RunningOrder with each slot's stage signposted:
// the formatter given to the stages' query in the contain's builder runs
// on the stages the join read, before the slots are returned.
func SignedRunningOrder(ctx context.Context, slots *orm.Table[Slot]) ([]Slot, error) {
	return slots.Find().
		ContainWith("Stages", func(q orm.AnyQuery) orm.AnyQuery {
			stages, _ := orm.QueryOf[Stage](q)
			return stages.FormatResults(signStages, orm.FormatAppend).Any()
		}).
		OrderByAsc("Slots.act").
		All(ctx)
}
```

A joined association's formatter gets only the entities the join found
(not the nil of a slot without a stage), and must return as many as it
got, since each goes back to its source; it receives the query that ran
the join. A formatter of an association read by a query of its own gets
that query. `Count` and the row methods do not run formatters. The
junction table of a belongsToMany association hears `Model.beforeFind`
when Contain reads the association: a formatter its listener adds
formats the junction entities that go into the targets' junction
property, and a condition it adds narrows the links read.

### Results of another shape

A formatter keeps the entity type. To give a query's result another
shape, wrap the query: `orm.Reshape(q, f)` runs `f` on the entities (as
a `collection.Collection`) and the query, and `orm.MapReduce(q, mapper,
reducer)` passes them through `collection.MapReduce`. Both return an
`*orm.Shaped`, whose `All` returns the reshaped collection and whose
`First` its first value (limiting the query to one entity first, as
`Query.First` does). `orm.ReshapeMore` and `orm.MapReduceMore` add a
stage that works on the previous stage's result; wrapping the query
again starts afresh. The stages run after the query's formatters:

```go
// ActsPerStage counts the acts on each stage, by stage name: the mapper
// puts each slot's act in its stage's bucket (a slot without a stage in
// none), and the reducer emits a bucket's size under its name.
func ActsPerStage(ctx context.Context, slots *orm.Table[Slot]) (map[string]int, error) {
	counts := orm.MapReduce(slots.Find().Contain("Stages"),
		func(slot Slot, _ int, e *collection.Emitter[string, string, int]) {
			if slot.Stage != nil {
				e.EmitIntermediate(slot.Act, slot.Stage.Name)
			}
		},
		func(acts collection.Collection[any, string], stage string, e *collection.Emitter[string, string, int]) {
			e.EmitKey(acts.Count(), stage)
		})
	result, err := counts.All(ctx)
	if err != nil {
		return nil, err
	}
	perStage := map[string]int{}
	for stage, n := range result.All() {
		perStage[stage.(string)] = n
	}
	return perStage, nil
}
```

## Lists of keys and values

`Query.List(ctx, orm.ListOptions{})` runs a query and returns each
entity's primary key and display field as `[]orm.ListEntry`, in the
order found: the options a select box shows. `Table.FindList(ctx)` does
the same for the whole table. The display field is
`TableConfig.DisplayField` (one column or several); unset, the table
guesses `title`, `name` or `label`, then its first required string column
that is not a password, token or secret, then its primary key, every
column of a composite one. `KeyField` and `ValueField` name other
fields; a path through an association property (`"stage.name"`) reads the
associated entity, and several paths are joined (the key with `;`, the
value with `ValueSeparator`, a space by default). `GroupedList` adds
`GroupField` and returns `[]orm.ListGroup`, the groups in the order they
first appear. When the query selects nothing and every field is a column,
the list narrows the query to those columns; a field the entity lacks is
an `orm.ErrListField`. Set `Rows` to read rows instead of entities, for a
field the query selects under an alias the entity has no field for:

```go
// ActOptions lists the scheduled acts for a select box, by slot id,
// grouped by the name of their stage: each slot's act read as its value,
// its stage's name through the association property.
func ActOptions(ctx context.Context, slots *orm.Table[Slot]) ([]orm.ListGroup, error) {
	return slots.Find().
		Contain("Stages").
		Where(map[string]any{"Slots.stage_id IS NOT": nil}).
		OrderByAsc("Slots.act").
		GroupedList(ctx, orm.ListOptions{
			ValueField: []string{"act"},
			GroupField: []string{"stage.name"},
		})
}
```

When a key appears twice, it keeps its first place and takes the later
value.

## Trees of entities

`Query.Threaded(ctx, orm.ThreadOptions{})` runs a query whose rows name
their parent and returns the trees they make: each entity whose
`ParentField` (`parent_id` by default) equals another's `KeyField` (the
primary key) goes into that entity's `NestingKey` property (`children`),
a field of type `[]E`, in the order found. The result holds the roots:
the entities whose parent is empty, zero or not found. Several paths in a
field are compared joined with `;`, for keys of more than one column.
`ThreadedRows` nests rows instead, each getting its children as a
`[]map[string]any` under the nesting key. A field the entity lacks, or a
nesting key that is not a `[]E` property, is an `orm.ErrListField`:

```go
// Board reads the notice board as threads: the notes that answer none
// in the order posted, each with its replies nested under it.
func Board(ctx context.Context, notes *orm.Table[Note]) ([]Note, error) {
	return notes.Find().
		OrderByAsc("id").
		Threaded(ctx, orm.ThreadOptions{
			ParentField: []string{"reply_to"},
			NestingKey:  "replies",
		})
}
```

## Common table expressions and writing in bulk

`Query.With` adds common table expressions, as the query builder's
`With` takes them, and `FromAs(alias, source)` reads from one: under
the table's own alias it replaces the table, so the query still returns
entities, read from the expression's columns. Give those columns their
plain names (`SelectAs("id", database.NewIdentifierExpression("id"))`).
`DatabaseQuery(ctx)` builds an ORM query as the `*database.SelectQuery`
it runs, to put it inside such an expression or pass it to a SQL
function, and `Func()` returns the SQL function builder. In rows (`AllRows`) a selected function is read as
its return type: `Func().Rand()` is a `float64` on every database.

```go
// FirstEntries returns each author's first entry: a common table
// expression numbers every author's entries, its columns under their
// plain names, and the query reads its entities from it under the
// table's alias, keeping the rows numbered 1.
func FirstEntries(ctx context.Context, entries *orm.Table[Entry]) ([]Entry, error) {
	numbered := entries.Find()
	for _, column := range []string{"id", "author", "body"} {
		numbered.SelectAs(column, database.NewIdentifierExpression(column))
	}
	numbered.SelectAs("n", numbered.Func().RowNumber().
		Partition("author").
		OrderBy(map[string]string{"id": "ASC"}))
	cte, err := numbered.DatabaseQuery(ctx)
	if err != nil {
		return nil, err
	}
	return entries.Find().
		With(database.NewCommonTableExpression("numbered", cte)).
		FromAs(entries.Alias(), "numbered").
		Where(map[string]any{"n": 1}, map[string]string{"n": "integer"}).
		OrderByAsc("id").
		All(ctx)
}
```

`Table.InsertQuery(ctx)`, `UpdateQuery(ctx)` and `DeleteQuery(ctx)`
return the query builder's INSERT, UPDATE and DELETE for the table, with
its column types as their default types, so each value is bound as its
column's type. They run no validation, rules or callbacks; `UpdateAll`
and `DeleteAll` are the short forms:

```go
// Retract replaces the text of every entry by author and returns how
// many it changed, in one UPDATE that runs no callbacks.
func Retract(ctx context.Context, entries *orm.Table[Entry], author string) (int64, error) {
	q, err := entries.UpdateQuery(ctx)
	if err != nil {
		return 0, err
	}
	res, err := q.Set("body", "(retracted)").Where(map[string]any{"author": author}).Execute(ctx)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
```

## Caching results

`Cache` gives a query a `datasource.QueryCacher`: `All` (and `First`,
`AllRows` and a shaped query's `All`) first looks the result up in the
cache under the cacher's key, and only on a miss runs the SQL and stores
what it read, after the query's formatters. The cacher names a cache
configuration (`cache.SetConfig`) or holds an engine; its `KeyFunc`
builds the key from the query instead of a fixed `Key`. A hit runs no
SQL and fires no `Model.beforeFind`; `Cache(nil)` turns caching off.
The cached value is the `[]E` the query returns, so the engine must keep
Go values (as `cache.ArrayEngine` does). The ORM stores a deep copy and
hands each hit a copy of its own, so patching the entities one request
got never changes what the next one reads; a cache that fails to store
the result does not fail the query:

```go
// CachedStages reads the stages through the cache configured as
// "stages": the first call stores the stages under "all_stages", the
// following ones read them from there without a query.
func CachedStages(ctx context.Context, stages *orm.Table[Stage]) ([]Stage, error) {
	return stages.Find().
		OrderByAsc("Stages.name").
		Cache(&datasource.QueryCacher{Key: "all_stages", Config: "stages"}).
		All(ctx)
}
```

The cache entry outlives changes to the rows: delete it, or choose a
key that changes with what the query reads, when the rows change.

## Clauses given at once

`ApplyOptions` takes a query's clauses as one `orm.FindOptions` value,
the way a listing or a finder passes them on: `Fields`, `Conditions`,
`Join` (raw joins, `orm.QueryJoin`), `Order`, `Limit`, `Offset`, `Page`,
`Group`, `Having` and `Contain` go through the builder methods of the
same names, and a field left unset adds nothing. `Page` is applied after
`Limit` and pages by it (`Query.Page` alone pages by the query's limit,
or 25):

```go
// StagesPage reads page page of the stages by name, limit to a page,
// with the clauses given at once as a listing would hand them over.
func StagesPage(ctx context.Context, stages *orm.Table[Stage], page, limit int) ([]Stage, error) {
	return stages.Find().ApplyOptions(orm.FindOptions{
		Order: "Stages.name",
		Limit: &limit,
		Page:  &page,
	}).All(ctx)
}
```

`Custom` holds options that are not clauses: they change no SQL and are
kept for `Query.Options`, where a finder or a `Model.beforeFind`
listener reads them. As with the methods, the strings in the clauses are
SQL and must come from code, not from a request.

## How Contain reads hasMany and belongsToMany

A contained hasMany or belongsToMany association is read by a second
query, which by default lists the keys of the entities found
(`WHERE Slots.stage_id IN (...)`). With `Strategy: orm.StrategySubquery`
in `HasManyConfig` or `BelongsToManyConfig` (or in a contain's options)
that query joins the first one as a subquery instead, so its length does
not grow with the number of entities found:

```go
// NewLineupTable builds the stages table with their slots, a hasMany
// read by the subquery strategy and sorted by act.
func NewLineupTable(connection string) *orm.Table[Stage] {
	stages := NewStagesTable(connection)
	slots := orm.NewTable[Slot](orm.TableConfig{Alias: "Slots", Connection: connection})
	orm.AddHasMany(stages, "Slots", slots, orm.HasManyConfig{
		Strategy: orm.StrategySubquery,
		Sort:     "Slots.act",
	})
	return stages
}

// FirstStages lists the first n stages by name, each with its slots:
// the query reading the slots joins this one (limit and order included)
// as a subquery, instead of listing the stages' keys.
func FirstStages(ctx context.Context, stages *orm.Table[Stage], n int) ([]Stage, error) {
	return stages.Find().
		Contain("Slots").
		OrderByAsc("Stages.name").
		Limit(n).
		All(ctx)
}
```

The subquery keeps the first query's joins, conditions, grouping and
HAVING; it keeps its order and limit only when it has a limit, so that
it picks the same entities. An association below another that was joined
is read by its keys when the query has a limit, since the limit counts
the first query's rows, not the joined table's. `orm.StrategyJoin` is
refused for these associations: one entity has many associated rows.

## Contain options

`ContainWithOptions` contains an association with an `orm.ContainOptions`
for this query alone: `Fields` (the columns read; the linking key is
added), `Conditions` (for a joined association they go into the join),
`Sort` (for associations read by a query of their own), `Strategy`
(`orm.StrategySelect`, `orm.StrategyJoin` or `orm.StrategySubquery` over
the association's own),
`JoinType`, `NoForeignKey` (join a belongsTo or hasOne on the conditions
alone), `NoFields` (join a belongsTo or hasOne to filter or order by it
without reading its columns; its property stays empty) and
`QueryBuilder` (as `ContainWith`'s builder):

```go
// SlotsOnStage lists the slots on the stage named stage, by act, each
// with its stage's name: the INNER join's conditions drop the slots on
// other stages, and only the stage's name (and key) is read.
func SlotsOnStage(ctx context.Context, slots *orm.Table[Slot], stage string) ([]Slot, error) {
	return slots.Find().
		ContainWithOptions("Stages", orm.ContainOptions{
			JoinType:   database.JoinInner,
			Conditions: map[string]any{"Stages.name": stage},
			Fields:     []string{"name"},
		}).
		OrderByAsc("Slots.act").
		All(ctx)
}
```

Options given for the same association in several calls merge: a later
call's options replace the earlier ones it sets, and builders run in
call order. A hasMany contained with `NoForeignKey` fails with
`orm.ErrNoForeignKey`, since its rows are matched to their entities by
that key.

## Finders

A finder is a named piece of query a table offers, the counterpart of a
CakePHP table's `find<Name>` method. Go cannot look up the methods of the
struct that embeds a table, so a table gets its finders with `AddFinder`,
usually in its constructor; a finder receives the query and the
arguments it was called with:

```go
// NewStagesTable builds the stages table with its "named" finder, which
// keeps the stage whose name is its argument.
func NewStagesTable(connection string) *orm.Table[Stage] {
	stages := orm.NewTable[Stage](orm.TableConfig{Alias: "Stages", Connection: connection})
	stages.AddFinder("named", func(q *orm.Query[Stage], args ...any) (*orm.Query[Stage], error) {
		if len(args) != 1 {
			return nil, errors.New("named: give the stage's name")
		}
		return q.Where(map[string]any{stages.AliasField("name"): args[0]}), nil
	})
	return stages
}
```

`Query.Find("named", "Main")` applies it (names compare without regard to
case; a table's own finder comes before its behaviors' finders), and an
error it returns comes back from `All`, `First` or `Count`. A finder named
`"all"` replaces the default one: `Table.Find()`, `Get` without a finder
and `Exists` go through it (once per query), while a finder named
explicitly, as in `Get`'s `Finder`, takes its place. A contain can
read its association through a finder of the target table with
`ContainOptions.Finder` and `FinderArgs`; for a joined association the
finder's conditions go into the join:

```go
// SlotsMarkedForStage lists every slot by act; only those on the stage
// named stage come with their Stage, which the stages' "named" finder
// picks for the join.
func SlotsMarkedForStage(ctx context.Context, slots *orm.Table[Slot], stage string) ([]Slot, error) {
	return slots.Find().
		ContainWithOptions("Stages", orm.ContainOptions{Finder: "named", FinderArgs: []any{stage}}).
		OrderByAsc("Slots.act").
		All(ctx)
}
```

Associations carry defaults of their own: `BelongsToConfig.Conditions`
holds for every read through a belongsTo (contain, joins and the
`ExistsIn` rule), and `HasManyConfig.Sort` and `BelongsToManyConfig.Sort`
order each entity's associated rows unless a contain gives its own `Sort`.
A belongsTo can also read its targets through a finder of the target
table every time: `BelongsToConfig.Finder` (with `FinderArgs`) applies to
its contains and joins, before a contain's own finder.

### Associations that cover some rows

`Conditions` and `Finder` exist on `HasOneConfig` and `HasManyConfig`
too, and there they also hold for writes: a dependent delete, and the
rows `SaveReplace` unlinks, are only the rows the association covers. The
association value `AddHasMany`, `AddHasOne` or `AddBelongsTo` returns
offers `Find`, `Exists`, `UpdateAll` and `DeleteAll` on the target table
with the association's conditions and finder added, the counterpart of
calling those methods on `$this->Performers->Reviews` in CakePHP:

```go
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
```

The writes keep only the `WHERE` a finder adds, as `UpdateAll` and
`DeleteAll` take no joins; a finder that does not exist is an error
before anything is written.

### Linking and unlinking a hasMany's rows

A hasMany association also changes which rows belong to an entity
without saving the entity itself. `Link` appends rows to the property
(skipping stored ones it already holds) and saves them with the
entity's key, in one transaction; `Unlink` clears the foreign key of the
rows given, or deletes them when the association is `Dependent` or the
column is `NOT NULL`; `Replace` makes the rows given the only ones
linked, as a `SaveReplace` save would. Each leaves the property clean:

```go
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
```

`Unlink` takes the rows out of the property by primary key;
`orm.UnlinkKeepProperty()` leaves them there. A row that cannot be saved
or deleted makes the call return false and rolls the others back.

### Linking and unlinking a belongsToMany's rows

A belongsToMany association has `Link` and `Unlink` too. They write only
the junction rows: the entity and its targets must already be stored
(otherwise `orm.ErrSourceNotPersisted` or `orm.ErrTargetNotPersisted`),
and neither is saved:

```go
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
```

With a junction table of its own (`Through`), each link goes through
that table's `Save` and each unlink through its `Delete`, so its rules
and events run: a target that holds its junction entity has that entity
saved or deleted, and the others' junction rows are found by the two
keys. A save or delete that the junction table refuses makes the call
return false and undoes the rest. The association's `Conditions` do not
narrow what `Unlink` removes.

`ReplaceLinks` makes the targets given the only ones linked, whatever the
association's `SaveStrategy`: it does what a `SaveReplace` save does with
the property, without saving the entity itself. The entity needs its
primary key (`orm.ErrNoSourceKey`); the targets may be new, and are saved
(with the save options given) before they are linked:

```go
// FollowOnly makes performers the only ones a fan follows: the follows
// rows of the others are deleted, the missing ones inserted, and a
// performer that is not stored yet is saved first, in one transaction.
func FollowOnly(ctx context.Context, follows *orm.BelongsToMany[Fan, Performer], fan *Fan, performers []Performer) (bool, error) {
	return follows.ReplaceLinks(ctx, fan, performers)
}
```

Only the links the association's `Conditions` and `Finder` cover are
replaced; the others stay. With `Through`, the links that go are deleted
through the junction table's `Delete`. A target or junction row that
cannot be saved or deleted makes `ReplaceLinks` return false and rolls
everything back; the property then holds the targets, the refused one
with its errors.

Deleting an entity deletes its links too (not the targets), with one
DELETE on the junction table; `KeepJunctionRows: true` leaves them. With
`Through` and `CascadeCallbacks: true` each junction row is read and
deleted through the junction table's `Delete`, so its rules, events and
behaviors (a counter cache, say) run, and a junction row it refuses
makes the entity's `Delete` return false and keeps everything. As for
hasMany, associations that cascade with callbacks run before those that
delete with one statement.

On a belongsToMany, `Conditions` are split between the two tables it
reads. In a map, entries keyed by the association's name (`Tags.name`),
by a position, or holding an expression filter the targets; entries keyed
by the junction's alias (`ArticlesTags.starred`) or by `OR`, `NOT`, `AND`
or `XOR` go into the junction's join. A list, a string, an expression or a
`database.ConditionsFunc` filters the targets. The junction conditions
hold in `Contain`, the join calls and `Find`, and a `SaveReplace` save
compares the property with the links they cover, so the other links stay:

```go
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
```

Its `Find` joins the junction only when there are junction conditions,
and then finds the targets some covered link reaches. `Exists`,
`UpdateAll` and `DeleteAll` keep the target conditions and the finder's
`WHERE`, without the junction.

`Table.Get` takes `orm.GetOptions` after the key: a `Finder` with its
`Args`, clauses in `Options` (applied before the finder), and a `Cache`,
whose key defaults to one made of the connection, the table and the
primary key. A record the finder leaves out is not found:

```go
// StageIfNamed reads the stage with the key id through the "named"
// finder, so it is found only when its name is name, together with its
// slots.
func StageIfNamed(ctx context.Context, stages *orm.Table[Stage], id int, name string) (*Stage, error) {
	return stages.Get(ctx, id, orm.GetOptions{
		Finder:  "named",
		Args:    []any{name},
		Options: orm.FindOptions{Contain: []string{"Slots"}},
	})
}
```

### Dynamic finders

CakePHP's magic `findBy<Field>` methods are `Table.FindBy`, with the
method's name as a string: `"findByName"` reads through the "all" finder
with `Alias.name` equal to the first argument, `"findPublishedByAuthorId"`
goes through the "published" finder first, and fields joined by `And` or
`Or` take one argument each, in order. Too few arguments, a mix of `And`
and `Or`, or a name that is not `find…By…` is an `orm.ErrDynamicFinder`
from `All`, `First` or `Count`. The name selects columns, so it belongs in
code, never in request input: a field that is not a plain column name
(an operator, a dot, a call) is refused. Lists and trees are query methods
here, not finders, so instead of `findListBy…` write
`FindBy("findBy…", …).List(ctx, opts)`:

```go
// ActsOnStageOrNamed lists the slots on the stage with the key stageID,
// together with any slot whose act is act, by id: a dynamic finder reads
// its conditions from its name, one value per field, joined by OR.
func ActsOnStageOrNamed(ctx context.Context, slots *orm.Table[Slot], stageID int, act string) ([]Slot, error) {
	return slots.FindBy("findByStageIdOrAct", stageID, act).OrderByAsc("Slots.id").All(ctx)
}
```

## Filtering by associated rows

`InnerJoinWith` joins an association's tables, under the association's
name, so that conditions can name its columns; only the entities with an
associated row are found, and nothing of the associated rows is read.
`LeftJoinWith` keeps the entities without one, with the associated
columns `NULL`. A dotted path (`"Articles.Tags"`) joins each step in
turn. An optional builder function gets the query of the last step's
table: its `Where` conditions go into that join, and its own join calls
join further associations.

```go
// FestivalsBooking finds the festivals that book the act named act: the
// condition goes into the join with the acts, so only festivals with
// such an act are found, and nothing of the acts is read.
func FestivalsBooking(ctx context.Context, festivals *orm.Table[Festival], act string) ([]Festival, error) {
	return festivals.Find().
		InnerJoinWith("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name": act})
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}
```

An entity linked to several matching rows is found once per row;
`Distinct` folds them. `NotMatching` is the opposite: the entities with
no associated row matching the builder's conditions, each found once:

```go
// FestivalsWithout finds the festivals that do not book the act named
// act, those booking no act at all included.
func FestivalsWithout(ctx context.Context, festivals *orm.Table[Festival], act string) ([]Festival, error) {
	return festivals.Find().
		NotMatching("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name": act})
		}).
		OrderByAsc("Festivals.name").
		All(ctx)
}
```

Two paths that would join the same alias (a comment's `Authors` and its
article's `Authors`) make the query fail with `orm.ErrJoinConflict`
rather than let one join replace the other.

`Matching` filters as `InnerJoinWith` does and also reads the joined
rows: every table the join joins (each step of a dotted path, and a
many-to-many association's link table) is read into the entity's
`_matchingData`, a struct field whose fields hold the joined entities by
alias. A builder may `Select` some of their columns; a query that
selects columns of its own reads none of them.

```go
// Billing is a festival found through one of its acts: Matched holds the
// act that matched, read by the same query.
type Billing struct {
	orm.Entity
	ID      int
	Name    string
	Acts    []Act
	Matched struct {
		Acts *Act
	} `orm:"_matchingData"`
}

// NewBillingsTable builds the festivals table read as billings.
func NewBillingsTable(connection string) *orm.Table[Billing] {
	festivals := orm.NewTable[Billing](orm.TableConfig{Alias: "Festivals", Table: "festivals", Connection: connection})
	acts := orm.NewTable[Act](orm.TableConfig{Alias: "Acts", Connection: connection})
	orm.AddBelongsToMany(festivals, "Acts", acts, orm.BelongsToManyConfig{ForeignKey: "festival_id", TargetForeignKey: "act_id"})
	return festivals
}

// Billings lists the festivals booking an act whose name starts with
// prefix, once per such act, each with the act it books.
func Billings(ctx context.Context, festivals *orm.Table[Billing], prefix string) ([]Billing, error) {
	return festivals.Find().
		Matching("Acts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Acts.name LIKE": prefix + "%"})
		}).
		OrderByAsc("Festivals.name").
		OrderByAsc("Acts.name").
		All(ctx)
}
```

A joined table with no field in the struct is not kept; the link table
fills a field only when the association has its table as `Through`.
`AllRows` puts the joined rows in a map under `"_matchingData"`.
`DistinctOn("Festivals.id")` returns one row per festival instead.

## Rows instead of entities

`AllRows`, `FirstRow` and `FirstRowOrFail` run a query as `All`, `First`
and `FirstOrFail` do, and return each row as a `map[string]any` keyed by
column (or by the alias `SelectAs` gave), with no entity built. Values
are converted by the columns' types: an integer column reads as `int64`,
text as `string`, a timestamp as `time.Time`. Contained associations are
rows too, under their property: a map (or `nil`) for a belongsTo or
hasOne, a `[]map[string]any` for a hasMany or belongsToMany, whose rows
carry their link under `_joinData`:

```go
// FestivalRows reads the festivals and their acts as plain rows for a
// JSON export: no entities are built, each festival is a map keyed by
// column, and its acts are a list of maps, each with the link that books
// the act under "_joinData".
func FestivalRows(ctx context.Context, festivals *orm.Table[Festival]) ([]map[string]any, error) {
	return festivals.Find().Contain("Acts").OrderByAsc("Festivals.name").AllRows(ctx)
}
```

The same query can be run either way; the method decides the shape.
Formatters added with `FormatResults` work on entities, so the row
methods do not run them.

## Rows into plain structs

`orm.ProjectAs[D](query)` runs a query as `AllRows` does and maps each
row into `D`, a plain struct that need not embed `orm.Entity`: a data
transfer object for an API response or a report. Its `All` returns a
`[]D`, its `First` a `*D` (nil when nothing is found). A field takes the
value under its `orm:"name"` tag or its name in snake case; keys no field
names are ignored, and a missing or NULL value leaves the field at its
zero value. A struct field (or pointer to one) takes a contained
belongsTo or hasOne row, a slice of structs a hasMany or belongsToMany
list; integers convert to the field's width, and a value that does not
fit its field is an error. `orm.MapDTO[D](row)` maps a single row the
same way. A type whose pointer has a `DecodeRow(map[string]any) error`
method builds itself instead:

```go
// FestivalSummary is a festival as a public API returns it: a plain
// struct, not an entity, with the names of its acts.
type FestivalSummary struct {
	ID   int
	Name string
	Acts []ActSummary
}

// ActSummary is an act in a FestivalSummary.
type ActSummary struct {
	Name string
}

// FestivalSummaries reads the festivals and their acts straight into
// summaries: each row, and each contained act, is mapped by field name.
func FestivalSummaries(ctx context.Context, festivals *orm.Table[Festival]) ([]FestivalSummary, error) {
	return orm.ProjectAs[FestivalSummary](festivals.Find().Contain("Acts").OrderByAsc("Festivals.name")).All(ctx)
}
```

## Entities as plain data

`orm.ToArray(e)` returns the visible fields by name, with the entities
an association holds turned into maps of their own (a list of them into
a `[]any`), for code that wants data rather than a struct:

```go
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
```

Encoding an entity with `encoding/json` gives the same fields when they
are tagged with their column names (`json:"title"`). An entity that
leads back to itself through its associations is `nil` at the point
where the cycle closes.

## Changes and rejected values

Besides errors and dirty fields, `orm.Entity` remembers two kinds of
value that are no longer in the struct:

- the **original** of a field: the value it had before `PatchEntity`
  or `orm.SetColumnValue` first changed it since the entity was read or
  saved. `e.HasOriginal(field)` says whether there is one, and
  `orm.Original(e, field)` returns it, or the current value when the
  field has not changed. `orm.ExtractOriginalChanged(e, fields)` lists
  only the fields whose value really moved.
- the **invalid** value of a field: what the request sent for a field
  that failed validation (or the value of a field an application rule
  broke on). `PatchEntity` leaves the field as it was and keeps the
  rejected value in `e.InvalidField(field)` and `e.Invalid()`.

```go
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
```

The first change wins: patching "Spring" to "Spring Gala" and then to
"Spring Gala Night" leaves "Spring" as the original. Saving the entity,
or `e.Clean()`, forgets the originals and the invalid values, and so
does `e.SetDirty(field, false)` for one field.

For stored entities loaded from the database, `Table.Save` automatically
detects direct Go struct assignments (such as `c.Title = "x"`) against its
hydrated snapshot and records the snapshot value as the original during `Save`.
Use `orm.SetColumnValue(c, "title", "x")` when you need `orm.Original` before
`Save` runs. `orm.Extract(e, fields, onlyDirty)` reads several fields by name
at once.

## Reading fields by name

Code that does not know the entity's type, such as a template or a
behavior, reads fields by their column or property name:

- `orm.Has(e, "venue", "doors")` says whether the entity has every
  named field at all; a field holding nil is still there.
- `orm.HasValue(e, "venue")` says whether a field holds something: nil,
  an `sql.Null` that is not valid, the empty string and an empty list
  are nothing, while 0, false and "0" are values.
- `orm.FieldErrorsAt(e, "support.1.name")` follows association
  properties and list positions to a field's errors, the path a form
  input uses; `orm.ErrorsAt(e, "support")` returns the errors of the
  entities an association holds.

```go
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
```

`orm.SetColumnValue` marks a field dirty only when its value changes,
as `PatchEntity` does: setting a stored concert's title to the title it
has, or its time to the same moment in another zone, leaves nothing for
`Save` to write.
