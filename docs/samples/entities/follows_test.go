package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestFollow links a fan to two performers, one of them twice, unlinks
// one, and replaces the follows with a stored and a new performer, on
// every database.
func TestFollow(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_follows_" + kind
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
			"CREATE TABLE fans (id INTEGER PRIMARY KEY, name VARCHAR(20))",
			"INSERT INTO fans VALUES (1, 'Ada')",
			"CREATE TABLE performers (id INTEGER PRIMARY KEY, name VARCHAR(20))",
			"INSERT INTO performers VALUES (1, 'The Lanterns'), (2, 'Mira')",
			"CREATE TABLE follows (fan_id INTEGER NOT NULL, performer_id INTEGER NOT NULL, PRIMARY KEY (fan_id, performer_id))",
			"INSERT INTO follows VALUES (1, 1)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		fans, follows := NewFansTable(name)
		ada, err := fans.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		performers := []Performer{{ID: 1, Name: "The Lanterns"}, {ID: 2, Name: "Mira"}}
		if ok, err := Follow(ctx, follows, ada, performers); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if len(ada.Follows) != 2 {
			t.Fatalf("follows %+v", ada.Follows)
		}
		if n := countFollows(t, conn); n != 2 {
			t.Fatalf("%d follows rows, want 2", n)
		}
		if ok, err := Unfollow(ctx, follows, ada, performers[:1]); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if len(ada.Follows) != 1 || ada.Follows[0].ID != 2 {
			t.Fatalf("follows %+v, want Mira", ada.Follows)
		}
		if n := countFollows(t, conn); n != 1 {
			t.Fatalf("%d follows rows, want 1", n)
		}
		if ok, err := FollowOnly(ctx, follows, ada, []Performer{{ID: 1}, {ID: 3, Name: "Night Owls"}}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		fresh, err := fans.Find().Contain("Follows").Where(map[string]any{"Fans.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := countFollows(t, conn); n != 2 || len(fresh.Follows) != 2 || len(ada.Follows) != 2 || ada.Follows[1].ID != 3 {
			t.Fatalf("%d follows rows, follows %+v", n, fresh.Follows)
		}
	})
}

// countFollows returns the number of rows of follows.
func countFollows(t *testing.T, conn *database.Connection) int {
	t.Helper()
	rows, err := conn.SelectQuery().Select("fan_id").From("follows").Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	all, err := rows.FetchAllNum()
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}
