// Package command holds gocake's own console commands, the port of
// CakePHP's Cake\Command package. An application adds the ones it wants to
// its command collection:
//
//	func (app *App) Console(commands *console.CommandCollection) *console.CommandCollection {
//		return commands.Add("version", &command.VersionCommand{})
//	}
package command

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
)

// version is the gocake version the command prints; a variable so that tests
// can choose it.
var version = core.Version

// VersionCommand prints the gocake version (`cake version`, `cake
// --version`); with --verbose also the release page and the Go version. It
// ports CakePHP's VersionCommand.
type VersionCommand struct{ console.BaseCommand }

// Description describes the command in the help listing.
func (c *VersionCommand) Description() string { return "Show the gocake version." }

// Execute prints the version.
func (c *VersionCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	v := version()
	io.Out(v)
	if verbose, _ := args.BooleanOption("verbose"); verbose {
		io.Out()
		// A release page exists for releases and release candidates, not
		// for development versions or an unknown one.
		if v != core.UnknownVersion && !strings.Contains(v, "-dev") {
			io.Out(fmt.Sprintf("<info>Release:</info> https://%s/releases/tag/%s", core.ModulePath, v))
		}
		io.Out(fmt.Sprintf("<info>Go:</info> %s (%s/%s)", runtime.Version(), runtime.GOOS, runtime.GOARCH))
	}
	return console.CodeSuccess, nil
}
