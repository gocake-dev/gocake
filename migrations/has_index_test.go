package migrations_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// HasIndex answers the same question on every database: is there an index
// (or primary key) on exactly these columns, in this order, whatever the
// letter case. A migration that checks for an index before adding one
// would otherwise add it twice on one database and skip it on another.
func TestHasIndexMeansTheSameOnEveryDatabase(t *testing.T) {
	ctx := context.Background()
	for _, a := range []migrations.Adapter{sqliteAdapter(t), mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("people", nil, a).
			AddColumn("fname", migrations.TypeString, nil).
			AddColumn("lname", migrations.TypeString, nil).
			AddColumn("UserName", migrations.TypeString, nil).
			AddIndex([]string{"fname", "lname"}, nil).
			AddIndex([]string{"UserName"}, nil))
		for _, tc := range []struct {
			columns []string
			want    bool
		}{
			{[]string{"id"}, true},
			{[]string{"fname", "lname"}, true},
			{[]string{"FNAME", "Lname"}, true},
			{[]string{"lname", "fname"}, false},
			{[]string{"fname"}, false},
			{[]string{"fname", "lname", "UserName"}, false},
			{[]string{"UserName"}, true},
			{[]string{"username"}, true},
			{[]string{"USERNAME"}, true},
		} {
			ok, err := a.HasIndex(ctx, "people", tc.columns...)
			mustHave(t, tc.want, ok, err, "HasIndex(people, "+strings.Join(tc.columns, ", ")+")")
		}
	}
}
