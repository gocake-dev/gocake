---
title: "Tutorial: a blog"
linkTitle: "Tutorial"
group: "Getting Started"
weight: 30
description: "A walk through examples/blog: articles with tags, users who register and log in, validation, pagination and JSON, in the order you would write them."
---

This tutorial reads the blog in `examples/blog` from the bottom up, in the
order you would write it: the database, the tables, the pages anybody may
read, the forms that change articles, tags, and then users and logging in.
It is CakePHP's content-management tutorial done in gocake, and the
application is the one the repository's acceptance tests drive over HTTP
on SQLite, MySQL and PostgreSQL. Every Go block below is quoted from it.

You should have done the [installation](/installation/) and ideally the
[quickstart](/quickstart/) first: this page assumes you know what a table,
a controller, a template and the `Application` type are, and spends its
words on what is new.

## Starting from an empty directory

Create a new Go module outside the gocake repository and add the directory
layout the tutorial fills in:

```shell
mkdir blog
cd blog
go mod init example.com/blog
go get github.com/gocake-dev/gocake@latest
mkdir -p cmd/cake app config/migrations model controller \
  templates/layout templates/Articles templates/Users webroot/css
```

The Go excerpts below are quoted verbatim from the repository's reference
copy in `examples/blog` (so every snippet is compiled and verified by the
framework's test suite). In your standalone module, replace the import
prefix `github.com/gocake-dev/gocake/examples/blog` with your own
module path (`example.com/blog`).

Once all files are in place, run the migrations and start the server from
the `blog` directory:

```shell
go run ./cmd/cake migrations migrate
go run ./cmd/cake server
```

Without `DATABASE_URL` the database is `tmp/blog.sqlite`. Open
<http://localhost:8765/>, register at `/users/add`, log in and write an
article.

## The layout of the application

The blog is split into packages the way a CakePHP application is split
into directories:

| Path | Holds | CakePHP |
|---|---|---|
| `cmd/cake/main.go` | the binary: `cake server`, `cake migrations migrate`, ... | `bin/cake` |
| `app/application.go` | the `Application`: configuration, middleware, controllers, commands | `src/Application.php` |
| `config/routes.go` | the routes | `config/routes.php` |
| `config/migrations/` | the migrations | `config/Migrations/` |
| `model/` | tables (`*_table.go`) and entities (`*_entity.go`) | `src/Model/Table`, `src/Model/Entity` |
| `controller/` | the controllers | `src/Controller` |
| `templates/` | the layout and the pages (the flash elements come with the bootstrap template set) | `templates/` |
| `webroot/` | the stylesheet | `webroot/` |

The binary is only a few lines; everything it can do comes from the
application:

```go
// Command cake is the blog's console: `cake migrations migrate`, and the
// other commands listed by `cake help`.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/examples/blog/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(app.New(), "cake").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
```

## The database

One migration creates the four tables: `users`, `articles`, `tags` and the
join table `articles_tags`, whose primary key is the pair of ids. Article
slugs and user email addresses get unique indexes; so do tag titles.

```go
// Change creates the tables.
func (m *CreateCmsSchema) Change(ctx context.Context) error {
	err := m.Table("users", nil).
		AddColumn("email", migration.TypeString, migration.Options{"limit": 255, "null": false}).
		AddColumn("password", migration.TypeString, migration.Options{"limit": 255, "null": false}).
		AddColumn("created", migration.TypeDatetime, nil).
		AddColumn("modified", migration.TypeDatetime, nil).
		AddIndex([]string{"email"}, migration.Options{"unique": true}).
		Create(ctx)
	if err != nil {
		return err
	}

	err = m.Table("articles", nil).
		AddColumn("user_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("title", migration.TypeString, m.titleOptions(migration.Options{"limit": 255, "null": false})).
		AddColumn("slug", migration.TypeString, m.titleOptions(migration.Options{"limit": 191, "null": false})).
		AddColumn("body", migration.TypeText, nil).
		AddColumn("published", migration.TypeBoolean, migration.Options{"default": false}).
		AddColumn("created", migration.TypeDatetime, nil).
		AddColumn("modified", migration.TypeDatetime, nil).
		AddIndex([]string{"slug"}, migration.Options{"unique": true}).
		AddIndex([]string{"user_id"}, nil).
		Create(ctx)
	if err != nil {
		return err
	}

	err = m.Table("tags", nil).
		AddColumn("title", migration.TypeString, m.titleOptions(migration.Options{"limit": 191})).
		AddColumn("created", migration.TypeDatetime, nil).
		AddColumn("modified", migration.TypeDatetime, nil).
		AddIndex([]string{"title"}, migration.Options{"unique": true}).
		Create(ctx)
	if err != nil {
		return err
	}

	return m.Table("articles_tags", migration.Options{"id": false, "primary_key": []string{"article_id", "tag_id"}}).
		AddColumn("article_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("tag_id", migration.TypeInteger, migration.Options{"null": false}).
		AddIndex([]string{"tag_id"}, nil).
		Create(ctx)
}
```

The titles and slugs get a collation that compares them byte by byte on
every database, so that "Go" and "go" are two tags everywhere, as they
are on SQLite. `Adapter()` tells a migration which database it runs on:

```go
// titleOptions adds to opts the collation that makes the database compare
// article titles, slugs and tag titles byte by byte, as SQLite does: MySQL's binary
// collation instead of the adapter's default utf8mb4_unicode_ci, and
// PostgreSQL's "C" instead of the server's locale. Titles then sort the
// same way everywhere (unicode_ci sorts punctuation before digits), and
// tags "Go" and "go" are two tags rather than a duplicate of the unique
// index that buildTags, comparing exactly, would keep trying to insert;
// likewise uniqueSlug compares the slugs it reads exactly.
// The collation names differ per database, so they follow the adapter.
func (m *CreateCmsSchema) titleOptions(opts migration.Options) migration.Options {
	switch m.Adapter().(type) {
	case *migration.MysqlAdapter:
		opts["collation"] = "utf8mb4_bin"
	case *migration.PostgresAdapter:
		opts["collation"] = "C"
	}
	return opts
}
```

The migrations are listed by version in a `Source`, which the migration
commands of the application are given:

```go
// Source returns the migrations of the package.
func Source() *migration.Source {
	return migration.NewSource().
		Add(20240101000000, &CreateCmsSchema{})
}
```

## Articles: the entity and the table

An article is a struct embedding `orm.Entity`. The `json` tags make an
article serialize with its column names, as CakePHP serializes an entity;
`Tags` is filled by the association below; `TagString` is a *virtual*
field (`orm:"tag_string,virtual"`): the form sets it, but it is no column.

```go
// Article is a row of the articles table. JSON keys are the column
// names, as CakePHP serializes an entity.
type Article struct {
	orm.Entity
	ID        int       `json:"id"`
	UserID    int       `json:"user_id"`
	Title     string    `json:"title"`
	Slug      string    `json:"slug"`
	Body      string    `json:"body"`
	Published bool      `json:"published"`
	Created   time.Time `json:"created"`
	Modified  time.Time `json:"modified"`
	// Tags are the article's tags, read with Contain("Tags").
	Tags []Tag `json:"tags"`
	// TagString is the tags as the form shows them, "go, web": set
	// from the form, turned into Tags when the article is saved, and
	// never stored itself.
	TagString string `orm:"tag_string,virtual" json:"-"`
}
```

`Accessible` is CakePHP's `$_accessible`: the fields that request data may
set. The slug, the author and the times are not among them.

```go
// Accessible opens the title, body, published flag and tag string to
// form data. The
// slug comes from the title, the author from the login, and the key and
// timestamps from the table, so a form cannot set any of them.
func (Article) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true, "published": true, "tag_string": true}
}
```

The table is built once, when the application starts, by a constructor that
sets up what CakePHP's `initialize()` does: the association to tags, the
validator, the `Timestamp` behavior and a before-save callback.

```go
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
```

```go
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
```

The tags arrive as one form field, so nothing else limits how many there
are or how long they get. A rule of its own, added with `Add`, refuses
more than `MaxTags` different tags, or a tag longer than the tags' title
column, as an error on `tag_string` that the form shows next to the field.
`tagTitles` stops reading at the first tag over the limit, so even a
megabyte of tags costs one short pass:

```go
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
```

The callback gives a new article a slug made from its title, and turns the
tag string into tags. A slug must be unique, so it takes the next free one,
found from one query of the slugs that start the same way:

```go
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
```

```go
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
```

## Reading articles

The controller embeds `controller.BaseController` and holds the table it
needs. `Index` paginates: `controller.Paginate` reads `page`, `sort` and
`direction` from the query string within the limits of a
`paging.Settings` (package `github.com/gocake-dev/gocake/datasource/paging`),
and the paginator helper in the template makes the links for them.

```go
// Index lists the articles twenty to a page, newest first; the page,
// sort and direction query parameters choose the page and the order.
// Articles written in the same second keep the order they were added in.
func (c *ArticlesController) Index(ctx context.Context) error {
	articles, err := controller.Paginate(ctx, c, c.Articles.Find(), paging.Settings{
		Order: []paging.Order{
			{Field: "Articles.created", Direction: paging.Desc},
			{Field: "Articles.id", Direction: paging.Desc},
		},
	})
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.ViewBuilder().SetOption("serialize", []string{"articles"})
	return nil
}
```

`View` takes the slug from the URL (`/articles/view/<slug>`). `FirstOrFail`
returns an error that the error handler turns into a 404 page when no
article has the slug. `Contain("Tags")` loads the article's tags with it.

```go
// View shows the article with the slug and its tags, or answers 404.
func (c *ArticlesController) View(ctx context.Context, slug string) error {
	article, err := c.Articles.Find().Contain("Tags").Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	c.Set("article", article)
	c.ViewBuilder().SetOption("serialize", []string{"article"})
	return nil
}
```

The templates are `templates/Articles/index.html` and `view.html`. In the
list, `(paginator).Sort` writes a column heading that sorts by it,
`Prev`/`Next` move between pages and `Numbers` links the pages around
the current one:

```html
{{assign "title" "Articles"}}
<h1>Articles</h1>
<div class="table-responsive">
<table class="table align-middle">
  <thead>
  <tr>
    <th>{{(paginator).Sort "title"}}</th>
    <th>{{(paginator).Sort "created"}}</th>
    {{- if (identity).IsLoggedIn}}
    <th>Actions</th>
    {{- end}}
  </tr>
  </thead>
  <tbody>
  {{range .articles.Items}}
  <tr>
    <td><a href="/articles/view/{{.Slug}}">{{.Title}}</a></td>
    <td>{{.Created.Format "2006-01-02 15:04"}}</td>
    {{- if (identity).IsLoggedIn}}
    <td>
      <a class="btn btn-sm btn-outline-primary" href="/articles/edit/{{.Slug}}">Edit</a>
      {{(form).Create nil "url" (printf "/articles/delete/%s" .Slug) "class" "d-inline"}}{{(form).Button "Delete" "class" "btn btn-sm btn-outline-danger" "confirm" (printf "Delete %q?" .Title)}}{{(form).End}}
    </td>
    {{- end}}
  </tr>
  {{else}}
  <tr><td colspan="2">No articles yet.</td></tr>
  {{end}}
  </tbody>
</table>
</div>
<nav aria-label="Pages">
<ul class="pagination">
  {{(paginator).Prev "« previous"}}
  {{(paginator).Numbers}}
  {{(paginator).Next "next »"}}
</ul>
</nav>
```

```html
{{assign "title" .article.Title}}
<article>
  <h1>{{.article.Title}}</h1>
  <p>{{.article.Body}}</p>
  {{with .article.Tags}}<p class="tags">Tags:{{range .}} <a href="/articles/tagged/{{.Title}}">{{.Title}}</a>{{end}}</p>{{end}}
  <p><small>Created: {{.article.Created.Format "2006-01-02 15:04"}}</small></p>
  {{if (identity).IsLoggedIn}}<p><a href="/articles/edit/{{.article.Slug}}">Edit</a></p>{{end}}
</article>
```

The layout holds the navigation, shows the flash messages and places the
page in `{{fetch "content"}}`. `(identity).IsLoggedIn` comes from the
authentication added at the end of this tutorial. It links Bootstrap, which
gocake embeds and serves itself (see the middleware queue below), and the
blog's own stylesheet after it; `(request).Path` is the path of the page
being shown, which marks its entry in the navbar with `aria-current`.
It also loads `/gocake/1/confirm.js` (`view.ConfirmScript`): the delete
button's `"confirm"` option writes the question into
`data-confirm-message`, and that script asks it before the form is sent,
so the page needs no inline `onclick`.

```html
<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Blog: {{fetch "title"}}</title>
  <link rel="stylesheet" href="/bootstrap/5.3.9/bootstrap.min.css">
  <link rel="stylesheet" href="/css/style.css">
  <script src="/bootstrap/5.3.9/bootstrap.bundle.min.js" defer></script>
  <script src="/gocake/1/confirm.js" defer></script>
</head>
<body>
  {{- $here := (request).Path}}
  {{- $articles := or (eq $here "/") (eq $here "/articles")}}
  <nav class="navbar navbar-expand-md border-bottom mb-4" aria-label="Main">
    <div class="container">
      <a class="navbar-brand" href="/">Blog</a>
      <button class="navbar-toggler" type="button" data-bs-toggle="collapse" data-bs-target="#main-nav" aria-controls="main-nav" aria-expanded="false" aria-label="Toggle navigation">
        <span class="navbar-toggler-icon"></span>
      </button>
      <div class="collapse navbar-collapse" id="main-nav">
        <ul class="navbar-nav me-auto">
          <li class="nav-item"><a class="nav-link{{if $articles}} active{{end}}"{{if $articles}} aria-current="page"{{end}} href="/articles">Articles</a></li>
          {{- if (identity).IsLoggedIn}}
          <li class="nav-item"><a class="nav-link{{if eq $here "/articles/add"}} active{{end}}"{{if eq $here "/articles/add"}} aria-current="page"{{end}} href="/articles/add">New article</a></li>
          {{- end}}
        </ul>
        {{- if (identity).IsLoggedIn}}
        {{(form).Create nil "url" "/users/logout" "class" "d-flex"}}{{(form).Button "Log out" "class" "btn btn-outline-secondary btn-sm"}}{{(form).End}}
        {{- else}}
        <ul class="navbar-nav">
          <li class="nav-item"><a class="nav-link{{if eq $here "/users/login"}} active{{end}}"{{if eq $here "/users/login"}} aria-current="page"{{end}} href="/users/login">Log in</a></li>
          <li class="nav-item"><a class="nav-link{{if eq $here "/users/add"}} active{{end}}"{{if eq $here "/users/add"}} aria-current="page"{{end}} href="/users/add">Register</a></li>
        </ul>
        {{- end}}
      </div>
    </div>
  </nav>
  <main class="container">
    {{(flash).Render "flash"}}
    {{fetch "content"}}
  </main>
</body>
</html>
```

## Routes

`config/routes.go` connects `/` to the article list and uses the fallback
routes for everything else: `/articles/view/my-title` reaches
`ArticlesController.View` with `my-title`. `DashedRouteClass` makes the URLs
dashed, and `SetExtensions("json")` lets every URL end in `.json`, which
selects the JSON view (below).

```go
// Routes connects the blog's routes: the home page is the articles index,
// /articles/tagged/<tag>/... lists the articles with those tags, URLs are
// dashed ("/my-posts/my-view"), the fallback routes reach any
// controller's actions, and every route also answers with a .json
// extension (/articles.json), which selects the JSON view.
func Routes(routes *routing.RouteBuilder) {
	routes.SetRouteClass(routing.DashedRouteClass)
	routes.SetExtensions("json")
	routes.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/tagged/*", map[string]string{"controller": "Articles", "action": "tags"}, routing.RouteOptions{})
	})
	routes.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})
}
```

`go run ./cmd/cake routes` lists the routes this connects.

## Writing articles

`Add` shows an empty form on GET. On POST it patches the posted data into
a new article, which validates it, sets the author and saves. A saved
article gets a flash message and a redirect; an invalid one shows the form
again, with the messages next to the fields.

```go
// Add shows the form for a new article and, on POST, saves it as the
// logged-in user's and goes back to the list. Invalid data shows the form
// again with the errors.
func (c *ArticlesController) Add(ctx context.Context) error {
	article := &model.Article{}
	if c.Request().IsMethod("post") {
		if err := c.Articles.PatchEntity(ctx, article, c.Request().ParsedBody()); err != nil {
			return err
		}
		userID, err := c.userID()
		if err != nil {
			return err
		}
		article.UserID = userID
		saved, err := c.Articles.Save(ctx, article)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("Your article has been saved.")
			return c.Redirect("/articles")
		}
		c.Flash().Error("Unable to add your article.")
	}
	c.Set("article", article)
	return nil
}
```

The form helper builds the form from the article: `Create` opens it (with
the CSRF token), `Control` writes a labelled input with the posted value
and its error message:

```html
{{assign "title" "Add Article"}}
<h1>Add Article</h1>
<div class="articles form">
  {{(form).Create .article}}
  <fieldset>
    {{(form).Control "title"}}
    {{(form).Control "body" "rows" "3"}}
    {{(form).Control "tag_string" "type" "text" "label" "Tags"}}
  </fieldset>
  {{(form).Button "Save Article"}}
  {{(form).End}}
</div>
```

`Edit` finds the article, fills in its tag string, and saves it the same
way; `Delete` refuses GET, so that no link can delete anything, and the
index offers it as a small POST form with a Delete button and the CSRF
token:

```go
// Delete removes the article, by POST (the index's delete links) or by
// DELETE, and goes back to the list. GET is refused with 405, so a
// crawler or a prefetch cannot delete anything. Only the author may
// delete; anybody else gets 403.
func (c *ArticlesController) Delete(ctx context.Context, slug string) error {
	if err := c.Request().AllowMethod("post", "delete"); err != nil {
		return err
	}
	article, err := c.Articles.Find().Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	if err := c.mustOwn(article); err != nil {
		return err
	}
	deleted, err := c.Articles.Delete(ctx, article)
	if err != nil {
		return err
	}
	if deleted {
		c.Flash().Success(fmt.Sprintf("The %s article has been deleted.", article.Title))
	} else {
		c.Flash().Error(fmt.Sprintf("The %s article could not be deleted.", article.Title))
	}
	return c.Redirect("/articles")
}
```

## Tags

Articles and tags are linked through `articles_tags`, a *belongs to many*
association, set up in `NewArticlesTable` above with
`orm.AddBelongsToMany`. The tags table itself is small:

```go
// NewTagsTable returns the tags table on the default connection; tags
// keep their created and modified times.
func NewTagsTable() *TagsTable {
	t := &TagsTable{Table: orm.NewTable[Tag](orm.TableConfig{Alias: "Tags"})}
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}
```

The form edits the tags as one text field, `tag_string` ("go, web"). The
table's before-save callback turns it into tags: the ones that exist, and
new ones for the other titles. Saving an article with `Tags` marked dirty
replaces its links in `articles_tags`.

```go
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
```

Two visitors adding the same new tag at once both try to insert it, and
the unique index refuses the second. `Save` is overridden to try the loser
again in a new transaction, which then finds the winner's tag:

```go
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
```

A *finder* is a method that returns a query. `FindTagged` finds the
articles with any of the given tags, through a join on the association:

```go
// FindTagged returns a query for the articles carrying any of the tags,
// each once; with no tags, the
// articles without any tag. It is the CMS tutorial's custom finder.
func (t *ArticlesTable) FindTagged(tags []string) *orm.Query[Article] {
	if len(tags) == 0 {
		return t.Find().LeftJoinWith("Tags").Where(map[string]any{t.Tags.AliasField("title") + " IS": nil})
	}
	return t.Find().InnerJoinWith("Tags").Where(map[string]any{t.Tags.AliasField("title") + " IN": tags}).Distinct()
}
```

Its action takes the rest of the URL as tags: `/articles/tagged/go/web`
calls `Tags(ctx, "go", "web")`. The route for it is the scope in
`Routes` above. Each tag becomes a value of the query's `IN` list, so the
action refuses a URL with more tags than an article may have.

```go
// Tags lists the articles that carry any of the tags in the URL
// (/articles/tagged/go/web), each once. The page is public. A URL naming
// more than model.MaxTags tags, the most an article may carry, answers
// 404, so the IN list of the query stays bounded.
func (c *ArticlesController) Tags(ctx context.Context, tags ...string) error {
	if len(tags) > model.MaxTags {
		return cakehttp.NewNotFoundError("Not Found")
	}
	articles, err := c.Articles.FindTagged(tags).All(ctx)
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.Set("tags", tags)
	return nil
}
```

## Users

A user has an email address and a password hash. The password is left out
of JSON, so that the hash is never written to the session or an API
response:

```go
// User is a row of the users table. Password holds a bcrypt hash once the
// user is saved; it is left out of JSON, so the hash never reaches the
// session store or an API response. JSON keys are the column names, as
// CakePHP serializes an entity, so the identity read back from the
// session has its "id".
type User struct {
	orm.Entity
	ID       int       `json:"id"`
	Email    string    `json:"email"`
	Password string    `json:"-"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
}
```

The table validates the email address and the password, and has an
*application rule*: the email address must be unique. Rules run on save
after validation, with the database at hand.

```go
// validationDefault checks registration data: a well-formed email, and a
// password of at least 8 characters that bcrypt can hash whole (72
// bytes).
func (t *UsersTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.Email("email").
		RequirePresence("email", validation.On(validation.OnCreate)).
		NotEmptyString("email")
	v.MinLength("password", 8).
		MaxLengthBytes("password", 72).
		RequirePresence("password", validation.On(validation.OnCreate)).
		NotEmptyString("password")
	return v
}
```

```go
// buildRules makes email addresses unique.
func (t *UsersTable) buildRules(rules *orm.RulesChecker[User]) {
	rules.Add(rules.IsUnique([]string{"email"}, ""))
}
```

Registering hashes the password (with bcrypt, through
`authentication.DefaultPasswordHasher`) before saving:

```go
// Add shows the registration form and, on POST, creates the user with a
// hashed password and sends them to the login page. Invalid data, or an
// email that is already registered, shows the form again with the
// errors.
func (c *UsersController) Add(ctx context.Context) error {
	user := &model.User{}
	req := c.Request()
	if req.IsMethod("post") {
		if err := c.Users.PatchEntity(ctx, user, req.ParsedBody()); err != nil {
			return err
		}
		if !user.HasErrors() {
			hash, err := c.Hasher.Hash(user.Password)
			if err != nil {
				return err
			}
			user.Password = hash
		}
		saved, err := c.Users.Save(ctx, user)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("The user has been saved.")
			return c.Redirect("/users/login")
		}
		c.Flash().Error("The user could not be saved. Please, try again.")
	}
	c.Set("user", user)
	return nil
}
```

## Logging in

Authentication is middleware. For each request the application builds an
`authentication.Service` with two authenticators: the session, which
recognises a visitor who has logged in, and a form on `/users/login`, which
checks a posted email and password against the users table. A visitor of a
protected page is redirected to the login page, with the page they wanted
in `?redirect=`. The service and its identifier remember one request's
result, so the function builds new ones every time; the middleware refuses
a request with `authentication.ErrServiceReused` if it is handed one that
another request already used.

```go
// AuthenticationService builds the authentication of one request: the
// user kept in the session, or the email and password posted to
// /users/login. Visitors of protected pages are sent to the login page
// with the page they wanted in ?redirect=.
func (a *Application) AuthenticationService(_ *cakehttp.ServerRequest) *authentication.Service {
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		UsernameFields: []string{"email"},
		Resolver:       a.users,
	})
	return authentication.NewService(authentication.ServiceConfig{
		UnauthenticatedRedirect: "/users/login",
		QueryParam:              "redirect",
	}).
		AddAuthenticator(authentication.NewSessionAuthenticator(identifier, authentication.SessionAuthenticatorConfig{})).
		AddAuthenticator(authentication.NewFormAuthenticator(identifier, authentication.FormAuthenticatorConfig{
			LoginURL:      []string{"/users/login"},
			UsernameField: "email",
		}))
}
```

The middleware queue puts it after routing, body parsing and CSRF
protection. It starts with the security headers, among them a
Content-Security-Policy that lets pages load only what the blog itself
serves; then `cakeerror.Middleware` (package
`github.com/gocake-dev/gocake/cakeerror`), which turns an error or a panic
further down into a page rendered from `templates/Error/` in
`templates/layout/error.html` (the framework ships both in the default
look; the blog keeps its own error layout, so the page has the blog's
stylesheet and navbar, and with `DEBUG=true` the page shows the error
chain); then two asset middlewares: `view.Assets()` holds the Bootstrap
files the layout links, at a versioned path a browser may cache for a
year, and `webroot/` holds the blog's own files:

```go
// Middleware sets up the blog's middleware queue: security headers with a
// same-origin Content-Security-Policy, error pages rendered from the
// templates (with DEBUG=true, with the details), the framework's assets (Bootstrap),
// the files in webroot/, routing, JSON request bodies, CSRF protection, the login attempt
// limit, authentication, then the controllers.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		cakehttp.NewSecurityHeadersMiddleware().
			NoSniff().
			SetXFrameOptions(cakehttp.FrameSameOrigin, "").
			SetReferrerPolicy(cakehttp.ReferrerStrictOriginWhenCrossOrigin).
			SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf),
		cakeerror.NewMiddleware(cakeerror.Config{Templates: a.templates, Debug: a.debug}),
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}),
		a.loginLimit,
		authentication.NewMiddleware(a.AuthenticationService),
	)
}
```

The login action has little to do: the middleware has already checked a
posted form, and the action redirects when the result is valid.

```go
// Login shows the login form. The authentication middleware has already
// checked a posted form: a valid login forgets the failed attempts on the
// account and goes to the page the visitor came from (?redirect=) or the
// articles; a failed one shows the form again with an error.
func (c *UsersController) Login(_ context.Context) error {
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	if result := auth.Result(); result != nil && result.IsValid() {
		// Only a login by the form forgets the attempts: a visitor
		// already logged in through the session who posts another
		// address must not wipe that address's count.
		_, byForm := auth.Service().AuthenticationProvider().(*authentication.FormAuthenticator)
		if c.LoginAttempts != nil && byForm {
			if err := c.LoginAttempts.Reset(c.Request()); err != nil {
				return err
			}
		}
		return c.Redirect(auth.LoginRedirect("/articles"))
	}
	if c.Request().IsMethod("post") {
		c.Flash().Error("Invalid email or password")
	}
	return nil
}
```

```go
// Logout ends the session and sends the visitor to the login page. It
// answers POST only: the layout offers it as a form with the CSRF token,
// so a link or an image on another site cannot log anybody out.
func (c *UsersController) Logout(_ context.Context) error {
	if err := c.Request().AllowMethod("post"); err != nil {
		return err
	}
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{LogoutRedirect: "/users/login"})
	if err != nil {
		return err
	}
	redirect, err := auth.Logout()
	if err != nil {
		return err
	}
	c.Flash().Success("You have been logged out.")
	return c.Redirect(redirect)
}
```

Which actions need a login is the controller's choice, in `BeforeFilter`,
which runs before every action. Anybody may read; everything else needs a
logged-in user. It also adds the JSON view, described next.

```go
// BeforeFilter lets anyone read articles; every other action needs a
// logged-in user, and a visitor is sent to the login page. Pages can be
// rendered as JSON (/articles.json) besides HTML.
func (c *ArticlesController) BeforeFilter(_ context.Context) error {
	c.AddViewClasses(view.JSONView)
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	return auth.AllowUnauthenticated("index", "view", "tags").CheckIdentity()
}
```

Only an article's author may change it; anybody else gets 403:

```go
// mustOwn answers 403 unless the logged-in user wrote the article.
func (c *ArticlesController) mustOwn(article *model.Article) error {
	userID, err := c.userID()
	if err != nil {
		return err
	}
	if article.UserID != userID {
		return cakehttp.NewForbiddenError("You are not allowed to change this article.")
	}
	return nil
}
```

The blog also limits failed logins per account with
`cakehttp.RateLimitMiddleware` (`newLoginLimit` in `app/application.go`):
past five in fifteen minutes the login answers 429. It counts every
request to the login action whose body carries an email and a password,
whatever its method, charges it to the user the address finds (so that
spellings a MySQL collation treats as equal share one count), and only a
login by the form (`auth.Service().AuthenticationProvider()`) resets the
count. [Rate limiting](/rate-limiting/) explains each of these choices.

## JSON

`/articles.json` and `/articles/view/<slug>.json` answer with JSON instead
of HTML. Two things make that happen: the route extension (`SetExtensions`
in `Routes`) and the JSON view class added in `BeforeFilter`. An action
names the view variables the JSON view writes with the `serialize`
option, as `Index` and `View` above do.

## Putting it together

The `Application` creates the tables and registers the controllers with a
factory that makes a new controller for each request. The templates use
the `bootstrap` template set, so every `(form).Control` is a labelled
Bootstrap control, a field with an error is marked `is-invalid` with
its message below it, the paginator writes Bootstrap's pagination
component and the flash messages are alerts from the set's own
`element/flash/*.html` (an application's file of the same name wins). The identity helper lets templates ask
`(identity).IsLoggedIn`.

```go
// New returns the blog application with its routes, controllers and
// templates. Templates can call {{(identity)...}}, the logged-in user.
// Templates are read from templates/ under the working
// directory; with DEBUG=true they are re-read on every request.
func New() *Application {
	routes := routing.NewRouteCollection()
	config.Routes(routing.NewRouteBuilder(routes, "/", nil))
	debug := os.Getenv("DEBUG") == "true"
	articles := model.NewArticlesTable(model.NewTagsTable())
	users := model.NewUsersTable()
	hasher := authentication.DefaultPasswordHasher{}
	a := &Application{
		routes: routes,
		debug:  debug,
		users:  authentication.NewOrmResolver(users.Table),
		templates: view.NewTemplates(os.DirFS("templates"), debug).
			UseTemplateSet(view.TemplateSetBootstrap).
			AddHelper("identity", func(v *view.View) any {
				return authentication.NewIdentityHelper(v, authentication.IdentityHelperConfig{})
			}),
	}
	a.controllers = controller.NewFactory().
		SetTemplates(a.templates).
		Register("Articles", func() controller.Controller {
			return &blogcontroller.ArticlesController{Articles: articles}
		}).
		Register("Users", func() controller.Controller {
			return &blogcontroller.UsersController{Users: users, Hasher: hasher, LoginAttempts: a.loginLimit}
		})
	return a
}
```

`Bootstrap` runs once when a command starts, before the server listens. It
reads the configuration from the environment: the database
(`DATABASE_URL`), the security salt that signs CSRF tokens
(`SECURITY_SALT`), and the public URL used in redirects
(`APP_BASE_URL`).

```go
// Bootstrap opens webroot/ under the working directory, whose files the
// server serves; sets the security salt from SECURITY_SALT and the public
// base URL from APP_BASE_URL; and configures the default database
// connection from DATABASE_URL. Without DATABASE_URL, the blog uses
// tmp/blog.sqlite under the working directory. Without SECURITY_SALT, a
// random salt is made for the process, so tokens do not survive a
// restart. Without APP_BASE_URL, redirects carry paths only.
// LOGIN_MAX_ATTEMPTS is the number of failed logins allowed per email
// address (DefaultLoginMaxAttempts when unset).
func (a *Application) Bootstrap(_ context.Context) error {
	maxAttempts := DefaultLoginMaxAttempts
	if v := os.Getenv("LOGIN_MAX_ATTEMPTS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("LOGIN_MAX_ATTEMPTS: want a positive number, not %q", v)
		}
		maxAttempts = n
	}
	loginLimit, err := newLoginLimit(maxAttempts, a.users) //nolint:contextcheck // its lookups run per request on req.Context(), not on the startup ctx
	if err != nil {
		return fmt.Errorf("login limit: %w", err)
	}
	a.loginLimit = loginLimit
	webroot, err := os.OpenRoot("webroot")
	if err != nil {
		return fmt.Errorf("webroot: %w", err)
	}
	a.webroot = webroot
	salt := os.Getenv("SECURITY_SALT")
	if salt == "" {
		if salt, err = utility.RandomString(64); err != nil {
			return err
		}
	}
	utility.SetSalt(salt)
	if err := routing.SetFullBaseURL(os.Getenv("APP_BASE_URL")); err != nil {
		return fmt.Errorf("APP_BASE_URL: %w", err)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dir, err := filepath.Abs("tmp")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		dsn = "sqlite:///" + filepath.Join(dir, "blog.sqlite")
	}
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	return datasource.SetConfig("default", config)
}
```

```go
// Console adds the blog's commands.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("version", &command.VersionCommand{}).
		Add("migrations migrate", migrations.NewMigrateCommand(blogmigrations.Source())).
		Add("migrations rollback", migrations.NewRollbackCommand(blogmigrations.Source())).
		Add("migrations status", migrations.NewStatusCommand(blogmigrations.Source())).
		Add("server", command.NewServerCommand(a)).
		Add("routes", command.NewRoutesCommand(a.routes))
}
```

## Where to go next

[Scaffolding](/scaffolding/) shows the other way to get pages for a table:
the depot in `examples/depot` serves its admin pages from scaffolded
controllers and bakes code from them. [Coming from
CakePHP](/coming-from-cakephp/) maps the rest of CakePHP to gocake, and
[not-ported](/not-ported/) lists what is not there.
