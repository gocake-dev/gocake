package tabletest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// cents is an application's own column type: a struct read with Scan and
// written with Value, stored as an integer.
type cents struct{ n int64 }

func (c cents) Value() (driver.Value, error) { return c.n, nil }

func (c *cents) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*c = cents{}
	case int64:
		c.n = v
	default:
		return fmt.Errorf("cents: cannot scan %T", src)
	}
	return nil
}

// Booking has columns of types database/sql reads with Scan and writes
// with Value: the database package's date types, sql.Null[T], a pointer
// to one and a type of the application's own.
type Booking struct {
	orm.Entity
	ID     int
	Day    database.Date
	Starts database.TimeOfDay
	Ends   sql.Null[database.TimeOfDay]
	Note   sql.Null[string]
	Seats  sql.Null[int64]
	Paid   *database.Date
	Price  cents
}

func connectBookings(t *testing.T, kind, dsn string) (*database.Connection, string) {
	t.Helper()
	name := fmt.Sprintf("orm_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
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
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	if _, err := conn.Execute(context.Background(), "CREATE TABLE bookings (id "+pk+", day DATE, starts TIME, ends TIME, note VARCHAR(50), seats INTEGER, paid DATE, price INTEGER)"); err != nil {
		t.Fatal(err)
	}
	return conn, name
}

// A field whose type has Scan and Value is a column, not an association:
// it is selected, read with Scan (NULL included) and written with Value,
// so nullable columns (sql.Null[T]), dates without a time and an
// application's own types round-trip through Save and Get on every
// database.
func TestScannerValuerFieldsAreColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, name := connectBookings(t, kind, dsn)
		bookings := orm.NewTable[Booking](orm.TableConfig{Alias: "Bookings", Connection: name})

		paid := database.NewDate(2026, 3, 1)
		full := &Booking{
			Day:    database.NewDate(2026, 3, 14),
			Starts: database.NewTimeOfDay(9, 30, 0, 0),
			Ends:   sql.Null[database.TimeOfDay]{V: database.NewTimeOfDay(17, 45, 5, 0), Valid: true},
			Note:   sql.Null[string]{V: "window seat", Valid: true},
			Seats:  sql.Null[int64]{V: 0, Valid: true},
			Paid:   &paid,
			Price:  cents{n: 1250},
		}
		empty := &Booking{Day: database.NewDate(2026, 3, 15), Starts: database.NewTimeOfDay(8, 0, 0, 0)}
		for _, b := range []*Booking{full, empty} {
			if ok, err := bookings.Save(ctx, b); err != nil || !ok {
				t.Fatalf("Save = %v, %v", ok, err)
			}
		}

		rows, err := conn.SelectQuery().Select("note").From("bookings").Where(map[string]any{"id": full.ID}).All(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("select = %v, %v", rows, err)
		}
		if stored := fmt.Sprintf("%s", rows[0]["note"]); stored != "window seat" {
			t.Errorf("note stored as %q, want %q", stored, "window seat")
		}

		got, err := bookings.Get(ctx, full.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Day != full.Day || got.Starts != full.Starts || got.Ends != full.Ends ||
			got.Note != full.Note || got.Seats != full.Seats || got.Paid == nil || *got.Paid != paid || got.Price != full.Price {
			t.Errorf("Get(full) = %+v, want %+v", *got, *full)
		}

		got, err = bookings.Get(ctx, empty.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Ends.Valid || got.Note.Valid || got.Seats.Valid || got.Paid != nil || got.Price != (cents{}) {
			t.Errorf("Get(empty) read NULLs as %+v, want invalid sql.Null values, a nil *Date and zero cents", *got)
		}

		got.Note = sql.Null[string]{V: "aisle", Valid: true}
		got.SetDirty("note", true)
		if ok, err := bookings.Save(ctx, got); err != nil || !ok {
			t.Fatalf("update = %v, %v", ok, err)
		}
		again, err := bookings.Get(ctx, empty.ID)
		if err != nil {
			t.Fatal(err)
		}
		if again.Note.V != "aisle" || !again.Note.Valid {
			t.Errorf("updated note = %+v, want aisle", again.Note)
		}
	})
}

// Request data reaches such fields through Scan: a date as text, an
// empty form field as NULL.
func TestScannerFieldsFromRequestData(t *testing.T) {
	bookings := orm.NewTable[Booking](orm.TableConfig{Alias: "Bookings"})
	e, err := bookings.NewEntity(context.Background(), map[string]any{"day": "2026-04-01", "note": "", "seats": "3"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Day != database.NewDate(2026, 4, 1) {
		t.Errorf("day = %v, want 2026-04-01", e.Day)
	}
	if e.Note.Valid {
		t.Errorf("an empty note = %+v, want NULL", e.Note)
	}
	if !e.Seats.Valid || e.Seats.V != 3 {
		t.Errorf("seats = %+v, want 3", e.Seats)
	}
}
