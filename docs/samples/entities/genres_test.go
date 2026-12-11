package entities

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestGenresByCode reads a genre's performers through the junction's
// genre codes, and links one more, which writes the code, on every
// database.
func TestGenresByCode(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_genres_" + kind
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
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"CREATE TABLE genres (id INTEGER PRIMARY KEY, code VARCHAR(10) NOT NULL, name VARCHAR(20))",
			"INSERT INTO genres VALUES (1, 'folk', 'Folk'), (2, 'jazz', 'Jazz')",
			"CREATE TABLE performers (id INTEGER PRIMARY KEY, name VARCHAR(20))",
			"INSERT INTO performers VALUES (1, 'The Lanterns'), (2, 'Mira'), (3, 'Duo Ost')",
			"CREATE TABLE performer_genres (genre_code VARCHAR(10) NOT NULL, performer_id INTEGER NOT NULL)",
			"INSERT INTO performer_genres VALUES ('folk', 1), ('jazz', 2), ('folk', 2)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		genres, byCode := NewGenresTable(name)
		folk, err := genres.Find().Where(map[string]any{"Genres.code": "folk"}).Contain("Performers").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids := func(g *Genre) []int {
			var out []int
			for _, p := range g.Performers {
				out = append(out, p.ID)
			}
			slices.Sort(out)
			return out
		}
		if got := ids(folk); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("folk performers %v, want [1 2]", got)
		}
		if ok, err := byCode.Link(ctx, folk, []Performer{{ID: 3}}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		folk, err = genres.Find().Where(map[string]any{"Genres.code": "folk"}).Contain("Performers").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(folk); !slices.Equal(got, []int{1, 2, 3}) {
			t.Fatalf("folk performers after Link %v, want [1 2 3]", got)
		}
	})
}
