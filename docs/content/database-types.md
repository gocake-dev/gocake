---
title: "Database Types"
linkTitle: "Types"
group: "Database"
weight: 30
description: "How column values convert between Go and the database: the built-in types and the Go values they give, converting request data, column types of your own, JSON and enum columns, and date-time columns kept in UTC."
---

Package `github.com/gocake-dev/gocake/database` converts each value
that goes to or comes from a column through a named type: "integer",
"datetime", "json" and so on. Queries name the types of their fields (the
types argument of `Where`, `Insert`, `Update`; a select's
`SelectTypeMap`), and the type turns a Go value into what the driver
binds, and what the driver reads into the Go value the application gets.

| CakePHP | gocake |
|---|---|
| `TypeInterface` | `database.Type` |
| `toDatabase()`, `toPHP()`, `marshal()` | `ToDatabase(v, driver)`, `ToGo(v, driver)`, `Marshal(v)` |
| `BaseType`, extended by a type of your own | `database.NamedType`, embedded |
| `TypeFactory::build('date')` | `database.BuildType("date")` |
| `TypeFactory::map('tags', TagsType::class)` | `database.MapType("tags", constructor)` |
| `TypeFactory::set('datetime', $instance)` | `database.SetType("datetime", t)` |
| `TypeMap` | `*database.TypeMap` |
| `EnumType::from(Status::class)` | `database.EnumTypeFrom[Status]()` |
| `EnumLabelInterface`, `EnumLabelTrait` | `database.EnumLabeler`, `database.EnumLabel` |
| Chronos `Date`, `ChronosTime` | `database.Date`, `database.TimeOfDay` |
| an `InvalidArgumentException` from a type | an error wrapping `database.ErrTypeConversion` |

## The built-in types

Every type name CakePHP maps is mapped. A name nothing is mapped to
converts as a string.

| Type names | Go value |
|---|---|
| string, text, char, inet, ... | `string` |
| integer, biginteger, smallinteger, tinyinteger, year | `int64` |
| float | `float64` |
| decimal | `string`, so no digit is lost |
| boolean | `bool` |
| binary | `[]byte` |
| uuid, binaryuuid | `string`; binaryuuid is stored as 16 bytes |
| json | `map[string]any`, `[]any`, `int64`, `float64`, `string`, `bool` or nil |
| date | `database.Date` |
| time | `database.TimeOfDay` |
| datetime, timestamp, datetimefractional, timestampfractional, timestamptimezone | `time.Time` |

`database.Date` and `database.TimeOfDay` are values of their own rather
than a `time.Time`, because a date kept as midnight in one zone is a
different day in another. Both compare with `==`, encode as JSON text,
and can be scanned and bound with `database/sql` directly; `DateOf`,
`TimeOfDayOf`, `Date.In` and `TimeOfDay.On` convert to and from
`time.Time`.

Give a decimal its value as text. A `float64` given for one, as a field
value or in a condition, is written with 14 significant digits (so
`0.1234567890123456789` becomes `"0.12345678901235"`), the precision
CakePHP writes a float with; a condition with the same float then finds
the row it was saved to. A type of your own can choose how its value is
bound in the same way by implementing `database.StatementValuer`.

## Reading request data

`Marshal` turns what a form sends into the type's Go value, and returns
nil when it is not one:

```go
// VisitDate reads the date a visitor typed into a form. The "date" type's
// Marshal takes "2006-01-02" text (or a year/month/day map) and returns a
// database.Date; anything else is not a date.
func VisitDate(form any) (database.Date, bool) {
	d, ok := database.BuildType("date").Marshal(form).(database.Date)
	return d, ok
}
```

`BuildType` builds a type once per name and returns that same instance
to every caller, so configure a copy and `SetType` it rather than
changing the shared one.

## A column type of your own

A type of your own embeds `database.NamedType` (which gives it `Name`,
`BaseType` and a `NewID` that makes no keys) and implements the three
conversions. `MapType` makes its name usable anywhere a type name is:

```go
// TagsType stores a list of tags as one comma-separated text column.
type TagsType struct {
	database.NamedType
}

// ToDatabase joins the tags with commas; nil is NULL.
func (TagsType) ToDatabase(value any, _ database.Driver) (any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []string:
		return strings.Join(v, ","), nil
	}
	return nil, fmt.Errorf("%w: tags must be a []string, not %T", database.ErrTypeConversion, value)
}
```

`ToGo` splits the stored text again, and `Marshal` reads a form's
`"go, web"` as `[]string{"go", "web"}`. The constructor given to
`MapType` builds the type for its name:

```go
// MapTagsType maps the column type "tags" to TagsType.
func MapTagsType() {
	database.MapType("tags", func(name string) database.Type {
		return TagsType{database.NewNamedType(name)}
	})
}
```

With the type mapped, a write and a read name it like any other:

```go
// SaveTags writes a post's tags and reads them back as the "tags" type
// returns them.
func SaveTags(ctx context.Context, conn *database.Connection, postID int64, tags []string) ([]string, error) {
	if _, err := conn.Update(ctx, "posts",
		map[string]any{"tags": tags}, map[string]any{"id": postID},
		map[string]string{"tags": "tags", "id": "integer"}); err != nil {
		return nil, err
	}
	q := conn.SelectQuery().Select("tags").From("posts").Where(map[string]any{"id": postID})
	q.SelectTypeMap().SetTypes(map[string]string{"tags": "tags"})
	rows, err := q.All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0]["tags"].([]string), nil
}
```

A type can also convert a whole row's fields at once
(`database.BatchCaster`), say that it needs no conversion when reading
(`database.OptionalConverter`), turn its values into SQL expressions
(`database.ExpressionType`), or declare its own columns in a `CREATE
TABLE` ([`schema.ColumnSchemaAware`](/connections/#column-types-that-declare-their-own-columns)).

## JSON columns

The "json" type encodes any Go value with `encoding/json` when writing,
with the escapes CakePHP writes (`"\/"`, `"é"`), and decodes when
reading. Whole numbers come back as `int64`, other numbers as `float64`,
and text that is not JSON as nil:

```go
// SaveSettings stores a user's settings as JSON text and reads them back
// decoded: objects come back as map[string]any, whole numbers as int64.
func SaveSettings(ctx context.Context, conn *database.Connection, userID int64, settings map[string]any) (map[string]any, error) {
	if _, err := conn.Insert(ctx, "user_settings",
		map[string]any{"user_id": userID, "settings": settings},
		map[string]string{"user_id": "integer", "settings": "json"}); err != nil {
		return nil, err
	}
	q := conn.SelectQuery().Select("settings").From("user_settings").Where(map[string]any{"user_id": userID})
	q.SelectTypeMap().SetTypes(map[string]string{"settings": "json"})
	rows, err := q.All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	settings, _ = rows[0]["settings"].(map[string]any)
	return settings, nil
}
```

An ORM entity reads a json column into a map, slice or `any` field
(decoded, typed maps and slices included) or into a string field (the
text). SQLite has no JSON type: a column declared `JSON` or `JSON_TEXT`
is text there unless the application turns on
`ORM.mapJsonTypeForSqlite`. MariaDB stores JSON as `LONGTEXT`, so its
JSON columns are text too.

```go
// UseJSONColumnsOnSqlite makes SQLite columns declared JSON or JSON_TEXT
// describe as json, so that the ORM encodes and decodes them; without it
// they are plain text on SQLite.
func UseJSONColumnsOnSqlite() error {
	return core.AppConfig().Write("ORM.mapJsonTypeForSqlite", true)
}

// Profile is a row of profiles. Its links column is JSON: a map, slice or
// any field holds the decoded value, a string field would hold the text.
type Profile struct {
	orm.Entity
	ID    int               `json:"id"`
	Links map[string]string `json:"links"`
}
```

`(*database.JSONType).SetEncodingOptions` and `SetDecodingOptions` take
`database.JSONOptions` flags in place of PHP's `JSON_*` constants
(`UnescapedSlashes`, `UnescapedUnicode`, `PrettyPrint`, `BigIntAsString`,
...).

## A table's schema and its column types

A table describes its database table once, on first use, and keeps the
`*schema.TableSchema`: `Schema(ctx)` returns the same object every
time. The types of its columns are the types the table writes and reads
values with, so a table can change one, before its first query, to treat
a column differently from how the database declares it. Here a `TEXT`
column holds JSON on every database:

```go
// PreferencesTable types its TEXT values column as json, so the table
// encodes and decodes it on every database. The table reads its schema
// once and keeps it; a change made before the table's first query is
// the type it binds and hydrates with.
type PreferencesTable struct{ *orm.Table[Preference] }

// NewPreferencesTable returns the table with the values column typed.
func NewPreferencesTable(ctx context.Context, connection string) (*PreferencesTable, error) {
	t := &PreferencesTable{orm.NewTable[Preference](orm.TableConfig{Alias: "Preferences", Connection: connection})}
	s, err := t.Schema(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.SetColumnType("values", "json"); err != nil {
		return nil, err
	}
	return t, nil
}
```

`SetSchema(s)` gives a table a schema the application built or described
itself, in place of reading the database, and forgets the types built
from the previous one. Every field a query selects is aliased
`Alias__column`; when one of those names is longer than the database
allows (63 characters on PostgreSQL, 256 on MySQL), `Schema` and
`SetSchema` fail with an `*orm.AliasLengthError` naming the column.
A schema changed by a migration while the application runs is seen
after a restart.

## Enum columns

Go has no enum, so an enum is a named string or integer type with an
`EnumCases` method that lists every case; that list is how a value read
from the database is checked:

```go
// Status is the state of a post, stored as its text.
type Status string

// The statuses a post can have.
const (
	Draft         Status = "draft"
	PendingReview Status = "pending_review"
	Published     Status = "published"
)

// EnumCases lists every status, so that a value read from the database
// can be checked. Published carries a label of its own.
func (Status) EnumCases() []database.EnumCase[Status] {
	return []database.EnumCase[Status]{
		{Name: "Draft", Value: Draft},
		{Name: "PendingReview", Value: PendingReview},
		{Name: "Published", Value: Published, Label: "Live"},
	}
}

// Label is the status as a person reads it: its label, or its name
// humanized ("Pending Review").
func (s Status) Label() string { return database.EnumLabel(s) }
```

`database.EnumTypeFrom[Status]()` registers the type and returns its
name, to use as the column's type. Values are bound as their text (or
integer), and read back as a `Status`; a value that is not a case is an
error both ways:

```go
// TitlesByStatus registers the enum type of Status and returns the titles
// of the posts with a status, each with the status read back as a Status.
func TitlesByStatus(ctx context.Context, conn *database.Connection, status Status) (map[string]Status, error) {
	statusType, err := database.EnumTypeFrom[Status]()
	if err != nil {
		return nil, err
	}
	q := conn.SelectQuery().Select("title", "status").From("posts").
		Where(map[string]any{"status": status}, map[string]string{"status": statusType})
	q.SelectTypeMap().SetTypes(map[string]string{"status": statusType})
	rows, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	titles := map[string]Status{}
	for _, row := range rows {
		titles[row["title"].(string)] = row["status"].(Status)
	}
	return titles, nil
}
```

Labels are not translated yet: that waits for the I18n package.

## Date-time columns and time zones

A "datetime" type writes a `time.Time` as it is and reads text without a
zone in `time.Local`. Three zones change that, each set on a
`*database.DateTimeType`: the database zone (values are written in it and
read from it), the user zone (request data without a zone of its own is
read in it), and the default zone (the zone of the values the type
returns). To keep every stored time in UTC:

```go
// StoreTimesInUTC makes every "datetime" column hold UTC, whatever zone a
// time.Time is in when it is written, and read back in the zone loc. Form
// input without a zone of its own is read in loc too. The shared type is
// cloned, configured and set in its place, before any query uses it.
func StoreTimesInUTC(loc *time.Location) {
	t := database.BuildType("datetime").(*database.DateTimeType).Clone().
		SetDatabaseTimezone(time.UTC).
		SetUserTimezone(loc).
		SetDefaultTimezone(loc)
	database.SetType("datetime", t)
}
```

Set types up when the application starts: the setters are not safe to
call while queries use the type. `SetKeepDatabaseTimezone(true)` returns
values in the zone they were read in instead.

## Errors

A value a type cannot convert is an error wrapping
`database.ErrTypeConversion`, returned by the query that tried to bind or
read it; test for it with `errors.Is`. Where a database value cannot be
a value of the type, such as JSON text that does not parse, the type
reads nil instead, as CakePHP does.
