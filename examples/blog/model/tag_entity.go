package model

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// Tag is a row of the tags table. Articles and tags are linked through
// the articles_tags table.
type Tag struct {
	orm.Entity
	ID       int       `json:"id"`
	Title    string    `json:"title"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
}
