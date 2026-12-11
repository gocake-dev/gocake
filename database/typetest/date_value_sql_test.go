package typetest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Date and TimeOfDay are the Go values of date and time columns, so an
// application binds and scans them with database/sql directly, on every
// database, without going through a Type.
func TestDateAndTimeOfDayAreSQLValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE date_values (id INTEGER PRIMARY KEY, d DATE, t TIME)"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = c.Execute(context.Background(), "DROP TABLE date_values") })
		ins := "INSERT INTO date_values (id, d, t) VALUES (?, ?, ?)"
		if _, err := c.Execute(ctx, ins, 1, database.NewDate(2024, 1, 2), database.NewTimeOfDay(13, 45, 10, 0)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := c.Execute(ctx, ins, 2, database.Date{}, sql.Null[database.TimeOfDay]{}); err != nil {
			t.Fatalf("insert zero: %v", err)
		}
		rows, err := c.Query(ctx, "SELECT d, t FROM date_values ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var got []string
		for rows.Next() {
			var d database.Date
			var tod sql.Null[database.TimeOfDay]
			if err := rows.Scan(&d, &tod); err != nil {
				t.Fatalf("scan: %v", err)
			}
			got = append(got, d.String(), tod.V.String())
			if d.IsZero() && tod.Valid {
				t.Errorf("NULL time scanned as valid")
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		want := []string{"2024-01-02", "13:45:10", "0000-00-00", "00:00:00"}
		if len(got) != len(want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("value %d = %s, want %s", i, got[i], want[i])
			}
		}
		nullRows, err := c.Query(ctx, "SELECT t FROM date_values WHERE id = 2")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = nullRows.Close() }()
		if !nullRows.Next() {
			t.Fatal("no row 2")
		}
		var tod database.TimeOfDay
		if err := nullRows.Scan(&tod); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("NULL into TimeOfDay: %v, want ErrTypeConversion", err)
		}
		if err := nullRows.Err(); err != nil {
			t.Fatal(err)
		}
	})
}

// A zero Date marshals as "0000-00-00", so it must read back: otherwise
// a struct with an unset date cannot round-trip through JSON.
func TestZeroDateJSONRoundTrip(t *testing.T) {
	type row struct {
		D database.Date `json:"d"`
	}
	for _, in := range []row{{}, {D: database.NewDate(2024, 2, 29)}} {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var out row
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("unmarshal %s: %v", b, err)
		}
		if out != in {
			t.Errorf("round trip of %s = %v, want %v", b, out, in)
		}
	}
	var d database.Date
	if err := d.UnmarshalText([]byte("2024-13-01")); err == nil {
		t.Error("month 13 read without an error")
	}
}

// CakePHP's DateTimeType fails on a value it cannot format; writing
// NULL silently instead would lose data. Go's own NULL forms (a nil
// pointer, an invalid sql.NullTime) are NULL.
func TestDateTimeTypeToDatabaseRefusesUnknownValues(t *testing.T) {
	typ := database.NewDateTimeType("datetime")
	for _, v := range []any{true, struct{ A int }{1}, []int{1}} {
		if _, err := typ.ToDatabase(v, nil); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("ToDatabase(%#v) error = %v, want ErrTypeConversion", v, err)
		}
	}
	var nilTime *time.Time
	var nilDate *database.Date
	for _, v := range []any{nil, nilTime, nilDate, sql.NullTime{}} {
		got, err := typ.ToDatabase(v, nil)
		if err != nil || got != nil {
			t.Errorf("ToDatabase(%#v) = %v, %v; want NULL", v, got, err)
		}
	}
	got, err := typ.ToDatabase(sql.NullTime{Time: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), Valid: true}, nil)
	if err != nil || got != "2024-01-02 03:04:05" {
		t.Errorf("valid NullTime = %v, %v", got, err)
	}
	for _, typ := range []database.Type{database.NewDateType("date"), database.NewTimeType("time")} {
		got, err := typ.ToDatabase(sql.NullTime{}, nil)
		if err != nil || got != nil {
			t.Errorf("%s: invalid NullTime = %v, %v; want NULL", typ.Name(), got, err)
		}
	}
}
