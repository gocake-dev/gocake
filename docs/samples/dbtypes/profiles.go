package dbtypes

import (
	"context"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/orm"
)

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

// SaveLinks stores a profile's links as JSON and reads them back.
func SaveLinks(ctx context.Context, profiles *orm.Table[Profile], links map[string]string) (map[string]string, error) {
	p := &Profile{Links: links}
	if _, err := profiles.Save(ctx, p); err != nil {
		return nil, err
	}
	stored, err := profiles.Get(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	return stored.Links, nil
}

// Preference is a row of preferences, whose values column is plain TEXT.
type Preference struct {
	orm.Entity
	ID     int            `json:"id"`
	Values map[string]any `json:"values"`
}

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
