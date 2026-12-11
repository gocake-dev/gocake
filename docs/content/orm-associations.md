---
title: "Associations"
linkTitle: "Associations"
group: "ORM"
weight: 30
description: "Wiring BelongsTo, HasOne, HasMany, and BelongsToMany associations, eager loading, dependent deletes, and linking records."
---

The package `github.com/gocake-dev/gocake/orm` supports all four CakePHP 5
association kinds with compile-time source and target entity types:

| CakePHP | gocake |
|---|---|
| `$this->belongsTo('Authors', [...])` | `orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{...})` |
| `$this->hasOne('Profiles', [...])` | `orm.AddHasOne(users, "Profiles", profiles, orm.HasOneConfig{...})` |
| `$this->hasMany('Articles', [...])` | `orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{...})` |
| `$this->belongsToMany('Tags', [...])` | `orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{...})` |
| `$table->Tags->link($article, [$tag])` | `assoc.Link(ctx, article, []Tag{*tag})` |

## Declaring associations

Attach associations when constructing tables. Single and composite keys are
both supported via `ForeignKey` / `BindingKey` (and `ForeignKeys` /
`TargetForeignKeys` on `BelongsToManyConfig`):

```go
	orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{
		ForeignKey: []string{"author_id"},
		Property:   "articles",
		Dependent:  true,
	})
	orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{
		ForeignKey: []string{"author_id"},
		Property:   "author",
	})
	orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
		JoinTable:        "articles_tags",
		ForeignKey:       "article_id",
		TargetForeignKey: "tag_id",
		Property:         "tags",
	})
```

## Linking and unlinking BelongsToMany records

Look up a typed association with `GetAssociation` to call `Link`, `Unlink`, or
`ReplaceLinks` directly on a `BelongsToMany` association:

```go
// LinkTag attaches an existing tag to an article via BelongsToMany.Link.
func LinkTag(ctx context.Context, articles *orm.Table[Article], article *Article, tag *Tag) error {
	raw, err := articles.GetAssociation("Tags")
	if err != nil {
		return err
	}
	assoc, ok := raw.(*orm.BelongsToMany[Article, Tag])
	if !ok {
		return nil
	}
	_, err = assoc.Link(ctx, article, []Tag{*tag})
	return err
}
```
