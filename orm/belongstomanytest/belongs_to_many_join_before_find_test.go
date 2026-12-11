package belongstomanytest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A junction table's Model.beforeFind scopes the links that Matching,
// InnerJoinWith, LeftJoinWith and NotMatching join, as it scopes the links
// a contain reads: a listener hiding links (soft-deleted ones, say) must
// not let a hidden link make an article match a tag, nor make NotMatching
// drop an article whose only link to the tag is hidden.
func TestBelongsToManyJoinsApplyJunctionBeforeFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := t.Context()
		articles := orm.NewTable[ormtest.FcArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		tags := orm.NewTable[ormtest.FcTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name})
		links := orm.NewTable[ormtest.FcLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: links})
		// Links: (1,1) (1,2) (2,1) (2,3); the listener hides (2,3).
		var primaries []bool
		links.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.FcLink], primary bool) error {
			primaries = append(primaries, primary)
			q.Where(map[string]any{"ArticlesTags.tag_id IN": []int{1, 2}})
			return nil
		})
		tag := func(id int) orm.QueryBuilder {
			return func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Tags.id": id}) }
		}
		ids := func(name string, q *orm.Query[ormtest.FcArticle]) []int {
			t.Helper()
			list, err := q.OrderByAsc("Articles.id").All(ctx)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got := []int{}
			for _, a := range list {
				got = append(got, a.ID)
			}
			return got
		}
		cases := []struct {
			name string
			q    *orm.Query[ormtest.FcArticle]
			want []int
		}{
			{"Matching", articles.Find().Matching("Tags"), []int{1, 1, 2}},
			{"Matching tag 3", articles.Find().Matching("Tags", tag(3)), []int{}},
			{"InnerJoinWith tag 3", articles.Find().InnerJoinWith("Tags", tag(3)), []int{}},
			{"InnerJoinWith tag 1", articles.Find().InnerJoinWith("Tags", tag(1)), []int{1, 2}},
			{"LeftJoinWith tag 3", articles.Find().LeftJoinWith("Tags", tag(3)).Where(map[string]any{"Tags.id IS NOT": nil}), []int{}},
			{"NotMatching tag 3", articles.Find().NotMatching("Tags", tag(3)), []int{1, 2, 3}},
			{"NotMatching tag 1", articles.Find().NotMatching("Tags", tag(1)), []int{3}},
		}
		for _, c := range cases {
			primaries = nil
			if got := ids(c.name, c.q); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: articles %v, want %v", c.name, got, c.want)
			}
			if !reflect.DeepEqual(primaries, []bool{false}) {
				t.Errorf("%s: junction beforeFind fired with primary %v, want once with false", c.name, primaries)
			}
		}

		// The junction columns Matching reads into _matchingData are the
		// visible links only.
		rows, err := articles.Find().Matching("Tags").OrderByAsc("Articles.id").OrderByAsc("ArticlesTags.tag_id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var linked [][2]any
		for _, r := range rows {
			md, _ := r["_matchingData"].(map[string]any)
			j, _ := md["ArticlesTags"].(map[string]any)
			linked = append(linked, [2]any{j["article_id"], j["tag_id"]})
		}
		if len(linked) != 3 {
			t.Fatalf("matching rows read links %v, want the 3 visible ones", linked)
		}
	})
}
