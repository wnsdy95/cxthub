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

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const accountUsage = `usage: cxt-admin account (--id ID | --username NAME)
       cxt-admin account --id ID --confirm NAME [--answered YYYY-MM-DD] [--meeting YYYY-MM-DD] --sign-in-deleted YYYY-MM-DDTHH:MM:SSZ --apply
       cxt-admin account --id ID --confirm NAME --done-on YYYY-MM-DD --apply
Shows what the deletion of an account does and what refuses it, or deletes it.
NAME is its handle. --answered is the day the person answered the message sent
to the account's e-mail address, and --meeting the day of an online meeting;
one of them is needed, and the meeting when the report says "meeting_needed".
--sign-in-deleted is when the account was deleted in Firebase, at least two
hours ago. It cancels what the person pays for at PayPal, deletes the personal
repositories for good and empties the account. It cannot be undone; after a
failure the same command goes on. The last lines say
whether everything is ready; delete the account in Firebase only after "ready".
--done-on repeats a deletion that was done on that day, and is only for a
database restored from an older backup. Requires CXT_POSTGRES_DSN with the
migration credential. Cancel the person's subscriptions in PayPal's dashboard
first, or give the PAYPAL_ variables of the API.`

type accountOptions struct {
	username string
	apply    bool
	request  app.AccountRemovalRequest
}

func parseAccountOptions(args []string) (accountOptions, error) {
	var o accountOptions
	var signIn string
	flags := flag.NewFlagSet("account", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.request.UserID, "id", "", "the account's ID")
	flags.StringVar(&o.username, "username", "", "the account's handle")
	flags.StringVar(&o.request.Confirm, "confirm", "", "the account's handle")
	flags.StringVar(&o.request.Answered, "answered", "", "the date of the answer from the account's address")
	flags.StringVar(&o.request.Meeting, "meeting", "", "the date of the online meeting")
	flags.StringVar(&signIn, "sign-in-deleted", "", "when it was deleted in Firebase")
	flags.StringVar(&o.request.DoneOn, "done-on", "", "the day it was deleted before a backup was restored")
	flags.BoolVar(&o.apply, "apply", false, "apply after reviewing what it deletes")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, flag.ErrHelp
		}
		return o, errors.New("invalid account arguments\n" + accountUsage)
	}
	if signIn != "" {
		at, err := time.Parse(time.RFC3339, signIn)
		if err != nil {
			return o, errors.New("--sign-in-deleted is a time with its zone, as 2026-12-31T09:00:00Z\n" + accountUsage)
		}
		o.request.SignInDeletedAt = at
	}
	r := o.request
	proven := r.Answered != "" || r.Meeting != ""
	first := proven && signIn != "" && r.DoneOn == ""
	again := r.DoneOn != "" && !proven && signIn == ""
	switch {
	case flags.NArg() != 0,
		(r.UserID == "") == (o.username == ""),
		o.apply && (r.UserID == "" || r.Confirm == "" || !first && !again),
		!o.apply && (r.Confirm != "" || proven || signIn != "" || r.DoneOn != ""):
		return o, errors.New("account needs --id or --username, or --id with --confirm, --answered or --meeting, --sign-in-deleted and --apply\n" + accountUsage)
	}
	return o, nil
}

// accountReport is what the operator sees: counts, and the names of spaces.
// The address and the name of the person are not the operator's to read.
type accountReport struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	app.AccountRemovalPlan
}

func runAccount(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseAccountOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, accountUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for account; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("account PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	service := app.NewIdentityService(nil, storage)
	var billing app.AccountRemovalBilling
	environment := strings.TrimSpace(os.Getenv("PAYPAL_ENV"))
	if environment != "" {
		client, err := paypal.New(paypal.Config{Environment: paypal.Environment(environment), ClientID: os.Getenv("PAYPAL_CLIENT_ID"),
			ClientSecret: os.Getenv("PAYPAL_CLIENT_SECRET"), WebhookID: os.Getenv("PAYPAL_WEBHOOK_ID")})
		if err != nil {
			return err
		}
		billing = app.ProviderDeletionBilling{Provider: client}
	}
	id := options.request.UserID
	if id == "" {
		user, err := storage.GetUserByUsername(ctx, options.username)
		if err != nil {
			return fmt.Errorf("account: nothing was changed: %w", err)
		}
		id = user.ID
	}
	plan, err := service.PlanAccountRemoval(ctx, id)
	if err != nil {
		return fmt.Errorf("account: nothing was changed: %w", err)
	}
	report := accountReport{ID: id, Username: plan.User.Username, AccountRemovalPlan: plan}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	// Printed first: what --apply does cannot be undone.
	if err := encoder.Encode(report); err != nil {
		return err
	}
	ready := "ready"
	if plan.MeetingNeeded {
		ready = "ready after an online meeting: an organization or enterprise deleted less than three months ago ends with the account"
	}
	if open := plan.NotReady(environment != ""); len(open) > 0 {
		ready = "not ready: " + strings.Join(open, "; ")
	}
	if _, err := fmt.Fprintln(stderr, ready); err != nil {
		return err
	}
	if !options.apply {
		_, err = fmt.Fprintln(stderr, "nothing was changed; this is what --apply does")
		return err
	}
	if options.request.DoneOn != "" {
		if _, err := fmt.Fprintln(stderr, "WARNING: --done-on asks for no proof. It is only for a database restored from a backup, and an account in the list of finished deletions."); err != nil {
			return err
		}
	}
	handle, err := service.RemoveAccount(ctx, options.request, billing, environment)
	if err != nil {
		return fmt.Errorf("account: not finished, and the same command goes on (a refusal at the start changed nothing): %w", err)
	}
	line := id + ", deleted " + time.Now().UTC().Format(time.DateOnly)
	if options.request.Answered != "" {
		line += ", answered " + options.request.Answered
	}
	if options.request.Meeting != "" {
		line += ", meeting " + options.request.Meeting
	}
	_, err = fmt.Fprintf(stderr, "the account is empty and shown as %q (%s); the API's worker deletes the content of its repositories within minutes.\nWrite down outside the database: %s\n",
		domain.DeletedAccountName, handle, line)
	return err
}
