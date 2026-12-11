---
title: "The user interface"
linkTitle: "User interface"
group: "The Basics"
weight: 10
description: "The default look: Bootstrap 5 served by the framework, one layout, the bootstrap template set for the helpers, theming with CSS variables, and how to replace or remove all of it."
---

gocake ships one default look, so that a scaffold, a baked page and your
own templates are presentable and consistent before you write any CSS.
It is [Bootstrap 5](https://getbootstrap.com/), with three properties
worth knowing:

- The framework serves the files itself, from the package
  `github.com/gocake-dev/gocake/view`. No page loads anything from
  another host.
- Nothing it writes needs an inline style, an inline script or an inline
  event handler, so a strict `Content-Security-Policy` (the blog sends
  `cakehttp.ContentSecurityPolicySelf`, `default-src 'self'`) works. The
  one exception is `(form).PostLink`, which needs an `onclick` to submit
  its form; use `(form).PostButton` on such pages (see below).
- It is opt-in in your code, in three places, and each can be replaced:
  the asset middleware, the template set of the helpers, and your layout.

The applications in the repository (the [installation](/installation/)
sample, the [quickstart](/quickstart/), the blog of the
[tutorial](/tutorial/) and the depot of [scaffolding](/scaffolding/)) all
use it, and `bake` writes it.

## Turning it on

An application uses the default look by doing three things. The excerpts
are from the installation sample, the smallest application in the
repository.

The helpers write Bootstrap's markup once the templates use the
`bootstrap` template set:

```go
// New connects the home page to NotesController.Index and registers the
// controller with the templates under templates/, in the default look:
// Bootstrap's markup from the bootstrap template set.
func New() *Application {
	routes := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(routes, "/", nil)
	builder.Connect("/", map[string]string{"controller": "Notes", "action": "index"}, routing.RouteOptions{})

	notes := NewNotesTable()
	controllers := controller.NewFactory().
		SetTemplates(view.NewTemplates(os.DirFS("templates"), false).
			UseTemplateSet(view.TemplateSetBootstrap)).
		Register("Notes", func() controller.Controller {
			return &NotesController{Notes: notes}
		})
	return &Application{routes: routes, controllers: controllers}
}
```

The framework's files are served by an asset middleware over
`view.Assets()`, placed before the one for your own `webroot/` and before
routing. `view.AssetCacheTime` lets browsers keep them for a long time:
their paths carry a version number.

```go
// Middleware serves the framework's assets (Bootstrap) and the files in
// webroot/, and routes every other request before it reaches Handle.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
	)
}
```

`view.Assets()` holds:

| Path | Constant | Template helper | What |
|---|---|---|---|
| `/bootstrap/5.3.9/bootstrap.min.css` | `view.BootstrapCSS` | `{{asset "bootstrap"}}` / `{{asset "bootstrap.css"}}` | Bootstrap's stylesheet |
| `/bootstrap/5.3.9/bootstrap.bundle.min.js` | `view.BootstrapJS` | `{{asset "bootstrap.js"}}` | Bootstrap's script (the navbar toggler, dismissable alerts) |
| `/gocake/1/confirm.js` | `view.ConfirmScript` | `{{asset "confirm"}}` / `{{asset "confirm.js"}}` | asks before a button with a `confirm` option submits |

Use `{{asset "bootstrap"}}`, `{{asset "bootstrap.js"}}`, and
`{{asset "confirm"}}` in layouts (or `view.AssetURL` in Go code) so your
layout stays decoupled from Bootstrap/script version bumps and
automatically respects a sub-path mount (`APP_BASE_PATH`).

## The layout

`templates/layout/default.html` is the default layout, as in CakePHP's
skeleton. It is yours: the framework links nothing by itself. The
installation sample's is the smallest that uses the look: language and
viewport set, Bootstrap's stylesheet, then the application's theme
stylesheet, then the two scripts (deferred), and one `<main>` in a
container.

```html
<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{fetch "title"}}</title>
  <link rel="stylesheet" href="/bootstrap/5.3.9/bootstrap.min.css">
  <link rel="stylesheet" href="/css/style.css">
  <script src="/bootstrap/5.3.9/bootstrap.bundle.min.js" defer></script>
  <script src="/gocake/1/confirm.js" defer></script>
</head>
<body>
  <main class="container py-4">
    {{fetch "content"}}
  </main>
</body>
</html>
```

The blog's layout adds a navbar that marks the current page with
`aria-current="page"` (it reads the path with `{{(request).Path}}`) and
renders the flash messages at the top of `<main>`; the
[tutorial](/tutorial/) quotes it. Each page writes its own one `<h1>`.

Error pages use the layout `layout/error.html`. With the bootstrap set an
application that has none gets the set's: Bootstrap and `/css/style.css`,
so a 404 looks like the rest of the site.

## What the template sets write

FormHelper and PaginatorHelper write their markup from string templates,
as in CakePHP. A *template set* is a named collection of those templates
plus template files (such as the flash elements). Two are built in:

- `view.TemplateSetDefault` is CakePHP's own markup, unchanged. It is the
  one used until `UseTemplateSet` is called.
- `view.TemplateSetBootstrap` is Bootstrap's: a control in a `.mb-3`
  container with a `.form-label`; inputs and text areas with
  `form-control`, selects with `form-select`, checkboxes and radio buttons
  in `.form-check`; buttons `btn btn-primary`; pagination items as
  `page-item`/`page-link`; flash messages as alerts with `role="alert"`
  coloured by kind (`flash/success`, `flash/error`, `flash/warning`,
  `flash/info`, `flash/default`).

An invalid control is marked for both styles and assistive technology:
`aria-invalid="true"`, and `aria-describedby` naming the element with the
message. This test from the user-interface sample shows a title that
failed validation, written by each set:

```go
// The default set is CakePHP's own markup: an application that keeps it
// and writes its own layout and stylesheet needs nothing of Bootstrap.
// Its flash elements are the application's (templates/element/flash/).
func TestTheDefaultSetIsCakePHPsMarkup(t *testing.T) {
	got := render(t, view.TemplateSetDefault, `{{(form).Create .note}}{{(form).Control "title"}}{{(form).End}}`)
	want := `<div class="input text error"><label for="title">Title</label>` +
		`<input type="text" name="title" id="title" class="form-error" aria-invalid="true" aria-describedby="title-error" value="">` +
		`<div class="error-message" id="title-error">Give the note a title</div></div>`
	if !strings.Contains(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The bootstrap set writes Bootstrap's form classes, and its flash
// elements are alerts.
func TestTheBootstrapSet(t *testing.T) {
	got := render(t, view.TemplateSetBootstrap, form)
	for _, want := range []string{
		`<div class="alert alert-success" role="alert">Saved</div>`,
		`<div class="mb-3 text error"><label for="title" class="form-label">Title</label>` +
			`<input type="text" name="title" id="title" class="form-control is-invalid" aria-invalid="true" aria-describedby="title-error" value="">` +
			`<div class="invalid-feedback" id="title-error">Give the note a title</div></div>`,
		`<div class="mb-3"><input type="submit" value="Save" class="btn btn-primary"></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
```

The pagination templates write the items only; the page wraps them in
Bootstrap's component, as the blog's article list does:

```html
<nav aria-label="Pages">
<ul class="pagination">
  {{(paginator).Prev "« previous"}}
  {{(paginator).Numbers}}
  {{(paginator).Next "next »"}}
</ul>
</nav>
```

Deleting is a button in its own small POST form (`(form).PostButton`, or
`(form).Create`, `(form).Button`, `(form).End`). Its `confirm` option
writes `data-confirm-message`, which `confirm.js` asks about; the bootstrap
set writes no `onclick`. `(form).PostLink` keeps CakePHP's markup, an
inline handler, so a page under a strict policy does not use it.

## Theming

Bootstrap reads its colours, fonts and radii from CSS variables
(`--bs-*`). An application restyles the look in one stylesheet of its own,
by convention `webroot/css/style.css`, linked after Bootstrap. The blog's
sets its colour, font and corners, and a dark palette that applies when
the reader's system is set to dark:

```css
:root {
  --bs-primary: #b3261e;
  --bs-primary-rgb: 179, 38, 30;
  --bs-link-color: #b3261e;
  --bs-link-color-rgb: 179, 38, 30;
  --bs-link-hover-color: #8c1d17;
  --bs-link-hover-color-rgb: 140, 29, 23;
  --bs-body-font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
  --bs-border-radius: 0.25rem;
}

@media (prefers-color-scheme: dark) {
  :root {
    color-scheme: dark;
    --bs-body-color: #dee2e6;
    --bs-body-color-rgb: 222, 226, 230;
    --bs-body-bg: #16181b;
    --bs-body-bg-rgb: 22, 24, 27;
    --bs-emphasis-color: #fff;
    --bs-secondary-color: rgba(222, 226, 230, 0.75);
    --bs-tertiary-bg: #22252a;
    --bs-border-color: #3d434a;
    --bs-link-color: #f2847c;
    --bs-link-color-rgb: 242, 132, 124;
    --bs-link-hover-color: #f6a9a3;
    --bs-link-hover-color-rgb: 246, 169, 163;
  }
}
```

Components cache some colours in variables of their own; the blog's
buttons follow the primary colour like this:

```css
.btn-primary {
  --bs-btn-bg: var(--bs-primary);
  --bs-btn-border-color: var(--bs-primary);
  --bs-btn-hover-bg: #8c1d17;
  --bs-btn-hover-border-color: #8c1d17;
  --bs-btn-active-bg: #8c1d17;
  --bs-btn-active-border-color: #8c1d17;
}
```

No script and no `data-bs-theme` attribute are involved, so the theme
works under the same strict policy. `bake template` writes a starting
`webroot/css/style.css` once and never overwrites it (see
[scaffolding](/scaffolding/)).

## Writing a template set

A template set is a `view.TemplateSet` registered under a name with
`view.RegisterTemplateSet`, at start-up, and chosen with
`UseTemplateSet(name)`. Its `Form` and `Paginator` maps replace the
templates they name and keep CakePHP's for the others; its `Files` are
template files that views use when the application has no file of that
name. Registering a name twice panics, and so does choosing a name nobody
registered: both are mistakes in the program, found the first time it
starts.

To change a built-in set, copy it with `view.LookupTemplateSet` and
register the copy under a new name. This one makes Bootstrap's controls
smaller:

```go
// RegisterCompact registers the compact look: the bootstrap set with
// small controls and less space between them. Register template sets
// once, at start-up, before a Templates uses them.
func RegisterCompact() {
	set, _ := view.LookupTemplateSet(view.TemplateSetBootstrap)
	set.Form["containerClass"] = "mb-2"
	set.Form["labelClass"] = "form-label small"
	set.Form["inputClass"] = "form-control form-control-sm"
	set.Form["textareaClass"] = "form-control form-control-sm"
	set.Form["selectClass"] = "form-select form-select-sm"
	set.Form["buttonClass"] = "btn btn-primary btn-sm"
	set.Form["submitClass"] = "btn btn-primary btn-sm"
	set.Form["submitContainer"] = `<div class="mb-2">{{content}}</div>`
	view.RegisterTemplateSet(Compact, set)
}
```

Besides CakePHP's templates and class entries (`errorClass`,
`containerClass`, `requiredClass`, `selectedClass`), a set may give the
class every control of a kind carries, which CakePHP has no entry for:
`inputClass`, `textareaClass`, `selectClass`, `checkboxClass`,
`radioClass`, `rangeClass`, `fileClass`, `labelClass`,
`nestingLabelClass`, and `buttonClass` and `submitClass` for a button
given no class of its own. A control's own `class` option is kept and
the set's class added to it.

A set written from scratch, for a stylesheet of your own, names only the
templates it changes and ships its flash elements as embedded files:

```go
// plainFiles are the plain look's template files: its flash elements.
//
//go:embed templates
var plainFiles embed.FS

// RegisterPlain registers the plain look, written from scratch for the
// application's own stylesheet: each control in a paragraph, an invalid
// one marked with the class "invalid" and followed by its message, the
// current page of a pagination marked for assistive technology, and flash
// messages as paragraphs.
func RegisterPlain() {
	files, err := fs.Sub(plainFiles, "templates")
	if err != nil {
		panic(err)
	}
	view.RegisterTemplateSet(Plain, view.TemplateSet{
		Form: map[string]string{
			"inputContainer":      `<p class="field {{type}}{{required}}">{{content}}</p>`,
			"inputContainerError": `<p class="field {{type}}{{required}}">{{content}}{{error}}</p>`,
			"error":               `<span class="field-error" id="{{id}}">{{content}}</span>`,
			"submitContainer":     `<p class="actions">{{content}}</p>`,
			"errorClass":          "invalid",
		},
		Paginator: map[string]string{
			"current": `<li><a aria-current="page" href="{{url}}">{{text}}</a></li>`,
		},
		Files: files,
	})
}
```

`templates/element/flash/success.html` of that package is one line, and
an element of the application with the same name would win over it:

```html
<p class="flash flash-success" role="status">{{.message}}</p>
```

Its test shows what the form writes:

```go
// The plain look replaces the templates it names and keeps CakePHP's for
// the others; its flash elements come from its own files.
func TestThePlainLook(t *testing.T) {
	got := render(t, Plain, form)
	for _, want := range []string{
		`<p class="flash flash-success" role="status">Saved</p>`,
		`<p class="field text"><label for="title">Title</label>` +
			`<input type="text" name="title" id="title" class="invalid" aria-invalid="true" aria-describedby="title-error" value="">` +
			`<span class="field-error" id="title-error">Give the note a title</span></p>`,
		`<p class="actions"><input type="submit" value="Save"></p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
```

The template placeholders (`{{type}}`, `{{content}}`, ...) are
StringTemplate's, not Go's `html/template`: a set's strings are formatted
by the helpers, and the values they insert are already escaped.

## Replacing or removing Bootstrap

Nothing of the default look is implicit, so leaving it out is a matter of
not adding it:

- **Another CSS framework.** Write a template set for its classes, as
  above, link its files in your layout, and serve them from `webroot/`.
  Drop the `view.Assets()` middleware if nothing links Bootstrap any more.
- **No framework at all.** Do not call `UseTemplateSet` (or choose
  `view.TemplateSetDefault`): the helpers write CakePHP's markup, as in the
  first test above. Write your own layout and stylesheet, your flash
  elements under `templates/element/flash/`, and leave out the
  `view.Assets()` middleware. Error pages then use the framework's plain
  error layout, unless you write `templates/layout/error.html`; no page
  links Bootstrap.

Pages and bake templates you already have keep their Bootstrap classes in
their own markup (`table`, `btn`, `pagination`); those are in your files,
so change them there. The [scaffolding](/scaffolding/) page says what the
scaffold writes.
