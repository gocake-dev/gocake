package savetest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Shift has a date-time column without a zone (starts_at) and one the
// database keeps as an instant (stamp: MySQL TIMESTAMP, PostgreSQL
// TIMESTAMPTZ).
type Shift struct {
	orm.Entity
	ID       int
	StartsAt time.Time
	Stamp    *time.Time
}

// connectShifts configures a connection with the session time zone
// timezone ("" for none) and creates the shifts table.
func connectShifts(t *testing.T, kind, dsn, timezone string) (*database.Connection, string) {
	t.Helper()
	name := fmt.Sprintf("orm_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if timezone != "" {
		config["timezone"] = timezone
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
	ddl := map[string]string{
		"sqlite":   "CREATE TABLE shifts (id INTEGER PRIMARY KEY AUTOINCREMENT, starts_at DATETIME, stamp TIMESTAMP NULL)",
		"mysql":    "CREATE TABLE shifts (id INTEGER AUTO_INCREMENT PRIMARY KEY, starts_at DATETIME, stamp TIMESTAMP NULL)",
		"postgres": "CREATE TABLE shifts (id SERIAL PRIMARY KEY, starts_at TIMESTAMP, stamp TIMESTAMPTZ)",
	}[kind]
	if _, err := conn.Execute(context.Background(), ddl); err != nil {
		t.Fatal(err)
	}
	return conn, name
}

// rawShift reads starts_at as the text the database stores and, where the
// database can say which instant a column holds, both columns as Unix
// seconds (MySQL reads a TIMESTAMP, PostgreSQL a TIMESTAMP, in the
// session zone).
func rawShift(t *testing.T, conn *database.Connection, kind string, id int) (text string, epochs []int64) {
	t.Helper()
	query := map[string]string{
		"sqlite":   "SELECT CAST(starts_at AS TEXT) FROM shifts WHERE id = ?",
		"mysql":    "SELECT CAST(starts_at AS CHAR), UNIX_TIMESTAMP(stamp) FROM shifts WHERE id = ?",
		"postgres": "SELECT starts_at::text, EXTRACT(EPOCH FROM starts_at::timestamptz)::bigint, EXTRACT(EPOCH FROM stamp)::bigint FROM shifts WHERE id = $1",
	}[kind]
	rows, err := conn.Query(context.Background(), query, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Fatalf("no shift %d: %v", id, rows.Err())
	}
	cols := rows.Columns()
	epochs = make([]int64, len(cols)-1)
	dest := []any{&text}
	for i := range epochs {
		dest = append(dest, &epochs[i])
	}
	if err := rows.Scan(dest...); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return text, epochs
}

// Save writes each column through its database type (CakePHP binds an
// entity's values with the schema's type map), so a time is written as
// its wall clock in the connection's session time zone: MySQL then reads
// a TIMESTAMP as the right instant, CURRENT_TIMESTAMP defaults agree
// with the application's values, and every database stores the same
// text. With no time zone configured the ORM writes UTC. Get reads the
// same instant back.
func TestSaveWritesTimesInTheSessionTimeZone(t *testing.T) {
	india := time.FixedZone("IST", 5*3600+30*60)
	instant := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, timezone, text string
	}{
		{"session zone", "+05:30", "2026-03-01 15:30:00"},
		{"default UTC", "", "2026-03-01 10:00:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				ctx := context.Background()
				conn, name := connectShifts(t, kind, dsn, tc.timezone)
				shifts := orm.NewTable[Shift](orm.TableConfig{Alias: "Shifts", Connection: name})
				stamp := instant.In(india)
				s := &Shift{StartsAt: instant.In(india), Stamp: &stamp}
				if ok, err := shifts.Save(ctx, s); err != nil || !ok {
					t.Fatalf("Save = %v, %v", ok, err)
				}
				text, epochs := rawShift(t, conn, kind, s.ID)
				if text != tc.text {
					t.Errorf("starts_at stored as %q, want %q", text, tc.text)
				}
				for i, e := range epochs {
					// Without a configured zone the session zone is the
					// server's, which the ORM cannot know.
					if tc.timezone != "" && e != instant.Unix() {
						t.Errorf("column %d holds the instant %v, want %v", i+1, time.Unix(e, 0).UTC(), instant)
					}
				}
				got, err := shifts.Get(ctx, s.ID)
				if err != nil {
					t.Fatal(err)
				}
				if !got.StartsAt.Equal(instant) || got.Stamp == nil || !got.Stamp.Equal(instant) {
					t.Errorf("Get = starts_at %v, stamp %v, want %v", got.StartsAt, got.Stamp, instant)
				}

				later := instant.Add(90 * time.Minute)
				got.StartsAt = later
				got.SetDirty("starts_at", true)
				if ok, err := shifts.Save(ctx, got); err != nil || !ok {
					t.Fatalf("update = %v, %v", ok, err)
				}
				again, err := shifts.Get(ctx, s.ID)
				if err != nil {
					t.Fatal(err)
				}
				if !again.StartsAt.Equal(later) {
					t.Errorf("updated starts_at = %v, want %v", again.StartsAt, later)
				}
			})
		})
	}
}
