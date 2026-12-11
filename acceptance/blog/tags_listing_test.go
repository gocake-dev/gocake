package acceptance

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// BLOG-04, BLOG-20: tag_string is parsed on save and rebuilt as a virtual
// field for the edit form.
func TestTagsAreSavedAndShown(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	golang, cake, web := "golang"+u, "cake"+u, "Web"+u
	title := "Tagged article " + u
	slug := b.mustAddArticle(title, bodyFor(title), "  "+golang+", "+cake+","+golang+" ,, "+web+" ")

	view := b.get("/articles/view/" + slug).mustStatus(200)
	for _, tag := range []string{golang, cake, web} {
		if !view.hasLinkTo("/articles/tagged/" + tag) {
			view.fail("the view page should link the tag %q to /articles/tagged/%s", tag, tag)
		}
	}

	value := b.get("/articles/edit/" + slug).mustStatus(200).formAt("/articles/edit/" + slug).value("tag_string")
	if got := splitTags(value); !sameSet(got, []string{golang, cake, web}) {
		t.Fatalf("tag_string should list each tag once, got %q", value)
	}
	if !strings.Contains(value, ", ") {
		t.Fatalf("tag_string should join tags with a comma and a space, got %q", value)
	}
}

// BLOG-22: the custom finder matches any of the tags and lists each article
// once. The page is public.
func TestTaggedListsArticlesWithAnyOfTheTags(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	alpha, beta := "alpha"+u, "beta"+u
	bothTitle := "Article about both " + u
	slugA := b.mustAddArticle("Article about alpha "+u, bodyFor(u), alpha)
	slugB := b.mustAddArticle("Article about beta "+u, bodyFor(u), beta)
	slugAB := b.mustAddArticle(bothTitle, bodyFor(u), alpha+", "+beta)
	b.mustAddArticle("Article about nothing "+u, bodyFor(u), "")

	anon := newBrowser(t)
	onlyAlpha := anon.get("/articles/tagged/" + alpha).mustStatus(200)
	if got := onlyAlpha.articleSlugs(); !sameSet(got, []string{slugA, slugAB}) {
		onlyAlpha.fail("want exactly the two alpha articles, got %v", got)
	}

	either := anon.get("/articles/tagged/" + alpha + "/" + beta).mustStatus(200)
	if got := either.articleSlugs(); !sameSet(got, []string{slugA, slugB, slugAB}) {
		either.fail("want the three articles carrying either tag, got %v", got)
	}
	times := 0
	for _, l := range either.links() {
		if l.text == bothTitle {
			times++
		}
	}
	if times != 1 {
		either.fail("an article matching two tags should be listed once, found %d times", times)
	}

	none := anon.get("/articles/tagged/nosuchtag" + u).mustStatus(200)
	if got := none.articleSlugs(); len(got) != 0 {
		none.fail("an unknown tag should list no articles, got %v", got)
	}
}

// BLOG-20: an existing tag is linked, not created again.
func TestTagsAreReusedNotDuplicated(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	tag := "shared" + u
	first := b.mustAddArticle("First with shared tag "+u, bodyFor(u), tag)
	second := b.mustAddArticle("Second with shared tag "+u, bodyFor(u), tag+", extra"+u)

	tagged := b.get("/articles/tagged/" + tag).mustStatus(200)
	if got := tagged.articleSlugs(); !sameSet(got, []string{first, second}) {
		tagged.fail("both articles should be listed under the shared tag, got %v", got)
	}
	if n := dbQuery(t, "SELECT COUNT(*) FROM tags WHERE title = '"+tag+"'"); n != "1" {
		t.Fatalf("the tag %q should exist once in the tags table, found %s rows", tag, n)
	}
}

// BLOG-21: belongsToMany with the replace strategy unlinks removed tags.
func TestEditingReplacesTheTagSet(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	keep, drop, added := "keep"+u, "drop"+u, "added"+u
	title := "Retagged article " + u
	slug := b.mustAddArticle(title, bodyFor(title), keep+", "+drop)

	b.get("/articles/edit/"+slug).mustStatus(200).formAt("/articles/edit/"+slug).
		set("tag_string", keep+", "+added).submit().mustRedirectTo(indexPaths...)

	for tag, want := range map[string]bool{keep: true, added: true, drop: false} {
		p := b.get("/articles/tagged/" + tag).mustStatus(200)
		if got := contains(p.articleSlugs(), slug); got != want {
			p.fail("article listed under %q: got %v, want %v", tag, got, want)
		}
	}
	value := b.get("/articles/edit/" + slug).formAt("/articles/edit/" + slug).value("tag_string")
	if got := splitTags(value); !sameSet(got, []string{keep, added}) {
		t.Fatalf("after the edit tag_string should be the new set, got %q", value)
	}
}

// BLOG-02: default order is newest first.
func TestNewestArticlesComeFirst(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	older := b.mustAddArticle("Older article "+u, bodyFor(u), "")
	newer := b.mustAddArticle("Newer article "+u, bodyFor(u), "")

	slugs := b.get("/articles").mustStatus(200).articleSlugs()
	if i, j := indexOf(slugs, newer), indexOf(slugs, older); i < 0 || j < 0 || i > j {
		t.Fatalf("the newer article should be listed before the older one, got positions %d and %d", i, j)
	}
}

// BLOG-03: the paginator's default limit of 20 and its page links.
func TestIndexShowsTwentyPerPage(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	var slugs []string
	for i := 0; i < 21; i++ {
		title := fmt.Sprintf("Paged article %02d %s", i, u)
		slugs = append(slugs, b.mustAddArticle(title, bodyFor(title), ""))
	}

	first := b.get("/articles").mustStatus(200)
	got := first.articleSlugs()
	if len(got) != 20 {
		first.fail("page 1 should list 20 articles, got %d", len(got))
	}
	for i, slug := range got {
		if want := slugs[20-i]; slug != want {
			first.fail("position %d on page 1: want %q, got %q", i+1, want, slug)
		}
	}

	next := ""
	for _, l := range first.links() {
		if contains(indexPaths, l.path) && l.url.Query().Get("page") == "2" {
			next = l.url.RequestURI()
			break
		}
	}
	if next == "" {
		first.fail("the paginator should link to page 2")
	}
	second := b.get(next).mustStatus(200)
	if !contains(second.articleSlugs(), slugs[0]) {
		second.fail("page 2 should list the oldest of the 21 articles")
	}
	if contains(second.articleSlugs(), slugs[20]) {
		second.fail("page 2 should not repeat the newest article")
	}
}

// BLOG-03: CakePHP answers an out-of-range page with NotFound.
func TestPageBeyondTheLastIs404(t *testing.T) {
	newBrowser(t).get("/articles?page=99999").mustStatus(404)
}

// BLOG-03: sorting through the paginator's sort and direction parameters.
func TestSortByTitle(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	lowest := b.mustAddArticle("0000000000 sorts first "+u, bodyFor(u), "")
	b.mustAddArticle("Zzz sorts late "+u, bodyFor(u), "")

	index := b.get("/articles").mustStatus(200)
	hasSortLink := false
	for _, l := range index.links() {
		if l.url.Query().Get("sort") == "title" {
			hasSortLink = true
		}
	}
	if !hasSortLink {
		index.fail("the title column header should be a sort link carrying sort=title")
	}

	asc := b.get("/articles?sort=title&direction=asc").mustStatus(200).articleSlugs()
	if len(asc) == 0 || asc[0] != lowest {
		t.Fatalf("ascending by title should start with %q, got %v", lowest, asc)
	}
	desc := b.get("/articles?sort=title&direction=desc").mustStatus(200).articleSlugs()
	if len(desc) == 0 || desc[0] == lowest {
		t.Fatalf("descending by title should not start with %q", lowest)
	}
}

// BLOG-03: sort fields outside the whitelist are ignored and never reach SQL.
func TestUnknownSortFieldIsIgnored(t *testing.T) {
	b := newBrowser(t)
	for _, target := range []string{
		"/articles?sort=password&direction=asc",
		"/articles?sort=Users.password",
		"/articles?sort=title%3BDROP+TABLE+articles&direction=asc",
		"/articles?sort=title&direction=sideways",
	} {
		b.get(target).mustStatus(200)
	}
	b.get("/articles").mustStatus(200)
}

// BLOG-06: the json extension switches to the JSON view with `serialize`.
func TestArticlesJSON(t *testing.T) {
	b, _ := signedIn(t)
	title := "Json listed article " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	p := newBrowser(t).get("/articles.json").mustStatus(200)
	if ct := p.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		p.fail("want Content-Type application/json, got %q", ct)
	}
	var payload struct {
		Articles []map[string]any `json:"articles"`
	}
	if err := json.Unmarshal([]byte(p.body), &payload); err != nil {
		p.fail("body is not the expected JSON object: %v", err)
	}
	found := false
	for _, a := range payload.Articles {
		if a["slug"] == slug {
			found = true
			if a["title"] != title || a["body"] != bodyFor(title) {
				p.fail("the JSON article should carry title and body, got %v", a)
			}
		}
	}
	if !found {
		p.fail("the new article should be in the JSON listing")
	}
	if strings.Contains(strings.ToLower(p.body), "password") {
		p.fail("JSON output must never mention passwords")
	}
}

// BLOG-06: a single article as JSON, with its tags.
func TestArticleViewJSON(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	title := "Json viewed article " + u
	tag := "jsontag" + u
	slug := b.mustAddArticle(title, bodyFor(title), tag)

	p := newBrowser(t).get("/articles/view/" + slug + ".json").mustStatus(200)
	if ct := p.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		p.fail("want Content-Type application/json, got %q", ct)
	}
	var payload struct {
		Article map[string]any `json:"article"`
	}
	if err := json.Unmarshal([]byte(p.body), &payload); err != nil {
		p.fail("body is not the expected JSON object: %v", err)
	}
	if payload.Article["title"] != title || payload.Article["slug"] != slug {
		p.fail("want the article's title and slug, got %v", payload.Article)
	}
	tags, _ := payload.Article["tags"].([]any)
	hasTag := false
	for _, raw := range tags {
		if m, ok := raw.(map[string]any); ok && m["title"] == tag {
			hasTag = true
		}
	}
	if !hasTag {
		p.fail("the JSON article should include its tags, got %v", payload.Article["tags"])
	}
	if strings.Contains(strings.ToLower(p.body), "password") {
		p.fail("JSON output must never mention passwords")
	}
}
