package ormtest

import (
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// LkLink is a row of posts_tags, whose primary key is its two key columns,
// as CakePHP's articles_tags.
type LkLink struct {
	orm.Entity
	PostID int
	TagID  int
}

// LkTag is a tag that may carry its posts_tags row in _joinData.
type LkTag struct {
	orm.Entity
	ID       int
	Name     string
	JoinData *LkLink `orm:"_joinData"`
}

// LkPost has LkTags through posts_tags.
type LkPost struct {
	orm.Entity
	ID    int
	Title string
	Tags  []LkTag
}

// JunctionCount returns how many rows posts_tags has, by post.
func JunctionCount(t *testing.T, posts *orm.Table[Post]) map[int]int {
	t.Helper()
	conn, err := posts.Connection()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := conn.SelectQuery().Select("post_id").From("posts_tags").Execute(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	values, err := rows.FetchAllNum()
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]int{}
	for _, row := range values {
		out[int(ToInt64(t, row[0]))]++
	}
	return out
}

// MustBTM returns the Tags association of posts.
func MustBTM[S, T any](posts *orm.Table[S]) *orm.BelongsToMany[S, T] {
	a, err := posts.GetAssociation("Tags")
	if err != nil {
		panic(err)
	}
	return a.(*orm.BelongsToMany[S, T])
}
