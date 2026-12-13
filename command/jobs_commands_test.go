package command_test

import (
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/jobs"
)

func TestAddJobsCommands(t *testing.T) {
	c := console.NewCommandCollection()
	reg := jobs.NewRegistry()
	got := command.AddJobsCommands(c, nil, reg)
	if got != c {
		t.Fatal("AddJobsCommands did not return collection")
	}
	for _, name := range []string{"jobs work", "jobs status", "jobs retry-dead"} {
		if !c.Has(name) {
			t.Errorf("AddJobsCommands missing command %q", name)
		}
	}
}
