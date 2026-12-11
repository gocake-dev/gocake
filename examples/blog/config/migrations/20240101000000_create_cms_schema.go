package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateCmsSchema creates the tables of the CMS tutorial: users, articles,
// tags and the articles_tags join table.
type CreateCmsSchema struct{ migration.BaseMigration }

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
