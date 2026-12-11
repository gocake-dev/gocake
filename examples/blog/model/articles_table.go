package model

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// slugLength is the size of the slug column.
const slugLength = 191

// MaxTags is the most tags an article may carry, and the most a tag page
// URL may name.
const MaxTags = 20

// tagTitleLength is the size of the tags' title column.
const tagTitleLength = 191

// ArticlesTable is the gateway to the articles table.
type ArticlesTable struct {
	*orm.Table[Article]
	Tags *TagsTable
}

// NewArticlesTable returns the articles table on the default connection:
// articles are validated, get a slug from their title when they are
// created, keep their created and modified times, and have many tags
// through articles_tags, which a save replaces with the tags of the
// article's tag string.
func NewArticlesTable(tags *TagsTable) *ArticlesTable {
	t := &ArticlesTable{Table: orm.NewTable[Article](orm.TableConfig{Alias: "Articles"}), Tags: tags}
	orm.AddBelongsToMany(t.Table, "Tags", tags.Table, orm.BelongsToManyConfig{
		ForeignKey:       "article_id",
		TargetForeignKey: "tag_id",
	})
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	t.OnBeforeSave(t.beforeSave)
	return t
}

// validationDefault wants a title of 10 to 255 characters, a body of at
// least 10, and at most MaxTags tags of at most 191 characters each.
func (t *ArticlesTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.RequirePresence("title", validation.On(validation.OnCreate)).
		NotEmptyString("title").
		MinLength("title", 10).
		MaxLength("title", 255)
	v.RequirePresence("body", validation.On(validation.OnCreate)).
		NotEmptyString("body").
		MinLength("body", 10)
	v.Add("tag_string", "tags", validation.Rule{Func: validTagString})
	return v
}

// validTagString checks a tag string: a string of at most MaxTags
// different tags, none longer than the tags' title column.
func validTagString(value any, _ *validation.Context) (bool, string) {
	s, ok := value.(string)
	if !ok {
		return false, "Tags must be text."
	}
	titles, ok := tagTitles(s)
	if !ok {
		return false, "An article can have at most " + strconv.Itoa(MaxTags) + " tags."
	}
	for _, title := range titles {
		if utf8.RuneCountInString(title) > tagTitleLength {
			return false, "A tag can be at most " + strconv.Itoa(tagTitleLength) + " characters long."
		}
	}
	return true, ""
}

// tagTitles splits a comma-separated tag string into its trimmed,
// non-empty titles, each once, in order. It stops and returns false as
// soon as there are more than MaxTags, so a huge tag string costs one
// pass over its first tags.
func tagTitles(tagString string) ([]string, bool) {
	var titles []string
	seen := map[string]bool{}
	for part := range strings.SplitSeq(tagString, ",") {
		title := strings.TrimSpace(part)
		if title == "" || seen[title] {
			continue
		}
		if len(titles) == MaxTags {
			return titles, false
		}
		seen[title] = true
		titles = append(titles, title)
	}
	return titles, true
}

// saveAttempts is how often Save tries an article whose save lost a race
// for a unique value.
const saveAttempts = 3

// Save saves an article with its tags. Two requests that add the same new
// tag at once both find no such tag and both insert it; the tags' unique
// index refuses the second insert, which rolls its save back. Two new
// articles with the same title race for a slug the same way. The loser is
// saved again in a new transaction, which finds the winner's tag (or the
// winner's slug, and takes the next one). The rolled-back save restored
// the article as it was, so the retry starts from the same state.
func (t *ArticlesTable) Save(ctx context.Context, a *Article) (bool, error) {
	for attempt := 1; ; attempt++ {
		saved, err := t.Table.Save(ctx, a)
		if err == nil || attempt == saveAttempts || !database.IsUniqueViolation(err) {
			return saved, err
		}
	}
}

// beforeSave turns a changed tag string into the article's tags and gives
// a new article a slug made from its title.
func (t *ArticlesTable) beforeSave(ctx context.Context, _ *event.Event, a *Article, isNew bool) error {
	if a.IsDirty("tag_string") {
		tags, err := t.buildTags(ctx, a.TagString)
		if err != nil {
			return err
		}
		a.Tags = tags
		a.SetDirty("tags", true)
	}
	if !isNew || a.Slug != "" {
		return nil
	}
	slug, err := t.uniqueSlug(ctx, a.Title)
	if err != nil {
		return err
	}
	a.Slug = slug
	return nil
}

// FindTagged returns a query for the articles carrying any of the tags,
// each once; with no tags, the
// articles without any tag. It is the CMS tutorial's custom finder.
func (t *ArticlesTable) FindTagged(tags []string) *orm.Query[Article] {
	if len(tags) == 0 {
		return t.Find().LeftJoinWith("Tags").Where(map[string]any{t.Tags.AliasField("title") + " IS": nil})
	}
	return t.Find().InnerJoinWith("Tags").Where(map[string]any{t.Tags.AliasField("title") + " IN": tags}).Distinct()
}

// buildTags returns the tags named in a comma-separated tag string, each
// once: the tags that exist already, then new ones for the other titles.
// The validator has refused a string with more than MaxTags tags; one
// that gets here regardless (a save without validation) is an error.
func (t *ArticlesTable) buildTags(ctx context.Context, tagString string) ([]Tag, error) {
	titles, ok := tagTitles(tagString)
	if !ok {
		return nil, fmt.Errorf("blog: an article can have at most %d tags", MaxTags)
	}
	if len(titles) == 0 {
		return []Tag{}, nil
	}
	tags, err := t.Tags.Find().Where(map[string]any{t.Tags.AliasField("title") + " IN": titles}).All(ctx)
	if err != nil {
		return nil, err
	}
	found := make(map[string]bool, len(tags))
	for _, tag := range tags {
		found[tag.Title] = true
	}
	for _, title := range titles {
		if !found[title] {
			tags = append(tags, Tag{Title: title})
		}
	}
	return tags, nil
}

// slugSuffixRoom is the most characters a "-<n>" suffix can take.
const slugSuffixRoom = 20

// uniqueSlug turns title into a lower-case slug that no article has yet:
// "my-title", else "my-title-2", "my-title-3", ... It reads the slugs that
// start like the title's with one query; every candidate keeps at least
// slugLength-slugSuffixRoom characters of the title's slug, so the query
// sees each slug a candidate could collide with. Slugs hold only letters,
// digits and "-", so the prefix has no LIKE wildcards, and the slug column
// compares byte by byte on every database, as the map does. Two requests
// that race for the same slug are kept apart by the unique index, and
// Save tries the loser again.
func (t *ArticlesTable) uniqueSlug(ctx context.Context, title string) (string, error) {
	base := strings.ToLower(utility.Slug(title))
	if base == "" {
		base = "article"
	}
	prefix := truncateRunes(base, slugLength-slugSuffixRoom)
	similar, err := t.Find().Where(map[string]any{t.AliasField("slug") + " LIKE": prefix + "%"}).All(ctx)
	if err != nil {
		return "", err
	}
	taken := make(map[string]bool, len(similar))
	for _, a := range similar {
		taken[a.Slug] = true
	}
	for n := 1; ; n++ {
		candidate := truncateRunes(base, slugLength)
		if n > 1 {
			suffix := "-" + strconv.Itoa(n)
			candidate = truncateRunes(base, slugLength-len(suffix)) + suffix
		}
		if !taken[candidate] {
			return candidate, nil
		}
	}
}

// truncateRunes cuts s to at most n characters.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
