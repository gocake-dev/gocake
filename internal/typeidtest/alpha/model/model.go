// Package model is one of two test packages of the same name that each
// declare an Item entity: types reflect prints alike ("model.Item") and
// only their package paths tell apart.
package model

import "github.com/gocake-dev/gocake/orm"

// Item is the alpha package's entity.
type Item struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}
