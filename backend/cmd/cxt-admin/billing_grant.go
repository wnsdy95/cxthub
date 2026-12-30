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
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const billingGrantUsage = `usage: cxt-admin billing-grant (--repository OWNER/SLUG | --space SLUG) [--seats N] [--until RFC3339] --actor NAME [--apply]
       cxt-admin billing-grant --enterprise SLUG [--bundles N] [--until RFC3339] --actor NAME [--apply]
       cxt-admin billing-grant (--repository OWNER/SLUG | --space SLUG | --enterprise SLUG) --list
       cxt-admin billing-grant --revoke GRANT_ID --actor NAME [--apply]
Gives a repository Basic, a space (a personal space or an organization) Pro,
or an enterprise Enterprise, without payment (nothing for what a plan above
already covers: a repository of a space on Pro, an organization or its
repository of an enterprise on Enterprise), lists a subject's subscriptions and grants, or
ends a grant. A grant holds at least the seats or bundles the subject's
people need; --seats and --bundles ask for more. A grant is the subject's one
active subscription: a checkout is refused while it lasts, except for a trial,
which its subject's manager started. --list marks a trial with "trial": true,
and --revoke ends one early. Without --apply nothing is changed and the answer
says what would be.
Requires CXT_POSTGRES_DSN; directory: --dir, CXT_MIGRATIONS_DIR,
schemas/db/migrations.`

type billingGrantOptions struct {
	directory  string
	repository string
	space      string
	enterprise string
	tier       string
	seats      int
	bundles    int
	until      string
	actor      string
	revoke     string
	list       bool
	apply      bool
}

func parseBillingGrantOptions(args []string, directory string) (billingGrantOptions, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		directory = "schemas/db/migrations"
	}
	var o billingGrantOptions
	flags := flag.NewFlagSet("billing-grant", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.directory, "dir", directory, "migration bundle directory")
	flags.StringVar(&o.repository, "repository", "", "a repository, as owner/slug")
	flags.StringVar(&o.space, "space", "", "slug of a personal space or an organization")
	flags.StringVar(&o.enterprise, "enterprise", "", "slug of an enterprise account")
	flags.StringVar(&o.tier, "tier", "", "the subject's tier (basic for a repository, pro for a space, enterprise for an enterprise); empty: that one")
	flags.IntVar(&o.seats, "seats", 0, "Basic or Pro seats; 0: what the repository's or space's writers need")
	flags.IntVar(&o.bundles, "bundles", 0, "Enterprise bundles of ten people; 0: what the enterprise's people need")
	flags.StringVar(&o.until, "until", "", "when the grant ends (RFC 3339); empty: no end")
	flags.StringVar(&o.actor, "actor", "", "operator identity recorded on the grant")
	flags.StringVar(&o.revoke, "revoke", "", "grant ID to end now")
	flags.BoolVar(&o.list, "list", false, "list the subject's subscriptions and grants")
	flags.BoolVar(&o.apply, "apply", false, "apply after reviewing what would change")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return billingGrantOptions{}, flag.ErrHelp
		}
		return billingGrantOptions{}, errors.New("invalid billing-grant arguments\n" + billingGrantUsage)
	}
	named := 0
	if o.repository != "" {
		named++
	}
	if o.space != "" {
		named++
	}
	if o.enterprise != "" {
		named++
	}
	switch {
	case flags.NArg() != 0:
		return billingGrantOptions{}, errors.New("unexpected billing-grant arguments\n" + billingGrantUsage)
	case o.revoke != "" && named != 0:
		return billingGrantOptions{}, errors.New("billing-grant --revoke takes the grant ID alone\n" + billingGrantUsage)
	case o.revoke == "" && named != 1:
		return billingGrantOptions{}, errors.New("billing-grant needs one of --repository, --space and --enterprise\n" + billingGrantUsage)
	case o.seats < 0 || o.bundles < 0:
		return billingGrantOptions{}, errors.New("billing-grant --seats and --bundles cannot be negative\n" + billingGrantUsage)
	case o.seats > 0 && o.space == "" && o.repository == "", o.bundles > 0 && o.enterprise == "":
		return billingGrantOptions{}, errors.New("billing-grant gives a repository or a space seats and an enterprise bundles\n" + billingGrantUsage)
	case o.list && (o.apply || o.revoke != ""):
		return billingGrantOptions{}, errors.New("billing-grant --list changes nothing\n" + billingGrantUsage)
	case !o.list && strings.TrimSpace(o.actor) == "":
		return billingGrantOptions{}, errors.New("billing-grant needs --actor\n" + billingGrantUsage)
	}
	return o, nil
}

type billingGrantAnswer struct {
	Applied       bool                         `json:"applied"`
	Subject       *outbound.BillingSubjectInfo `json:"subject,omitempty"`
	Grant         *billingGrantRow             `json:"grant,omitempty"`
	Subscriptions []billingGrantRow            `json:"subscriptions,omitempty"`
}

// billingGrantRow tells a trial from what the operator gave: both have the
// provider "operator", and a subscription's JSON leaves its plan out.
type billingGrantRow struct {
	domain.BillingSubscription
	Trial bool `json:"trial,omitempty"`
}

func billingGrantRows(subs ...domain.BillingSubscription) []billingGrantRow {
	rows := make([]billingGrantRow, len(subs))
	for i, sub := range subs {
		rows[i] = billingGrantRow{BillingSubscription: sub, Trial: sub.IsPlanTrial()}
	}
	return rows
}

func runBillingGrant(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o, err := parseBillingGrantOptions(args, os.Getenv("CXT_MIGRATIONS_DIR"))
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, billingGrantUsage)
		return err
	}
	if err != nil {
		return err
	}
	var until *time.Time
	if o.until != "" {
		at, err := time.Parse(time.RFC3339, o.until)
		if err != nil {
			return errors.New("billing-grant --until must be an RFC 3339 time")
		}
		at = at.UTC()
		until = &at
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for billing-grant; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("billing-grant PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if err := storage.VerifyMigrations(ctx, o.directory); err != nil {
		return fmt.Errorf("billing-grant needs the database of this release; run cxt-admin migrate first: %w", err)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	now := time.Now().UTC()
	if o.revoke != "" {
		grant, err := storage.GetBillingSubscription(ctx, domain.BillingProviderOperator, o.revoke)
		if err != nil {
			return fmt.Errorf("billing-grant: no grant %s: %w", o.revoke, err)
		}
		// A contract is ended with billing-contract --end, which records who
		// ended it; the dry run refuses what --apply refuses.
		if _, err := storage.GetBillingContract(ctx, o.revoke); err == nil {
			return fmt.Errorf("billing-grant: %s is a contract; end it with cxt-admin billing-contract --end %s; nothing was changed", o.revoke, o.revoke)
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if o.apply {
			if grant, err = app.RevokeBillingGrant(ctx, storage, o.revoke, now); err != nil {
				return fmt.Errorf("billing-grant: nothing was changed: %w", err)
			}
		}
		if err := encoder.Encode(billingGrantAnswer{Applied: o.apply, Grant: &billingGrantRows(grant)[0]}); err != nil {
			return err
		}
		return billingGrantNote(stderr, o.apply, "ended")
	}
	kind, slug, quantity := domain.BillingSubjectNamespace, o.space, o.seats
	if o.enterprise != "" {
		kind, slug, quantity = domain.BillingSubjectEnterprise, o.enterprise, o.bundles
	}
	if o.repository != "" {
		kind, slug = domain.BillingSubjectRepository, o.repository
	}
	info, err := storage.BillingFindSubject(ctx, kind, strings.TrimSpace(slug))
	if err != nil {
		return fmt.Errorf("billing-grant: no %s %q: %w", kind, slug, err)
	}
	subs, err := storage.ListBillingSubscriptions(ctx, info.Subject)
	if err != nil {
		return err
	}
	if o.list {
		return encoder.Encode(billingGrantAnswer{Subject: &info, Subscriptions: billingGrantRows(subs...)})
	}
	// The dry run refuses what the grant would refuse.
	tier, ok := domain.BillingKindTier(info.Kind)
	switch {
	case !ok:
		return fmt.Errorf("billing-grant: %s is given no plan; nothing was changed", info.Slug)
	case o.tier != "" && domain.BillingTier(o.tier) != tier:
		return fmt.Errorf("billing-grant: %s is given %s, not %s; nothing was changed", info.Slug, tier, o.tier)
	}
	grant := app.BillingGrant{Subject: info.Subject, Tier: tier, Quantity: quantity, Until: until, Actor: o.actor}
	answer := billingGrantAnswer{Applied: o.apply, Subject: &info, Subscriptions: billingGrantRows(subs...)}
	if o.apply {
		saved, err := app.GrantBilling(ctx, storage, grant, now)
		if err != nil {
			return fmt.Errorf("billing-grant: nothing was changed: %w", err)
		}
		answer.Grant = &billingGrantRows(saved)[0]
	}
	if err := encoder.Encode(answer); err != nil {
		return err
	}
	return billingGrantNote(stderr, o.apply, "granted")
}

func billingGrantNote(stderr io.Writer, applied bool, done string) error {
	if !applied {
		_, err := fmt.Fprintln(stderr, "nothing was changed; run it again with --apply")
		return err
	}
	_, err := fmt.Fprintln(stderr, done)
	return err
}
