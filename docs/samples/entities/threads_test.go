package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestBoard nests the replies under the notes they answer, two levels
// deep, on every database.
func TestBoard(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_threads_" + kind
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
		for _, stmt := range []string{
			"CREATE TABLE notes (id INTEGER PRIMARY KEY, reply_to INTEGER NULL, body VARCHAR(50))",
			"INSERT INTO notes VALUES (1, NULL, 'Lost a hat'), (2, NULL, 'Rain at six?'), (3, 1, 'Green one?'), (4, 3, 'Yes'), (5, 2, 'Bring a coat')",
		} {
			if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		board, err := Board(ctx, NewNotesTable(name))
		if err != nil {
			t.Fatal(err)
		}
		if len(board) != 2 || board[0].Body != "Lost a hat" || board[1].Body != "Rain at six?" {
			t.Fatalf("board %+v; want the two notes that answer none", board)
		}
		hat := board[0].Replies
		if len(hat) != 1 || hat[0].Body != "Green one?" || len(hat[0].Replies) != 1 || hat[0].Replies[0].Body != "Yes" {
			t.Errorf("replies to the hat %+v; want Green one? answered by Yes", hat)
		}
		if rain := board[1].Replies; len(rain) != 1 || rain[0].Body != "Bring a coat" {
			t.Errorf("replies to the rain %+v; want Bring a coat", rain)
		}
	})
}
