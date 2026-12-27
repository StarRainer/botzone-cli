package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/StarRainer/botzone-cli/internal/cli"
)

// main cancels the command on a termination signal and exits with its status.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	status := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}
