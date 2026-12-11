package command

import (
	"context"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/orm"
)

// Command is the base struct for full-stack console commands, porting
// CakePHP's Cake\Command\Command. It embeds console.BaseCommand and
// orm.LocatorAware so commands can fetch ORM tables via TableLocator and
// FetchTable.
type Command struct {
	console.BaseCommand
	orm.LocatorAware
}

// Execute is a no-op default returning CodeSuccess.
func (c *Command) Execute(_ context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}
