package querying

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestTypedRows runs the page's code on each database: the comments since
// a time with typed values (read in the default zone, time.Local), and
// every comment with its teaser, the dated comments but some, and the
// comments between two times.
func TestTypedRows(t *testing.T) {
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
			"CREATE TABLE comments (id INTEGER PRIMARY KEY, body TEXT, created " + datetime + ")",
			"INSERT INTO comments (id, body, created) VALUES " +
				"(1, 'An early word on the matter', '2026-01-02 09:00:00'), " +
				"(2, 'Agreed', '2026-03-04 10:30:00'), " +
				"(3, 'A later thought on it', '2026-05-06 11:45:00')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}

		rows, err := RecentComments(ctx, conn, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["id"] != int64(3) || rows[1]["id"] != int64(2) {
			t.Fatalf("RecentComments = %v, want comments 3 and 2", rows)
		}
		if posted, ok := rows[0]["posted"].(time.Time); !ok || !posted.Equal(time.Date(2026, 5, 6, 11, 45, 0, 0, time.Local)) {
			t.Errorf("posted = %#v, want 2026-05-06 11:45 as a time.Time", rows[0]["posted"])
		}

		if id, err := LongestComment(ctx, conn); err != nil || id != 1 {
			t.Errorf("LongestComment = %d, %v; want 1", id, err)
		}

		rows, err = CommentTeasers(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"An early word", "Agreed", "A later thought"}
		if len(rows) != len(want) {
			t.Fatalf("CommentTeasers = %v", rows)
		}
		for i, w := range want {
			if rows[i]["teaser"] != w {
				t.Errorf("teaser %d = %v, want %q", i, rows[i]["teaser"], w)
			}
		}

		for _, tc := range []struct {
			skip []int64
			want []int64
		}{{[]int64{2}, []int64{1, 3}}, {nil, []int64{1, 2, 3}}} {
			rows, err = DatedCommentsExcept(ctx, conn, tc.skip)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, row := range rows {
				got = append(got, row["id"].(int64))
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("DatedCommentsExcept(%v) = %v, want %v", tc.skip, got, tc.want)
			}
		}

		rows, err = CommentsBetween(ctx, conn, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["id"] != int64(2) || rows[1]["id"] != int64(3) {
			t.Errorf("CommentsBetween = %v, want comments 2 and 3", rows)
		}

		rows, err = CommentWindow(ctx, conn, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0]["id"] != int64(2) {
			t.Errorf("CommentWindow(1, 1) = %v, want comment 2", rows)
		}

		rows, err = CommentsPinnedFirst(ctx, conn, 2)
		if err != nil {
			t.Fatal(err)
		}
		var order []int64
		for _, row := range rows {
			order = append(order, row["id"].(int64))
		}
		if fmt.Sprint(order) != "[2 1 3]" {
			t.Errorf("CommentsPinnedFirst(2) = %v, want [2 1 3]", order)
		}
	})
}
