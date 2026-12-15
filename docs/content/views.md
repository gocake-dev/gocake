---
title: "Views, Templates, Cells & Helpers"
linkTitle: "Views"
group: "The Basics"
weight: 18
description: "Rendering HTML, JSON, and XML views with layouts, elements, blocks, themes, cells, widgets, and built-in view helpers."
---

The package `github.com/gocake-dev/gocake/view` ports CakePHP 5's
`Cake\View` (`Templates`, `View`, `Builder`, `Cell`, `JsonView`, `XmlView`,
`StringTemplate`, widgets, and built-in helpers: `HtmlHelper`, `UrlHelper`,
`FormHelper`, `FlashHelper`, `PaginatorHelper`, `NumberHelper`, `TextHelper`,
`TimeHelper`, and `BreadcrumbsHelper`).

| CakePHP | gocake |
|---|---|
| `ViewBuilder` / `View` | `view.NewBuilder()` / `b.Build(templates, req)` |
| `$this->fetch('content')` | `{{fetch "content"}}` |
| `$this->element('badge', [...])` | `{{element "badge" "label" "New"}}` |
| `$this->cell('Inbox::display')` | `{{cell "Inbox::display"}}` |
| `$this->Form->control(...)` | `{{(form).Control ...}}` |
| `$this->Html->link(...)` | `{{(htmlHelper).Link ...}}` |
| `JsonView` / `XmlView` | `view.NewJsonView(...)` / `view.NewXmlView(...)` |

## Rendering templates with layouts and elements

Load templates from any `io/fs.FS` (embedded or on disk) via
`view.NewTemplates`, configure the template, layout, theme, and variables with
`view.NewBuilder()`, and call `Render(ctx)`:

```go
// RenderArticle renders Articles/view.html inside layout/default.html with title and body vars.
func RenderArticle(ctx context.Context, fsys fs.FS, title, body string) (string, error) {
	templates := view.NewTemplates(fsys, false)
	v := view.NewBuilder().
		SetTemplate("view").
		SetTemplatePath("Articles").
		SetLayout("default").
		SetVar("title", title).
		SetVar("body", body).
		Build(templates, nil)
	return v.Render(ctx)
}
```

See [The user interface](/front-end/) for layout assets (`view.AssetURL` and
`{{asset "..."}}`), Bootstrap styling, and confirmation buttons.

## Plugin templates and named UI slots

Plugins can ship embedded templates by implementing `view.TemplatesPlugin`
(`Templates() fs.FS`), plus optional `view.CellsPlugin` (`Cells(*view.Templates)`)
and `view.SlotsPlugin` (`Slots(*view.Templates)`). Call
`view.PluginTemplates(plugins, templates)` at startup to wire every plugin whose
`core.HookTemplates` hook is enabled; application overrides under
`templates/plugin/<PluginName>/...` always take precedence over plugin templates.

To extend layouts, toolbars, and detail sidebars without forking templates,
register contributions on `*view.Templates` with `RegisterSlot(slotName,
view.SlotContribution{Priority, Cell, Action, Render})`. Lower priorities render
first (ties broken by registration order). Templates render registered fragments
via `{{slot "name" arg1 arg2}}` (a no-op when empty) and guard optional wrapper
markup with `{{hasSlot "name"}}`.
