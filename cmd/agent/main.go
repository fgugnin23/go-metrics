package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/fgugnin23/go-metrics/internal/agent"
	config "github.com/fgugnin23/go-metrics/internal/config/agent"
)

func main() {
	cfg, err := config.Parse(os.Args[1:], os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	agent.RunWithConfig(ctx, agent.ArgsCollectorConfig(cfg), agent.ArgsSenderConfig(cfg))
}
