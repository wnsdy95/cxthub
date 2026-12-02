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

const billingGrantUsage = `usage: cxt-admin billing-grant (--repository OWNER/SLUG | --space SLUG | --enterprise SLUG) [--bundles N] [--until RFC3339] --actor NAME [--apply]
       cxt-admin billing-grant (--repository OWNER/SLUG | --space SLUG | --enterprise SLUG) --list
       cxt-admin billing-grant --revoke GRANT_ID --actor NAME [--apply]
Gives a repository Basic, an organization Pro, or an enterprise Enterprise,
without payment (a personal space is given nothing, and neither is what a
plan already covers from above), lists a subject's subscriptions and
grants, or ends a grant. A
grant is the subject's one active subscription: a checkout is refused while
it lasts. Without --apply nothing is changed and the answer says what would be.
Requires CXT_POSTGRES_DSN; directory: --dir, CXT_MIGRATIONS_DIR,
schemas/db/migrations.`

type billingGrantOptions struct {
	directory  string
	repository string
	space      string
	enterprise string
	tier       string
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
	flags.StringVar(&o.space, "space", "", "slug of an organization (or, with --list, of any space)")
	flags.StringVar(&o.enterprise, "enterprise", "", "slug of an enterprise account")
	flags.StringVar(&o.tier, "tier", "", "the space's tier (pro for an organization, enterprise for an enterprise); empty: that one")
	flags.IntVar(&o.bundles, "bundles", 1, "Enterprise bundles (1 TiB each)")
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
	Grant         *domain.BillingSubscription  `json:"grant,omitempty"`
	Subscriptions []domain.BillingSubscription `json:"subscriptions,omitempty"`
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
		if o.apply {
			if grant, err = app.RevokeBillingGrant(ctx, storage, o.revoke, now); err != nil {
				return fmt.Errorf("billing-grant: nothing was changed: %w", err)
			}
		}
		if err := encoder.Encode(billingGrantAnswer{Applied: o.apply, Grant: &grant}); err != nil {
			return err
		}
		return billingGrantNote(stderr, o.apply, "ended")
	}
	kind, slug := domain.BillingSubjectNamespace, o.space
	if o.enterprise != "" {
		kind, slug = domain.BillingSubjectEnterprise, o.enterprise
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
		return encoder.Encode(billingGrantAnswer{Subject: &info, Subscriptions: subs})
	}
	// The dry run refuses what the grant would refuse: a grant follows the
	// billing units.
	tier, unit := domain.BillingUnitTier(info.Kind)
	switch {
	case !unit:
		return fmt.Errorf("billing-grant: %s is a personal space; nothing was changed: Basic is for one of its repositories, Pro for an organization", info.Slug)
	case o.tier != "" && domain.BillingTier(o.tier) != tier:
		return fmt.Errorf("billing-grant: an %s is given %s, not %s; nothing was changed", info.Kind, tier, o.tier)
	}
	grant := app.BillingGrant{Subject: info.Subject, Tier: tier, Bundles: o.bundles, Until: until, Actor: o.actor}
	answer := billingGrantAnswer{Applied: o.apply, Subject: &info, Subscriptions: subs}
	if o.apply {
		saved, err := app.GrantBilling(ctx, storage, grant, now)
		if err != nil {
			return fmt.Errorf("billing-grant: nothing was changed: %w", err)
		}
		answer.Grant = &saved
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
