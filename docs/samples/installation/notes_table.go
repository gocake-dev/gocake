package main

import "github.com/gocake-dev/gocake/orm"

// Note is a row of the notes table.
type Note struct {
	orm.Entity
	ID   int
	Body string
}

// NotesTable is the gateway to the notes table.
type NotesTable struct {
	*orm.Table[Note]
}

// NewNotesTable returns the notes table on the default connection.
func NewNotesTable() *NotesTable {
	return &NotesTable{Table: orm.NewTable[Note](orm.TableConfig{Alias: "Notes"})}
}
