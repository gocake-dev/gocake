package model

import "github.com/gocake-dev/gocake/orm"

// TagsTable is the gateway to the tags table.
type TagsTable struct {
	*orm.Table[Tag]
}

// NewTagsTable returns the tags table on the default connection; tags
// keep their created and modified times.
func NewTagsTable() *TagsTable {
	t := &TagsTable{Table: orm.NewTable[Tag](orm.TableConfig{Alias: "Tags"})}
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}
