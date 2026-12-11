package ormtest

import (
	"github.com/gocake-dev/gocake/orm"
)

// SiteAuthor is a row of the site_authors fixture.
type SiteAuthor struct {
	orm.Entity
	ID     int
	Name   string
	SiteID int
}
