// Package dbtypes is the sample of the Database types page: converting
// request data with a type, a column type of the application's own, JSON
// and enum columns, and date-time columns kept in UTC.
package dbtypes

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// VisitDate reads the date a visitor typed into a form. The "date" type's
// Marshal takes "2006-01-02" text (or a year/month/day map) and returns a
// database.Date; anything else is not a date.
func VisitDate(form any) (database.Date, bool) {
	d, ok := database.BuildType("date").Marshal(form).(database.Date)
	return d, ok
}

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

// ToGo splits the stored text back into tags; NULL and "" have none.
func (TagsType) ToGo(value any, _ database.Driver) (any, error) {
	var text string
	switch v := value.(type) {
	case nil:
		return []string(nil), nil
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return nil, fmt.Errorf("%w: tags column read as %T", database.ErrTypeConversion, value)
	}
	if text == "" {
		return []string(nil), nil
	}
	return strings.Split(text, ","), nil
}

// Marshal reads the tags of a form field, "go, web , sql", trimming each
// one and dropping empty ones. A []string is kept; anything else is nil.
func (TagsType) Marshal(value any) any {
	switch v := value.(type) {
	case []string:
		return v
	case string:
		var tags []string
		for _, tag := range strings.Split(v, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				tags = append(tags, tag)
			}
		}
		return tags
	}
	return nil
}

// MapTagsType maps the column type "tags" to TagsType.
func MapTagsType() {
	database.MapType("tags", func(name string) database.Type {
		return TagsType{database.NewNamedType(name)}
	})
}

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
