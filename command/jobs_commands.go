package command

import (
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
)

// AddJobsCommands registers `jobs work`, `jobs status`, and `jobs retry-dead`
// on c via jobs.AddCommands and returns c for fluent chaining.
func AddJobsCommands(
	c *console.CommandCollection,
	conn *database.Connection,
	reg *jobs.Registry,
	sched ...*jobs.Scheduler,
) *console.CommandCollection {
	return jobs.AddCommands(c, conn, reg, sched...)
}
