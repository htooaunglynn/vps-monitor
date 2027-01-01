package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"vps-monitor/internal/app"
)

var version = "dev"

func main() {
	if len(os.Args) == 1 || len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("VPS Monitor", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := app.Run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
