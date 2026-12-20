---
title: "Introduction"
description: "gocake is a web framework for Go that ports CakePHP 5."
---

gocake is a web framework for Go that ports CakePHP 5. Someone who knows
CakePHP will recognise its parts: controllers with actions, tables and
entities with associations and validation, routes, templates with layouts,
a console command runner and migrations. A Go programmer will find ordinary
Go: typed structs instead of arrays, `context.Context` on every request and
query, and errors returned as values.

## What a controller looks like

A controller embeds `controller.BaseController` and has one method per
action. This action from the example blog finds an article by its slug,
together with its tags, and hands it to the template; a missing article
becomes a 404 page:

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

The request's context reaches the query, so a client that goes away cancels
the database work it started.

## The example applications

Two applications in the repository show the framework at work, and their
black-box tests run on SQLite, MySQL and PostgreSQL:

| Application | What it shows |
|---|---|
| `examples/blog` | The CMS tutorial: articles with tags, user registration and login, pagination, JSON output |
| `examples/depot` | An inventory with a JSON API on resource routes, scaffolded HTML pages and console commands; its model uses all four association types |

## The state of the port

gocake publishes tagged releases (see the
[releases page](https://github.com/gocake-dev/gocake/releases)) and is still
before 1.0, so its API can change between minor versions. The request path, the ORM,
validation, routing, views, authentication, migrations, code generation and
scaffolding work end to end in the two applications; other CakePHP packages
are partly ported or still to come. Every part is ported from CakePHP's own
source and checked against CakePHP's own test suite, case by case.

## AI Coding Agents & `llms.txt`

GoCake publishes compiled-sample-backed documentation feeds and an official
agent skill (`skills/gocake/SKILL.md`):

- [`llms.txt`](https://gocake-dev.github.io/gocake/llms.txt): compact index (under 1,500 tokens) pointing to focused topic slices ([`llms-scaffold.txt`](https://gocake-dev.github.io/gocake/llms-scaffold.txt), [`llms-orm.txt`](https://gocake-dev.github.io/gocake/llms-orm.txt), [`llms-auth.txt`](https://gocake-dev.github.io/gocake/llms-auth.txt), [`llms-jobs.txt`](https://gocake-dev.github.io/gocake/llms-jobs.txt), [`llms-realtime.txt`](https://gocake-dev.github.io/gocake/llms-realtime.txt), [`llms-deploy.txt`](https://gocake-dev.github.io/gocake/llms-deploy.txt)) and [`llms-full.txt`](https://gocake-dev.github.io/gocake/llms-full.txt).
- Offline, in a checkout of the framework: `llms.txt` is committed at the repository root, and `hugo -s docs && go run ./scripts/docscheck/main.go llms docs/public` writes every feed to `docs/public/`.
- `skills/gocake/SKILL.md`: concise workflow (`cake inspect --json`, `gocake new`, `cake dev`, `cake deploy check`), anti-reinvention rules, and canonical primitives.
