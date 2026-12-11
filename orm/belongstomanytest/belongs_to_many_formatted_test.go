package belongstomanytest

import (
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// FmPost is a post whose tags have no junction property.
type FmPost struct {
	orm.Entity
	ID    int
	Title string
	Tags  []FmTag
}

// FmTag is a tag without a junction property.
type FmTag struct {
	orm.Entity
	ID   int
	Name string
}

// reversed is a formatter that reverses the targets it is given.
func reversed[E any](rows []E, _ orm.AnyQuery) []E {
	rows = slices.Clone(rows)
	slices.Reverse(rows)
	return rows
}

// fmTagIDs returns the ids of tags read by a contain.
func fmTagIDs[E any](tags []E, id func(*E) int) []int {
	out := []int{}
	for i := range tags {
		out = append(out, id(&tags[i]))
	}
	return out
}

// A formatter or finder on the query reading a belongsToMany's targets may
// reorder or drop them; each source must still get exactly its own targets
// (SelectWithPivotLoader groups them by their junction data, not by
// position), or a page shows one article's tags under another, or none.
func TestBelongsToManyContainSurvivesFormatters(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		db.Tags.AddFinder("reversed", func(q *orm.Query[ormtest.JdTag], _ ...any) (*orm.Query[ormtest.JdTag], error) {
			return q.FormatResults(reversed[ormtest.JdTag], orm.FormatAppend), nil
		})
		db.Tags.AddFinder("withoutFirst", func(q *orm.Query[ormtest.JdTag], _ ...any) (*orm.Query[ormtest.JdTag], error) {
			return q.FormatResults(func(rows []ormtest.JdTag, _ orm.AnyQuery) []ormtest.JdTag {
				return slices.DeleteFunc(slices.Clone(rows), func(t ormtest.JdTag) bool { return t.ID == 1 })
			}, orm.FormatAppend), nil
		})
		plainTags := orm.NewTable[FmTag](orm.TableConfig{Alias: "Tags", Table: "jd_tags", Connection: db.Conn})
		plainTags.AddFinder("reversed", func(q *orm.Query[FmTag], _ ...any) (*orm.Query[FmTag], error) {
			return q.FormatResults(reversed[FmTag], orm.FormatAppend), nil
		})
		plainTags.AddFinder("withoutFirst", func(q *orm.Query[FmTag], _ ...any) (*orm.Query[FmTag], error) {
			return q.FormatResults(func(rows []FmTag, _ orm.AnyQuery) []FmTag {
				return slices.DeleteFunc(slices.Clone(rows), func(t FmTag) bool { return t.ID == 1 })
			}, orm.FormatAppend), nil
		})
		plainPosts := orm.NewTable[FmPost](orm.TableConfig{Alias: "Posts", Table: "jd_posts", Connection: db.Conn})
		orm.AddBelongsToMany(plainPosts, "Tags", plainTags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", JoinTable: "jd_posts_tags"})

		cases := []struct {
			finder string
			want   map[int][]int
		}{
			{"reversed", map[int][]int{1: {2, 1}, 2: {3, 1}, 3: {}}},
			{"withoutFirst", map[int][]int{1: {2}, 2: {3}, 3: {}}},
		}
		for _, c := range cases {
			opts := orm.ContainOptions{Finder: c.finder, Sort: "Tags.id"}
			got, err := db.Posts.Find().ContainWithOptions("Tags", opts).OrderByAsc("Posts.id").All(ctx)
			if err != nil {
				t.Fatalf("%s, junction property: %v", c.finder, err)
			}
			for i := range got {
				p := &got[i]
				ids := fmTagIDs(p.Tags, func(tag *ormtest.JdTag) int { return tag.ID })
				if !slices.Equal(ids, c.want[p.ID]) {
					t.Errorf("%s, junction property: post %d tags %v, want %v", c.finder, p.ID, ids, c.want[p.ID])
				}
				for _, tag := range p.Tags {
					if tag.JoinData == nil || tag.JoinData.PostID != p.ID || tag.JoinData.TagID != tag.ID {
						t.Errorf("%s: post %d tag %d: _joinData %+v, want its own link", c.finder, p.ID, tag.ID, tag.JoinData)
					}
				}
			}
			plain, err := plainPosts.Find().ContainWithOptions("Tags", opts).OrderByAsc("Posts.id").All(ctx)
			if err != nil {
				t.Fatalf("%s, no junction property: %v", c.finder, err)
			}
			for i := range plain {
				p := &plain[i]
				ids := fmTagIDs(p.Tags, func(tag *FmTag) int { return tag.ID })
				if !slices.Equal(ids, c.want[p.ID]) {
					t.Errorf("%s, no junction property: post %d tags %v, want %v", c.finder, p.ID, ids, c.want[p.ID])
				}
			}
		}
	})
}
