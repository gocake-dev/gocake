package entities

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/validation"
)

// TestConcertRoundTrip saves concerts with and without the optional
// columns and reads them back, on every database.
func TestConcertRoundTrip(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_sample_" + kind
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE concerts (id "+pk+", title VARCHAR(50), venue VARCHAR(50), day DATE, doors TIME, price INTEGER, notes VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		concerts := NewConcertsTable(name)

		doors := database.NewTimeOfDay(19, 30, 0, 0)
		booked := &Concert{
			Title: "Spring",
			Venue: sql.Null[string]{V: "Town Hall", Valid: true},
			Day:   database.NewDate(2027, 4, 17),
			Doors: &doors,
			Price: 1250,
			Notes: "load in at noon",
		}
		planned := &Concert{Title: "Autumn", Day: database.NewDate(2027, 10, 2)}
		for _, e := range []*Concert{booked, planned} {
			if saved, err := concerts.Save(ctx, e); err != nil || !saved {
				t.Fatalf("Save(%s) = %v, %v", e.Title, saved, err)
			}
		}

		got, err := concerts.Get(ctx, booked.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Venue != booked.Venue || got.Day != booked.Day || got.Doors == nil || *got.Doors != doors ||
			got.Price.String() != "12.50" || got.Notes != "load in at noon" {
			t.Errorf("booked concert read back as %+v", *got)
		}
		got, err = concerts.Get(ctx, planned.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Venue.Valid || got.Doors != nil || got.Price != 0 {
			t.Errorf("planned concert read back as %+v, want no venue, doors or price", *got)
		}
		if hidden := concerts.HiddenFields(); !slices.Equal(hidden, []string{"notes"}) {
			t.Errorf("HiddenFields() = %v, want [notes]", hidden)
		}
	})
}

// TestRetitle patches titles in turn: a change keeps the first title as
// the original, a title that is too long is kept aside as invalid, and
// saving makes the current title the original again.
func TestRetitle(t *testing.T) {
	ctx := context.Background()
	concerts := NewConcertsTable("default")
	c := &Concert{ID: 1, Title: "Spring"}
	c.Clean() // as if read from the database
	steps := []struct{ title, want string }{
		{"Spring", "unchanged"},
		{"Spring Gala", `renamed "Spring" to "Spring Gala"`},
		{"Spring Gala Night", `renamed "Spring" to "Spring Gala Night"`},
		{strings.Repeat("x", 41), `kept "Spring Gala Night", rejected "` + strings.Repeat("x", 41) + `"`},
	}
	for _, s := range steps {
		got, err := Retitle(ctx, concerts, c, s.title)
		if err != nil {
			t.Fatal(err)
		}
		if got != s.want {
			t.Errorf("Retitle(%.12q) = %s; want %s", s.title, got, s.want)
		}
	}
	c.Clean() // as Save does
	if got, err := Retitle(ctx, concerts, c, "Spring Gala Night"); err != nil || got != "unchanged" {
		t.Errorf("after Clean: %s, %v; want unchanged", got, err)
	}
}

// TestMissing reads empty fields and a nested error: a NULL venue and an
// unannounced door time have no value, an empty support list is none
// either, and the second band's name error is found by its path.
func TestMissing(t *testing.T) {
	c := &Concert{Title: "Spring"}
	if got := Missing(c); !slices.Equal(got, []string{"venue", "doors", "support"}) {
		t.Errorf("Missing(bare) = %v", got)
	}
	c.Venue = sql.Null[string]{V: "Hall", Valid: true}
	c.Doors = &database.TimeOfDay{}
	c.Support = []Band{{Name: "Opener"}, {}}
	c.Support[1].SetFieldErrors("name", validation.FieldErrors{{Rule: "required", Message: "name the band"}}, false)
	if got := Missing(c); !slices.Equal(got, []string{"support.1.name: name the band"}) {
		t.Errorf("Missing(announced) = %v", got)
	}
}

// TestAnnounce patches an announced concert: the title changes, the
// closed venue does not, and the feed data has the bands as maps and no
// notes.
func TestAnnounce(t *testing.T) {
	concerts := NewConcertsTable("default")
	c := &Concert{ID: 1, Title: "Spring", Venue: sql.Null[string]{V: "Hall", Valid: true},
		Notes: "load-in at four", Support: []Band{{ID: 2, ConcertID: 1, Name: "Opener"}}}
	c.Clean()
	got, err := Announce(context.Background(), concerts, c, map[string]any{"title": "Spring Gala", "venue": "Barn"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Title != "Spring Gala" || c.Venue.V != "Hall" {
		t.Errorf("title %q, venue %q; want Spring Gala, Hall", c.Title, c.Venue.V)
	}
	if _, ok := got["notes"]; ok || got["title"] != "Spring Gala" {
		t.Errorf("feed data = %v; want the new title and no notes", got)
	}
	bands, _ := got["support"].([]any)
	if len(bands) != 1 || bands[0].(map[string]any)["name"] != "Opener" {
		t.Errorf("support = %#v; want one map named Opener", got["support"])
	}
}

// TestEditTitles matches rows to concerts by id, in any order, and sets
// only their titles.
func TestEditTitles(t *testing.T) {
	concerts := NewConcertsTable("default")
	spring := &Concert{ID: 1, Title: "Spring", Notes: "a"}
	autumn := &Concert{ID: 2, Title: "Autumn", Notes: "b"}
	spring.Clean()
	autumn.Clean()
	got, err := EditTitles(context.Background(), concerts, []*Concert{spring, autumn}, []any{
		map[string]any{"id": "2", "title": "Autumn Nights", "notes": "changed"},
		map[string]any{"id": "1", "title": "Spring Gala"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != spring || got[1] != autumn {
		t.Fatalf("got %v; want the two stored concerts", got)
	}
	if spring.Title != "Spring Gala" || autumn.Title != "Autumn Nights" || autumn.Notes != "b" {
		t.Errorf("spring %q, autumn %q (notes %q)", spring.Title, autumn.Title, autumn.Notes)
	}
}

// TestRebill renames the band a row names by id, adds the row without an
// id, and ignores the rest of the data.
func TestRebill(t *testing.T) {
	concerts := NewConcertsTable("default")
	c := &Concert{ID: 1, Title: "Spring", Support: []Band{{ID: 7, ConcertID: 1, Name: "Opener"}}}
	c.Clean()
	c.Support[0].Clean()
	err := Rebill(context.Background(), concerts, c, map[string]any{
		"title": "ignored",
		"support": []any{
			map[string]any{"name": "Late Addition", "concert_id": 9},
			map[string]any{"id": "7", "name": "The Openers"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Title != "Spring" || !c.IsDirty("support") || len(c.Support) != 2 {
		t.Fatalf("concert %q, dirty %v, support %+v", c.Title, c.Dirty(), c.Support)
	}
	if c.Support[0].ID != 7 || c.Support[0].Name != "The Openers" || c.Support[1].ID != 0 || c.Support[1].Name != "Late Addition" || c.Support[1].ConcertID != 0 {
		t.Errorf("support %+v; want band 7 renamed, then the new band with only its name", c.Support)
	}
}
