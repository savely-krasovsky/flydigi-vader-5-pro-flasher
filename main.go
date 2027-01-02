// Command flydigi-vader-5-pro-flasher inspects and updates the chips of a Vader 5 Pro F5.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/cli"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

func main() {
	// An interrupted command gets the chance to leave the device in a state
	// it can name.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	err := cli.Run(ctx, os.Args, cli.Build{Version: toolVersion(), SIComponents: embeddedSIComponents})

	stop()

	if err != nil {
		out.Fail(err)
		os.Exit(1)
	}
}
