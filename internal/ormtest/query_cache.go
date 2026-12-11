package ormtest

import (
	"github.com/gocake-dev/gocake/orm"
)

// FcLink is a row of articles_tags with a field only its formatter fills.
type FcLink struct {
	orm.Entity
	ArticleID  int
	TagID      int
	BeforeFind bool `orm:"before_find,virtual"`
}

// FcTag is a tag carrying the junction row that links it.
type FcTag struct {
	orm.Entity
	ID       int
	Name     string
	JoinData *FcLink `orm:"_joinData"`
}

// FcArticle is an article with its tags.
type FcArticle struct {
	orm.Entity
	ID    int
	Title string
	Tags  []FcTag
}
