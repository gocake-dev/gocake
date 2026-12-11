package main

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
)

// TasksController lists, adds and completes tasks.
type TasksController struct {
	controller.BaseController
	Tasks *TasksTable
}

// Index lists the open tasks first, then the done ones, each group oldest
// first, with templates/Tasks/index.html.
func (c *TasksController) Index(ctx context.Context) error {
	tasks, err := c.Tasks.Find().
		OrderByAsc("Tasks.done").
		OrderByAsc("Tasks.id").
		All(ctx)
	if err != nil {
		return err
	}
	c.Set("tasks", tasks)
	return nil
}

// Add shows the form for a new task and, on POST, saves it and goes back
// to the list. A task that does not validate shows the form again with
// the errors next to its fields.
func (c *TasksController) Add(ctx context.Context) error {
	task := &Task{}
	if c.Request().IsMethod("post") {
		if err := c.Tasks.PatchEntity(ctx, task, c.Request().ParsedBody()); err != nil {
			return err
		}
		saved, err := c.Tasks.Save(ctx, task)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("The task has been added.")
			return c.Redirect("/")
		}
		c.Flash().Error("The task could not be added.")
	}
	c.Set("task", task)
	return nil
}

// Complete marks the task with the id done and goes back to the list. It
// answers 405 to anything but POST, so following a link cannot change a
// task, and 404 when there is no such task.
func (c *TasksController) Complete(ctx context.Context, id int) error {
	if err := c.Request().AllowMethod("post"); err != nil {
		return err
	}
	task, err := c.Tasks.Get(ctx, id)
	if err != nil {
		return err
	}
	task.Done = true
	task.SetDirty("done", true)
	if _, err := c.Tasks.Save(ctx, task); err != nil {
		return err
	}
	c.Flash().Success("Well done: " + task.Title)
	return c.Redirect("/")
}
