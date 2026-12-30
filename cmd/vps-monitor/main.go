package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"vps-monitor/internal/app"
)

func main() {
	if len(os.Args) == 1 || (len(os.Args) == 2 && os.Args[1] == "version") {
		fmt.Println("VPS Monitor v0.1.0-dev")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := app.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
