package savetest

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type dealWithTimeDate struct {
	orm.Entity
	ID            int        `orm:"id"`
	Title         string     `orm:"title"`
	ExpectedClose *time.Time `orm:"expected_close"`
}

func (dealWithTimeDate) Accessible() map[string]bool {
	return map[string]bool{"title": true, "expected_close": true}
}

type dealWithCalendarDate struct {
	orm.Entity
	ID            int            `orm:"id"`
	Title         string         `orm:"title"`
	ExpectedClose *database.Date `orm:"expected_close"`
}

func (dealWithCalendarDate) Accessible() map[string]bool {
	return map[string]bool{"title": true, "expected_close": true}
}

// DATE columns must preserve calendar dates without timezone shifting across
// both positive and negative host UTC offsets, and clearing to "" must store NULL.
func TestDateColumnPreservesCalendarDateAcrossTimezones(t *testing.T) {
	ctx := context.Background()
	zones := []struct {
		name string
		loc  *time.Location
	}{
		{"UTC+2", time.FixedZone("EET", 2*3600)},
		{"UTC-5", time.FixedZone("EST", -5*3600)},
	}

	origLocal := time.Local
	t.Cleanup(func() { time.Local = origLocal })

	for _, z := range zones {
		t.Run(z.name, func(t *testing.T) {
			time.Local = z.loc

			connName := "date_tz_" + z.name
			cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "dates.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			if err := datasource.SetConfig(connName, cfg); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { datasource.Drop(connName) })
			raw, err := datasource.Get(connName)
			if err != nil {
				t.Fatal(err)
			}
			conn := raw.(*database.Connection)
			if _, err := conn.Execute(ctx, "CREATE TABLE deals (id INTEGER PRIMARY KEY AUTOINCREMENT, title VARCHAR(100) NOT NULL, expected_close DATE NULL)"); err != nil {
				t.Fatal(err)
			}

			t.Run("time_Time", func(t *testing.T) {
				table := orm.NewTable[dealWithTimeDate](orm.TableConfig{Alias: "Deals", Table: "deals", Connection: connName})
				d, err := table.NewEntity(ctx, map[string]any{"title": "Acme", "expected_close": "2027-01-20"})
				if err != nil {
					t.Fatal(err)
				}
				if d.ExpectedClose == nil || d.ExpectedClose.Format(time.DateOnly) != "2027-01-20" {
					t.Fatalf("marshalled ExpectedClose = %v, want 2027-01-20", d.ExpectedClose)
				}
				if ok, err := table.Save(ctx, d); !ok || err != nil {
					t.Fatalf("Save: %v %v", ok, err)
				}
				got, err := table.Get(ctx, d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.ExpectedClose == nil || got.ExpectedClose.Format(time.DateOnly) != "2027-01-20" || got.ExpectedClose.Location() != time.UTC {
					t.Fatalf("loaded ExpectedClose = %v, want 2027-01-20 UTC", got.ExpectedClose)
				}

				// Clearing a nullable date input ("") must persist NULL.
				if err := table.PatchEntity(ctx, got, map[string]any{"expected_close": ""}); err != nil {
					t.Fatal(err)
				}
				if ok, err := table.Save(ctx, got); !ok || err != nil {
					t.Fatalf("Save clear: %v %v", ok, err)
				}
				cleared, err := table.Get(ctx, d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if cleared.ExpectedClose != nil {
					t.Fatalf("cleared ExpectedClose = %v, want nil (NULL)", cleared.ExpectedClose)
				}
			})

			t.Run("database_Date", func(t *testing.T) {
				table := orm.NewTable[dealWithCalendarDate](orm.TableConfig{Alias: "DealsDate", Table: "deals", Connection: connName})
				d, err := table.NewEntity(ctx, map[string]any{"title": "Beta", "expected_close": "2027-01-20"})
				if err != nil {
					t.Fatal(err)
				}
				if d.ExpectedClose == nil || d.ExpectedClose.String() != "2027-01-20" {
					t.Fatalf("marshalled ExpectedClose = %v, want 2027-01-20", d.ExpectedClose)
				}
				if ok, err := table.Save(ctx, d); !ok || err != nil {
					t.Fatalf("Save: %v %v", ok, err)
				}
				got, err := table.Get(ctx, d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.ExpectedClose == nil || got.ExpectedClose.String() != "2027-01-20" {
					t.Fatalf("loaded ExpectedClose = %v, want 2027-01-20", got.ExpectedClose)
				}

				if err := table.PatchEntity(ctx, got, map[string]any{"expected_close": ""}); err != nil {
					t.Fatal(err)
				}
				if ok, err := table.Save(ctx, got); !ok || err != nil {
					t.Fatalf("Save clear: %v %v", ok, err)
				}
				cleared, err := table.Get(ctx, d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if cleared.ExpectedClose != nil {
					t.Fatalf("cleared ExpectedClose = %v, want nil (NULL)", cleared.ExpectedClose)
				}
			})
		})
	}
}
