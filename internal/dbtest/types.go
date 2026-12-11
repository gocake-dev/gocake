package dbtest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// KeepTypeMap restores the type factory's map when the test ends, as the
// PHP test's tearDown does.
func KeepTypeMap(t *testing.T) map[string]database.TypeConstructor {
	t.Helper()
	orig := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(orig) })
	return orig
}
