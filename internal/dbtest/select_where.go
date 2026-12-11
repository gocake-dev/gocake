package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// ArticlesFixture creates CakePHP's articles fixture (three rows) on c.
func ArticlesFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE articles (id INTEGER PRIMARY KEY, title VARCHAR(255), published CHAR(1))",
		"INSERT INTO articles (id, title, published) VALUES (1, 'First Article', 'Y'), (2, 'Second Article', 'Y'), (3, 'Third Article', 'Y')",
	} {
		if _, err := c.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
}
