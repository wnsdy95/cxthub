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
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const billingContractUsage = `usage: cxt-admin billing-contract --enterprise SLUG --reference REF --until RFC3339 [--bundles N] [--storage-gib N] --actor NAME [--apply]
       cxt-admin billing-contract --enterprise SLUG --list
       cxt-admin billing-contract --renew CONTRACT_ID [--until RFC3339] [--bundles N] [--reference REF] [--storage-gib N] --actor NAME [--apply]
       cxt-admin billing-contract --invoice CONTRACT_ID --reference REF --amount USD --issued RFC3339 --actor NAME [--apply]
       cxt-admin billing-contract --paid INVOICE_ID [--at RFC3339] --actor NAME [--apply]
Records a custom contract: an enterprise's Enterprise plan paid by invoice for
an annual term, at least 5 bundles (50 people) and what its people need, and
ending at --until (within three years). The contract is the enterprise's one
active subscription: a checkout is refused while it lasts, and a subscription
in place refuses it. --renew moves the end of the term later and may change
the bundles, the reference or the agreed storage (--storage-gib 0 clears it).
--invoice records an invoice sent by hand, due 30 days after --issued; an
invoice unpaid 30 days past its due date freezes the enterprise's settings
until --paid records its payment (at --at, default now). Enterprise has no
storage limit: --storage-gib only moves the operator's storage alert. End a
contract with cxt-admin billing-grant --revoke CONTRACT_ID. Without --apply
nothing is changed and the answer says what would be.
Requires CXT_POSTGRES_DSN; directory: --dir, CXT_MIGRATIONS_DIR,
schemas/db/migrations.`

type billingContractOptions struct {
	directory  string
	enterprise string
	reference  string
	until      string
	bundles    int
	storageGiB int
	actor      string
	renew      string
	invoice    string
	amount     string
	issued     string
	paid       string
	at         string
	list       bool
	apply      bool
	// storageSet says whether --storage-gib was given, so that a renewal
	// tells keeping the agreed storage from clearing it.
	storageSet bool
}

func parseBillingContractOptions(args []string, directory string) (billingContractOptions, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		directory = "schemas/db/migrations"
	}
	var o billingContractOptions
	flags := flag.NewFlagSet("billing-contract", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.directory, "dir", directory, "migration bundle directory")
	flags.StringVar(&o.enterprise, "enterprise", "", "slug of the enterprise account")
	flags.StringVar(&o.reference, "reference", "", "the contract's or the invoice's number")
	flags.StringVar(&o.until, "until", "", "the end of the contract's term (RFC 3339)")
	flags.IntVar(&o.bundles, "bundles", 0, "bundles of ten people; 0: at least 5 and what the enterprise's people need (a renewal: keep them)")
	flags.IntVar(&o.storageGiB, "storage-gib", 0, "storage agreed, in GiB; it moves the operator's alert (a renewal: 0 clears it)")
	flags.StringVar(&o.actor, "actor", "", "operator identity recorded")
	flags.StringVar(&o.renew, "renew", "", "contract ID to renew")
	flags.StringVar(&o.invoice, "invoice", "", "contract ID to record an invoice for")
	flags.StringVar(&o.amount, "amount", "", "the invoice's amount in US dollars, such as 11400 or 11400.00")
	flags.StringVar(&o.issued, "issued", "", "when the invoice was issued (RFC 3339)")
	flags.StringVar(&o.paid, "paid", "", "invoice ID to record as paid")
	flags.StringVar(&o.at, "at", "", "when the invoice was paid (RFC 3339); empty: now")
	flags.BoolVar(&o.list, "list", false, "list the enterprise's subscriptions and contracts")
	flags.BoolVar(&o.apply, "apply", false, "apply after reviewing what would change")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return billingContractOptions{}, flag.ErrHelp
		}
		return billingContractOptions{}, errors.New("invalid billing-contract arguments\n" + billingContractUsage)
	}
	flags.Visit(func(f *flag.Flag) { o.storageSet = o.storageSet || f.Name == "storage-gib" })
	modes := 0
	for _, named := range []bool{o.enterprise != "" && !o.list, o.list, o.renew != "", o.invoice != "", o.paid != ""} {
		if named {
			modes++
		}
	}
	fail := func(why string) (billingContractOptions, error) {
		return billingContractOptions{}, errors.New("billing-contract " + why + "\n" + billingContractUsage)
	}
	switch {
	case flags.NArg() != 0:
		return fail("takes no other arguments")
	case modes != 1:
		return fail("needs one of --enterprise, --renew, --invoice and --paid")
	case o.bundles < 0 || o.storageGiB < 0:
		return fail("--bundles and --storage-gib cannot be negative")
	case o.list && (o.enterprise == "" || o.apply || o.reference != "" || o.until != "" || o.bundles != 0 || o.storageSet):
		return fail("--list takes --enterprise alone and changes nothing")
	case !o.list && strings.TrimSpace(o.actor) == "":
		return fail("needs --actor")
	case o.enterprise != "" && !o.list && (o.reference == "" || o.until == ""):
		return fail("--enterprise needs --reference and --until")
	case o.renew != "" && o.until == "" && o.bundles == 0 && o.reference == "" && !o.storageSet:
		return fail("--renew changes the term, the bundles, the reference or the agreed storage")
	case o.invoice != "" && (o.reference == "" || o.amount == "" || o.issued == ""):
		return fail("--invoice needs --reference, --amount and --issued")
	case o.invoice != "" && (o.until != "" || o.bundles != 0 || o.storageSet):
		return fail("--invoice takes no term, bundles or storage")
	case o.paid != "" && (o.reference != "" || o.until != "" || o.bundles != 0 || o.storageSet || o.amount != "" || o.issued != ""):
		return fail("--paid takes the invoice ID and --at alone")
	case o.at != "" && o.paid == "":
		return fail("--at goes with --paid")
	case (o.amount != "" || o.issued != "") && o.invoice == "":
		return fail("--amount and --issued go with --invoice")
	}
	return o, nil
}

var usdAmount = regexp.MustCompile(`^([1-9][0-9]{0,9})(?:\.([0-9]{2}))?$`)

// parseUSDCents reads a whole-dollar or two-decimal amount, such as 11400 or
// 11400.00, without floating point.
func parseUSDCents(amount string) (int64, error) {
	m := usdAmount.FindStringSubmatch(amount)
	if m == nil {
		return 0, errors.New("billing-contract --amount is US dollars, such as 11400 or 11400.00")
	}
	dollars, _ := strconv.ParseInt(m[1], 10, 64)
	cents := int64(0)
	if m[2] != "" {
		cents, _ = strconv.ParseInt(m[2], 10, 64)
	}
	return dollars*100 + cents, nil
}

func parseContractTime(name, value string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("billing-contract --%s must be an RFC 3339 time", name)
	}
	return at.UTC(), nil
}

type billingContractAnswer struct {
	Applied       bool                         `json:"applied"`
	Subject       *outbound.BillingSubjectInfo `json:"subject,omitempty"`
	People        *int                         `json:"people,omitempty"`
	Subscription  *domain.BillingSubscription  `json:"subscription,omitempty"`
	Contract      *domain.BillingContract      `json:"contract,omitempty"`
	Invoice       *domain.BillingInvoice       `json:"invoice,omitempty"`
	Subscriptions []domain.BillingSubscription `json:"subscriptions,omitempty"`
	Contracts     []domain.BillingContract     `json:"contracts,omitempty"`
}

func runBillingContract(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o, err := parseBillingContractOptions(args, os.Getenv("CXT_MIGRATIONS_DIR"))
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, billingContractUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for billing-contract; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("billing-contract PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if err := storage.VerifyMigrations(ctx, o.directory); err != nil {
		return fmt.Errorf("billing-contract needs the database of this release; run cxt-admin migrate first: %w", err)
	}
	answer, done, err := billingContract(ctx, storage, o, time.Now().UTC())
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(answer); err != nil {
		return err
	}
	if done == "" {
		return nil
	}
	return billingGrantNote(stderr, o.apply, done)
}

// billingContract runs one billing-contract request against the store and
// answers what it shows and the word that says what was done ("" for a
// listing).
func billingContract(ctx context.Context, storage outbound.BillingStore, o billingContractOptions, now time.Time) (billingContractAnswer, string, error) {
	answer := billingContractAnswer{Applied: o.apply}
	storageBytes := int64(o.storageGiB) * domain.GiB
	switch {
	case o.paid != "":
		at := now
		if o.at != "" {
			var err error
			if at, err = parseContractTime("at", o.at); err != nil {
				return answer, "", err
			}
		}
		invoice, err := storage.GetBillingInvoice(ctx, o.paid)
		if err != nil {
			return answer, "", fmt.Errorf("billing-contract: no invoice %s: %w", o.paid, err)
		}
		if o.apply {
			if invoice, err = app.PayBillingInvoice(ctx, storage, o.paid, at, o.actor, now); err != nil {
				return answer, "", fmt.Errorf("billing-contract: nothing was changed: %w", err)
			}
		}
		answer.Invoice = &invoice
		return answer, "paid", nil
	case o.invoice != "":
		cents, err := parseUSDCents(o.amount)
		if err != nil {
			return answer, "", err
		}
		issued, err := parseContractTime("issued", o.issued)
		if err != nil {
			return answer, "", err
		}
		in := app.BillingInvoiceInput{SubscriptionID: o.invoice, Reference: o.reference, AmountCents: cents, IssuedAt: issued, Actor: o.actor}
		plan := app.PlanBillingInvoice
		if o.apply {
			plan = app.RecordBillingInvoice
		}
		invoice, err := plan(ctx, storage, in, now)
		if err != nil {
			return answer, "", fmt.Errorf("billing-contract: nothing was changed: %w", err)
		}
		answer.Invoice = &invoice
		return answer, "recorded", nil
	case o.renew != "":
		r := app.BillingContractRenewal{SubscriptionID: o.renew, Bundles: o.bundles, Reference: o.reference, Actor: o.actor}
		if o.until != "" {
			var err error
			if r.Until, err = parseContractTime("until", o.until); err != nil {
				return answer, "", err
			}
		}
		if o.storageSet {
			r.StorageBytes = &storageBytes
		}
		plan := app.PlanBillingContractRenewal
		if o.apply {
			plan = app.RenewBillingContract
		}
		sub, contract, err := plan(ctx, storage, r, now)
		if err != nil {
			return answer, "", fmt.Errorf("billing-contract: nothing was changed: %w", err)
		}
		answer.Subscription, answer.Contract = &sub, &contract
		return answer, "renewed", nil
	}
	info, err := storage.BillingFindSubject(ctx, domain.BillingSubjectEnterprise, strings.TrimSpace(o.enterprise))
	if err != nil {
		return answer, "", fmt.Errorf("billing-contract: no enterprise %q: %w", o.enterprise, err)
	}
	people, err := storage.BillingPeople(ctx, info.Subject)
	if err != nil {
		return answer, "", err
	}
	subs, err := storage.ListBillingSubscriptions(ctx, info.Subject)
	if err != nil {
		return answer, "", err
	}
	answer.Subject, answer.People, answer.Subscriptions = &info, &people, subs
	if o.list {
		for _, s := range subs {
			contract, err := storage.GetBillingContract(ctx, s.SubscriptionID)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return answer, "", err
			}
			answer.Contracts = append(answer.Contracts, contract)
		}
		return answer, "", nil
	}
	until, err := parseContractTime("until", o.until)
	if err != nil {
		return answer, "", err
	}
	in := app.BillingContractInput{Subject: info.Subject, Reference: o.reference, Bundles: o.bundles, Until: until, StorageBytes: storageBytes, Actor: o.actor}
	plan := app.PlanBillingContract
	if o.apply {
		plan = app.RecordBillingContract
	}
	sub, contract, err := plan(ctx, storage, in, now)
	if err != nil {
		return answer, "", fmt.Errorf("billing-contract: nothing was changed: %w", err)
	}
	answer.Subscription, answer.Contract = &sub, &contract
	return answer, "recorded", nil
}
