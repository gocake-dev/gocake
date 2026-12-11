package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// IsMariaDB reports whether c is connected to MariaDB, which lacks some
// of MySQL's statements.
func IsMariaDB(t *testing.T, c *database.Connection) bool {
	t.Helper()
	version, err := c.ServerVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m, ok := c.Driver().(*database.Mysql)
	return ok && m.IsMariadb(version)
}
