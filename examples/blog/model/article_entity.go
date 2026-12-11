// Package model holds the blog's tables and entities: <name>_table.go
// and <name>_entity.go, as CakePHP keeps them in Model/Table and
// Model/Entity.
package model

import (
	"strings"
	"time"

	"github.com/gocake-dev/gocake/orm"
)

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

// JoinedTags returns the titles of the article's tags joined by a comma
// and a space, the value of the form's tag_string field.
func (a *Article) JoinedTags() string {
	titles := make([]string, len(a.Tags))
	for i, tag := range a.Tags {
		titles[i] = tag.Title
	}
	return strings.Join(titles, ", ")
}

// Accessible opens the title, body, published flag and tag string to
// form data. The
// slug comes from the title, the author from the login, and the key and
// timestamps from the table, so a form cannot set any of them.
func (Article) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true, "published": true, "tag_string": true}
}
