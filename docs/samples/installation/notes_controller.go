package main

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
)

// NotesController shows the notes.
type NotesController struct {
	controller.BaseController
	Notes *NotesTable
}

// Index lists the notes, oldest first, with templates/Notes/index.html.
func (c *NotesController) Index(ctx context.Context) error {
	notes, err := c.Notes.Find().OrderByAsc("Notes.id").All(ctx)
	if err != nil {
		return err
	}
	c.Set("notes", notes)
	return nil
}
