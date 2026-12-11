package ormtest

import (
	"testing"
)

// JunctionRows returns the jd_posts_tags rows of a post as
// tag id -> [row id, highlighted].
func JunctionRows(t *testing.T, db JoinDataTables, post int) map[int][2]int {
	t.Helper()
	links, err := db.Links.Find().Where(map[string]any{"PostsTags.post_id": post}).All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[int][2]int{}
	for _, l := range links {
		highlighted := 0
		if l.Highlighted {
			highlighted = 1
		}
		out[l.TagID] = [2]int{l.ID, highlighted}
	}
	return out
}
