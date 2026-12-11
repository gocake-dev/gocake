package dbtypes

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestVisitDate shows that form text in the date layout becomes a Date
// and that other text is not a date.
func TestVisitDate(t *testing.T) {
	if d, ok := VisitDate("2026-12-07"); !ok || d != (database.Date{Year: 2026, Month: time.December, Day: 7}) {
		t.Errorf("VisitDate(2026-12-07) = %v, %v", d, ok)
	}
	if d, ok := VisitDate("7 December"); ok {
		t.Errorf("VisitDate(7 December) = %v, want no date", d)
	}
}

// TestTagsMarshal shows the custom type reading form text and refusing
// a value it cannot store.
func TestTagsMarshal(t *testing.T) {
	tags := TagsType{database.NewNamedType("tags")}
	if got := tags.Marshal("go, web , ,sql"); !slices.Equal(got.([]string), []string{"go", "web", "sql"}) {
		t.Errorf("Marshal = %v", got)
	}
	if _, err := tags.ToDatabase(42, nil); !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("ToDatabase(42) error = %v, want ErrTypeConversion", err)
	}
}

// TestColumnTypes runs the page's code on each database: tags stored as
// text and read back as a list, settings stored as JSON and decoded,
// statuses bound and read as a Go enum, and times written in UTC.
func TestColumnTypes(t *testing.T) {
	constructors := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(constructors) })
	MapTagsType()

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		datetime := "DATETIME"
		if kind == "postgres" {
			datetime = "TIMESTAMP"
		}
		for _, stmt := range []string{
			"CREATE TABLE posts (id INTEGER PRIMARY KEY, title VARCHAR(100), status VARCHAR(20), tags TEXT, created " + datetime + ")",
			"CREATE TABLE user_settings (user_id INTEGER PRIMARY KEY, settings TEXT)",
			"INSERT INTO posts (id, title, status) VALUES (1, 'First', 'published'), (2, 'Second', 'draft'), (3, 'Third', 'published')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}

		tags, err := SaveTags(ctx, conn, 1, []string{"go", "sql"})
		if err != nil || !slices.Equal(tags, []string{"go", "sql"}) {
			t.Errorf("SaveTags = %v, %v; want [go sql]", tags, err)
		}

		settings, err := SaveSettings(ctx, conn, 7, map[string]any{"theme": "dark", "page_size": 20})
		if err != nil || settings["theme"] != "dark" || settings["page_size"] != int64(20) {
			t.Errorf("SaveSettings = %#v, %v", settings, err)
		}

		titles, err := TitlesByStatus(ctx, conn, Published)
		if err != nil || len(titles) != 2 || titles["First"] != Published || titles["Third"] != Published {
			t.Errorf("TitlesByStatus(Published) = %v, %v", titles, err)
		}
		if _, err := TitlesByStatus(ctx, conn, Status("archived")); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("binding a status that is not a case: error = %v, want ErrTypeConversion", err)
		}

		original := database.BuildType("datetime")
		t.Cleanup(func() { database.SetType("datetime", original) })
		paris := time.FixedZone("CEST", 2*60*60)
		StoreTimesInUTC(paris)
		written := time.Date(2026, 7, 1, 12, 0, 0, 0, paris)
		if _, err := conn.Update(ctx, "posts", map[string]any{"created": written}, map[string]any{"id": 2},
			map[string]string{"created": "datetime", "id": "integer"}); err != nil {
			t.Fatal(err)
		}
		q := conn.SelectQuery().Select("id", "created").From("posts").
			Where("created = '2026-07-01 10:00:00'")
		q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "created": "datetime"})
		rows, err := q.All(ctx)
		if err != nil || len(rows) != 1 || rows[0]["id"] != int64(2) {
			t.Fatalf("post stored at 10:00 UTC: %v, %v", rows, err)
		}
		read := rows[0]["created"].(time.Time)
		if !read.Equal(written) || read.Location() != paris {
			t.Errorf("created read back as %v, want %v in the zone given", read, written)
		}
	})
}

// TestStatusLabels shows a case's own label and a humanized name.
func TestStatusLabels(t *testing.T) {
	for s, want := range map[Status]string{Draft: "Draft", PendingReview: "Pending Review", Published: "Live"} {
		if got := s.Label(); got != want {
			t.Errorf("%s.Label() = %q, want %q", s, got, want)
		}
	}
}
