//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const billingPauseUsage = `usage: cxt-admin billing-pause --list
       cxt-admin billing-pause --id ID (--activate | --cancel) [--apply]
Lists the paid plans that a deletion paused and that are not settled yet, or
decides about one in the state "attention": it was restored, but PayPal would
charge before the period paid for ends. --activate lets the payments go on
with the date PayPal gives; --cancel ends them, and the plan stays until the
end of the period paid for. The API's worker tells PayPal within minutes.
Requires CXT_POSTGRES_DSN with the migration credential.`

type billingPauseOptions struct {
	list, activate, cancel, apply bool
	id                            string
}

func parseBillingPauseOptions(args []string) (billingPauseOptions, error) {
	var o billingPauseOptions
	flags := flag.NewFlagSet("billing-pause", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&o.list, "list", false, "list the plans that are not settled")
	flags.StringVar(&o.id, "id", "", "the pause's ID")
	flags.BoolVar(&o.activate, "activate", false, "let the payments go on")
	flags.BoolVar(&o.cancel, "cancel", false, "end the payments")
	flags.BoolVar(&o.apply, "apply", false, "apply after reviewing it")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, flag.ErrHelp
		}
		return o, errors.New("invalid billing-pause arguments\n" + billingPauseUsage)
	}
	if flags.NArg() != 0 || o.list == (o.id != "") || o.list && (o.activate || o.cancel || o.apply) || o.id != "" && o.activate == o.cancel {
		return o, errors.New("billing-pause needs --list, or --id with one of --activate and --cancel\n" + billingPauseUsage)
	}
	return o, nil
}

func runBillingPause(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseBillingPauseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, billingPauseUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for billing-pause; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("billing-pause PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if options.list || !options.apply {
		pauses, err := storage.ListBillingPauses(ctx, "")
		if err != nil {
			return err
		}
		if options.list {
			if pauses == nil {
				pauses = []domain.BillingPause{}
			}
			return encoder.Encode(pauses)
		}
		for _, pause := range pauses {
			if pause.ID == options.id {
				if err := encoder.Encode(pause); err != nil {
					return err
				}
				_, err = fmt.Fprintln(stderr, "nothing was changed; add --apply to decide")
				return err
			}
		}
		return fmt.Errorf("billing-pause: %w", domain.ErrNotFound)
	}
	pause, err := app.DecideBillingPause(ctx, storage, options.id, options.activate, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("billing-pause: nothing was changed: %w", err)
	}
	if err := encoder.Encode(pause); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stderr, "decided; the API's worker tells PayPal within minutes")
	return err
}
