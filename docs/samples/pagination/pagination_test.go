package pagination

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// TestArticleSorts checks the orders the page says each key stands for.
func TestArticleSorts(t *testing.T) {
	s := ArticleSorts()
	o := func(pairs ...string) []paging.Order {
		var out []paging.Order
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, paging.Order{Field: pairs[i], Direction: pairs[i+1]})
		}
		return out
	}
	cases := []struct {
		key, dir  string
		specified bool
		want      []paging.Order
	}{
		{"author", "desc", true, o("Users.name", "desc")},
		{"newest", "asc", false, o("Articles.created", "desc", "Articles.title", "asc")},
		{"newest", "desc", true, o("Articles.created", "asc", "Articles.title", "desc")},
		{"ranked", "asc", true, o("Articles.score", "desc", "Articles.title", "asc")},
		{"ranked", "desc", true, o("Articles.score", "desc", "Articles.title", "desc")},
	}
	for _, c := range cases {
		got, ok := s.Resolve(c.key, c.dir, c.specified)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Resolve(%s, %s, %v) = %v, %v; want %v", c.key, c.dir, c.specified, got, ok, c.want)
		}
	}
	if _, ok := s.Resolve("password", "asc", true); ok {
		t.Error("an undeclared key resolved")
	}
}
