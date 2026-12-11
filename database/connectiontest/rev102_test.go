package connectiontest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/internal/testdb"
)

// The timezone setting is applied after the init statements, as CakePHP
// appends its SET to init: a session whose init also sets a time zone
// still ends up in the configured one. Were init to win, datetime values
// written and read on the session would silently shift by its offset.
func TestTimezoneWinsOverInit(t *testing.T) {
	for _, tc := range []struct {
		kind, init, query string
		want              []string
	}{
		// MariaDB and MySQL report the offset as it was set or padded.
		{"mysql", "SET time_zone = '+02:00'", "SELECT @@session.time_zone", []string{"+0:00", "+00:00"}},
		{"postgres", "SET timezone = '<+0200>-02:00'", "SHOW timezone", []string{"UTC"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := context.Background()
			config := roleConfig(t, testdb.New(t, tc.kind), map[string]any{
				"timezone": "UTC", "init": []string{tc.init},
			})
			c := newRoleConnection(t, config)
			rows, err := c.Query(ctx, tc.query)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			if !rows.Next() {
				t.Fatalf("no row: %v", rows.Err())
			}
			var zone string
			if err := rows.Scan(&zone); err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if zone == w {
					return
				}
			}
			t.Errorf("session time zone = %q, want one of %q", zone, tc.want)
		})
	}
}
