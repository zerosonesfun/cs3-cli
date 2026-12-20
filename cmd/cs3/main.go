package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/zerosonesfun/cs3-cli/internal/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	root := app.NewRoot()
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "cs3: %v\n", err)
		os.Exit(1)
	}
}
