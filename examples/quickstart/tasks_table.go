package main

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Task is a row of the tasks table.
type Task struct {
	orm.Entity
	ID       int
	Title    string
	Done     bool
	Created  time.Time
	Modified time.Time
}

// Accessible lets a form set the title and nothing else: the key, the
// done flag and the times are the application's to set.
func (Task) Accessible() map[string]bool {
	return map[string]bool{"title": true}
}

// TasksTable is the gateway to the tasks table.
type TasksTable struct {
	*orm.Table[Task]
}

// NewTasksTable returns the tasks table on the default connection. A task
// needs a title of at most 100 characters, and the Timestamp behavior
// keeps its created and modified times.
func NewTasksTable() *TasksTable {
	t := &TasksTable{Table: orm.NewTable[Task](orm.TableConfig{Alias: "Tasks"})}
	t.SetValidator(orm.DefaultValidator, validation.NewValidator().
		RequirePresence("title", validation.On(validation.OnCreate)).
		NotEmptyString("title", validation.Message("Give the task a title.")).
		MaxLength("title", 100))
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}
