package tabletest

import (
	"context"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
)

// Moment is an entity of a moments table whose at column SQLite stores
// as text.
type Moment struct {
	orm.Entity
	ID int
	At *time.Time
}

// SQLite keeps TIMESTAMP values as whatever text was written, so rows
// written by other tools come back in every form the drivers produce.
// The ORM reads them through the column's DateTimeType, the parser
// CakePHP's type uses, instead of a list of layouts of its own (REV-85c);
// text without a zone is in the connection's session zone (UTC here).
func TestReadDateTimeTextForms(t *testing.T) {
	ctx := context.Background()
	name := ormtest.SqliteSchema(t, "CREATE TABLE moments (id INTEGER PRIMARY KEY, at TIMESTAMP NULL)")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	want := map[int]time.Time{
		1: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
		2: time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC),
		3: time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("", 2*3600)),
		4: time.Date(2026, 3, 4, 5, 6, 7, 500000000, time.FixedZone("", -5*3600)),
		5: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
		6: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
		7: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC),
	}
	for id, text := range map[int]string{
		1: "2026-03-04 05:06:07",
		2: "2026-03-04 05:06:07.123456",
		3: "2026-03-04 05:06:07+02:00",
		4: "2026-03-04T05:06:07.5-05:00",
		5: "2026-03-04T05:06:07Z",
		6: "2026-03-04T05:06:07",
		7: "2026-03-04",
	} {
		if _, err := conn.Execute(ctx, "INSERT INTO moments (id, at) VALUES (?, ?)", id, text); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Execute(ctx, "INSERT INTO moments (id, at) VALUES (8, NULL)"); err != nil {
		t.Fatal(err)
	}
	moments := orm.NewTable[Moment](orm.TableConfig{Alias: "Moments", Connection: name})
	rows, err := moments.Find().All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 8 {
		t.Fatalf("read %d rows, want 8", len(rows))
	}
	for _, m := range rows {
		if m.ID == 8 {
			if m.At != nil {
				t.Errorf("NULL read as %v", *m.At)
			}
			continue
		}
		if m.At == nil || !m.At.Equal(want[m.ID]) {
			t.Errorf("row %d: at = %v, want %v", m.ID, m.At, want[m.ID])
		}
	}
}

// Request data for a time.Time field is read by the column's
// DateTimeType::marshal: the forms an HTML datetime-local or date input
// and an API client send, text without a zone in the default zone, and
// text the type does not read is no time at all.
func TestPatchEntityDateTimeText(t *testing.T) {
	ctx := context.Background()
	name := ormtest.SqliteSchema(t, "CREATE TABLE moments (id INTEGER PRIMARY KEY, at DATETIME NULL)")
	moments := orm.NewTable[Moment](orm.TableConfig{Alias: "Moments", Connection: name})
	for text, want := range map[string]time.Time{
		"2026-03-04 05:06":                 time.Date(2026, 3, 4, 5, 6, 0, 0, time.Local),
		"2026-03-04 05:06:07":              time.Date(2026, 3, 4, 5, 6, 7, 0, time.Local),
		"2026-03-04T05:06":                 time.Date(2026, 3, 4, 5, 6, 0, 0, time.Local),
		"2026-03-04T05:06:07+02:00":        time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("", 2*3600)),
		"2026-03-04T05:06:07.250000-05:00": time.Date(2026, 3, 4, 5, 6, 7, 250000000, time.FixedZone("", -5*3600)),
		"2026-03-04":                       time.Date(2026, 3, 4, 0, 0, 0, 0, time.Local),
	} {
		m, err := moments.NewEntity(ctx, map[string]any{"at": text})
		if err != nil {
			t.Fatal(err)
		}
		if m.At == nil || !m.At.Equal(want) {
			t.Errorf("%q: at = %v, want %v", text, m.At, want)
		}
	}
	for _, text := range []string{"yesterday", "04/03/2026", "", "2026-03-04 05"} {
		m, err := moments.NewEntity(ctx, map[string]any{"at": text})
		if err != nil {
			t.Fatal(err)
		}
		if m.At != nil {
			t.Errorf("%q: at = %v, want nil", text, *m.At)
		}
	}
}
