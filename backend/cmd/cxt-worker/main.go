package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
	"github.com/wnsdy95/cxthub/backend/internal/telemetry"
	"github.com/wnsdy95/cxthub/backend/internal/workerserver"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// run starts error tracking once the environment file is read; all three calls do nothing unless
	// SENTRY_DSN is set.
	defer telemetry.Guard()
	err := run(ctx, os.Args[1:])
	telemetry.CaptureException(err)
	telemetry.Flush()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cxt-worker:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] != "run" {
		return fmt.Errorf("%w: usage: cxt-worker run", domain.ErrValidation)
	}
	if err := serverruntime.LoadEnv(); err != nil {
		return err
	}
	telemetry.Init("cxt-worker")
	worker, err := workerserver.OpenWorker(ctx)
	if err != nil {
		return err
	}
	runErr := worker.Run(ctx)
	return errors.Join(runErr, worker.Close())
}
