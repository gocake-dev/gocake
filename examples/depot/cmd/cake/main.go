// Command cake is the depot's console: `cake migrations migrate`,
// `cake server`, and the other commands listed by `cake help`.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/examples/depot/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(app.New(), "cake").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
