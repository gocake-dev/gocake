package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// BLOG-36: creating content needs an identity, for GET and POST alike.
func TestAddingAnArticleRequiresLogin(t *testing.T) {
	b := newBrowser(t)
	b.get("/articles/add").mustRedirectTo("/users/login")

	title := "Anonymous article " + uniq()
	form := url.Values{"_csrfToken": {b.csrfToken()}, "title": {title}, "body": {bodyFor(title)}}
	b.post("/articles/add", form).mustRedirectTo("/users/login")
	if _, ok := b.get("/articles").mustStatus(200).slugOf(title); ok {
		t.Fatal("a logged-out POST created an article")
	}
}

// BLOG-10: the happy path, including a flash message that shows exactly once.
func TestAddArticle(t *testing.T) {
	b, _ := signedIn(t)
	title := "A first article " + uniq()
	index := b.addArticle(title, bodyFor(title), "").mustRedirectTo(indexPaths...).follow().mustStatus(200)
	index.mustSee("Your article has been saved.", title)
	slug, ok := index.slugOf(title)
	if !ok {
		index.fail("the index should link to the new article")
	}
	b.get("/articles/view/"+slug).mustStatus(200).mustSee(title, bodyFor(title))
	b.get("/articles").mustStatus(200).mustNotSee("Your article has been saved.")
}

// BLOG-05: titles and bodies are data, never markup.
func TestArticleOutputIsEscaped(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	title := `<b>Bold</b> & "quoted" ` + u
	body := `<script>alert("` + u + `")</script> & more than ten characters`
	slug := b.mustAddArticle(title, body, "")

	for _, target := range []string{"/articles", "/articles/view/" + slug, "/articles/edit/" + slug} {
		b.get(target).mustStatus(200).mustNotContainRaw("<b>Bold</b>", `<script>alert("`+u)
	}
	b.get("/articles/view/"+slug).mustSee(title, body)
	f := b.get("/articles/edit/" + slug).formAt("/articles/edit/" + slug)
	if f.value("title") != title || f.value("body") != body {
		t.Fatalf("the edit form should round-trip the stored values, got title %q and body %q", f.value("title"), f.value("body"))
	}
}

// BLOG-12: Text.Slug semantics plus lower-casing.
func TestSlugIsDerivedFromTitle(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	for _, c := range []struct{ title, slug string }{
		{"Hello, World! It's 2026 " + u, "hello-world-it-s-2026-" + u},
		{"Crème Brûlée Recipe " + u, "creme-brulee-recipe-" + u},
		{"Spaces   and --- dashes__" + u, "spaces-and-dashes-" + u},
	} {
		b.addArticle(c.title, bodyFor(u), "").mustRedirectTo(indexPaths...)
		b.get("/articles/view/" + c.slug).mustStatus(200).mustSee(u)
	}
}

// BLOG-12: a taken slug gets a numeric suffix instead of a database error.
func TestDuplicateTitlesGetDistinctSlugs(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	title := "Twice told tale " + u
	for i := 0; i < 3; i++ {
		b.addArticle(title, bodyFor(title), "").mustRedirectTo(indexPaths...)
	}
	for _, slug := range []string{"twice-told-tale-" + u, "twice-told-tale-" + u + "-2", "twice-told-tale-" + u + "-3"} {
		b.get("/articles/view/" + slug).mustStatus(200).mustSee(title)
	}
}

// BLOG-11: validation failures re-render the form with CakePHP's messages and
// the submitted values, and save nothing.
func TestAddArticleValidation(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	goodTitle := "A perfectly fine title " + u
	goodBody := "A body that is long enough " + u

	p := b.addArticle("Short", goodBody, "").mustStatus(200)
	p.mustSee("Unable to add your article.", "The provided value must be at least `10` characters long")
	f := p.formAt("/articles/add")
	if f.value("title") != "Short" || f.value("body") != goodBody {
		p.fail("the form should keep the submitted values, got title %q and body %q", f.value("title"), f.value("body"))
	}

	b.addArticle("", goodBody, "").mustStatus(200).
		mustSee("Unable to add your article.", "This field cannot be left empty")

	b.addArticle(strings.Repeat("a", 256), goodBody, "").mustStatus(200).
		mustSee("Unable to add your article.", "The provided value must be at most `255` characters long")

	b.addArticle(goodTitle, "tiny", "").mustStatus(200).
		mustSee("Unable to add your article.", "The provided value must be at least `10` characters long")

	b.addArticle(goodTitle, "", "").mustStatus(200).
		mustSee("Unable to add your article.", "This field cannot be left empty")

	b.get("/articles").mustStatus(200).mustNotSee(goodTitle)
}

// BLOG-12, BLOG-14: editing pre-fills the form, updates the article and
// leaves its URL alone.
func TestEditArticle(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	title := "Original title " + u
	slug := b.mustAddArticle(title, bodyFor(title), "")

	f := b.get("/articles/edit/"+slug).mustStatus(200).formAt("/articles/edit/"+slug).
		mustHave("title", "body", "tag_string", "_csrfToken")
	if f.value("title") != title || f.value("body") != bodyFor(title) {
		t.Fatalf("the edit form should be pre-filled, got title %q", f.value("title"))
	}

	newTitle := "Revised title " + u
	newBody := "Revised body text " + u
	index := f.set("title", newTitle).set("body", newBody).submit().mustRedirectTo(indexPaths...).follow().mustStatus(200)
	index.mustSee("Your article has been updated.", newTitle)
	if got, _ := index.slugOf(newTitle); got != slug {
		index.fail("editing the title must not change the slug: want %q, got %q", slug, got)
	}
	b.get("/articles/view/"+slug).mustStatus(200).mustSee(newTitle, newBody).mustNotSee(title)
}

// BLOG-14: a failed edit changes nothing.
func TestEditArticleValidation(t *testing.T) {
	b, _ := signedIn(t)
	title := "Stable title " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	p := b.get("/articles/edit/"+slug).formAt("/articles/edit/"+slug).set("title", "No").submit().mustStatus(200)
	p.mustSee("Unable to update your article.", "The provided value must be at least `10` characters long")
	b.get("/articles/view/" + slug).mustStatus(200).mustSee(title)
}

// BLOG-13: only whitelisted fields are taken from the request.
func TestMassAssignmentIsGuarded(t *testing.T) {
	b, _ := signedIn(t)
	u := uniq()
	title := "Guarded article " + u

	f := b.get("/articles/add").mustStatus(200).formAt("/articles/add")
	f.set("title", title).set("body", bodyFor(title)).
		set("slug", "hacked-"+u).set("user_id", "999999").set("id", "999999")
	index := f.submit().mustRedirectTo(indexPaths...).follow().mustStatus(200)
	slug, _ := index.slugOf(title)
	if slug != "guarded-article-"+u {
		index.fail("the slug must come from the title, got %q", slug)
	}
	b.get("/articles/view/hacked-" + u).mustStatus(404)

	// The author still owns it, so user_id was not taken from the form.
	edit := b.get("/articles/edit/" + slug).mustStatus(200).formAt("/articles/edit/" + slug)
	edit.set("slug", "hacked-again-"+u).set("user_id", "999999").submit().mustRedirectTo(indexPaths...)
	b.get("/articles/view/" + slug).mustStatus(200)
	b.get("/articles/view/hacked-again-" + u).mustStatus(404)
	b.get("/articles/edit/" + slug).mustStatus(200)
}

// BLOG-15: a GET never deletes; AllowMethod answers 405 with an Allow header.
func TestDeleteRequiresPostOrDelete(t *testing.T) {
	b, _ := signedIn(t)
	title := "Not deleted by GET " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	p := b.get("/articles/delete/" + slug).mustStatus(405)
	if allow := strings.ToUpper(p.header.Get("Allow")); !strings.Contains(allow, "POST") {
		p.fail("a 405 should carry an Allow header naming POST, got %q", allow)
	}
	b.get("/articles/view/" + slug).mustStatus(200)
}

// BLOG-15: the index offers a real POST form for deleting (FormHelper PostLink).
func TestDeleteArticle(t *testing.T) {
	b, _ := signedIn(t)
	title := "Doomed article " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	f := b.get("/articles").mustStatus(200).formAt("/articles/delete/" + slug).mustHave("_csrfToken")
	after := f.submit().mustRedirectTo(indexPaths...).follow().mustStatus(200)
	after.mustSee("The " + title + " article has been deleted.")
	if _, ok := after.slugOf(title); ok {
		after.fail("the deleted article is still listed")
	}
	b.get("/articles/view/" + slug).mustStatus(404)
}

// BLOG-15: the HTTP DELETE verb works too, with the token in a header.
func TestDeleteWithDeleteMethod(t *testing.T) {
	b, _ := signedIn(t)
	title := "Deleted by verb " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	headers := map[string]string{"X-CSRF-Token": b.csrfToken()}
	b.do(http.MethodDelete, "/articles/delete/"+slug, nil, headers).mustRedirectTo(indexPaths...)
	b.get("/articles/view/" + slug).mustStatus(404)
}

// BLOG-37: being logged in is not enough; the article has to be yours.
func TestOnlyTheAuthorCanEditOrDelete(t *testing.T) {
	author, _ := signedIn(t)
	u := uniq()
	title := "Mine alone " + u
	slug := author.mustAddArticle(title, bodyFor(title), "")

	other, _ := signedIn(t)
	other.get("/articles/edit/" + slug).mustStatus(403)
	token := other.csrfToken()
	hijack := url.Values{"_csrfToken": {token}, "title": {"Hijacked title " + u}, "body": {bodyFor(u)}}
	other.post("/articles/edit/"+slug, hijack).mustStatus(403)
	other.post("/articles/delete/"+slug, url.Values{"_csrfToken": {token}}).mustStatus(403)

	author.get("/articles/view/" + slug).mustStatus(200).mustSee(title).mustNotSee("Hijacked title " + u)
}

// BLOG-36: logged-out visitors are sent to the login page.
func TestEditAndDeleteRequireLogin(t *testing.T) {
	author, _ := signedIn(t)
	title := "Members only " + uniq()
	slug := author.mustAddArticle(title, bodyFor(title), "")

	anon := newBrowser(t)
	anon.get("/articles/edit/" + slug).mustRedirectTo("/users/login")
	anon.post("/articles/delete/"+slug, url.Values{"_csrfToken": {anon.csrfToken()}}).mustRedirectTo("/users/login")
	anon.get("/articles/view/" + slug).mustStatus(200).mustSee(title)
}

// BLOG-16, BLOG-41: record-not-found becomes a 404 everywhere, quietly.
func TestMissingArticleIs404(t *testing.T) {
	ghost := "no-such-article-" + uniq()
	newBrowser(t).get("/articles/view/" + ghost).mustStatus(404).mustNotContainRaw(leakMarkers...)

	b, _ := signedIn(t)
	b.get("/articles/view/" + ghost).mustStatus(404)
	b.get("/articles/edit/" + ghost).mustStatus(404)
	b.post("/articles/delete/"+ghost, url.Values{"_csrfToken": {b.csrfToken()}}).mustStatus(404)
}

// BLOG-17: the Timestamp behavior fills created and modified, and only
// modified moves on update.
func TestTimestampsAreMaintained(t *testing.T) {
	b, _ := signedIn(t)
	title := "Timestamped article " + uniq()
	slug := b.mustAddArticle(title, bodyFor(title), "")

	read := func() []string {
		row := dbQuery(t, "SELECT created, modified FROM articles WHERE slug = '"+slug+"'")
		parts := strings.Split(row, "|")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			t.Fatalf("created and modified should both be set, got %q", row)
		}
		return parts
	}
	first := read()

	time.Sleep(1100 * time.Millisecond) // timestamps have one-second resolution
	b.get("/articles/edit/"+slug).formAt("/articles/edit/"+slug).
		set("body", "Edited later. "+bodyFor(title)).submit().mustRedirectTo(indexPaths...)
	second := read()

	if second[0] != first[0] {
		t.Fatalf("created must not change on update: %q became %q", first[0], second[0])
	}
	if !(second[1] > first[1]) {
		t.Fatalf("modified should move forward on update: %q then %q", first[1], second[1])
	}
}
