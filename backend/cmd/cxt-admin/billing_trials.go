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
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const billingTrialsUsage = `usage: cxt-admin billing-trials [--answers | --mail-list]
       cxt-admin billing-trials --delete-answers NAME [--apply]
Lists the free trials that were started, latest first, with their end and
whether the plan was bought afterwards, and counts what was answered to each
question when they were started. --answers lists each account's answers too:
they are personal data, so share only the counts. Answers are deleted after
twelve months. --mail-list lists, instead of all that, the verified e-mail
address, the name and the answers of each account whose last word on
advertising by e-mail is yes: send advertising to nobody else, and list again
before each mail, since anyone may take their consent back. These change
nothing. --delete-answers deletes, for a person who asked for it, the answers of
the account with the handle NAME; without --apply it only says whether there are
any. Their trials and what they said about advertising stay.
Requires CXT_POSTGRES_DSN; directory: --dir, CXT_MIGRATIONS_DIR,
schemas/db/migrations.`

type billingTrialsOptions struct {
	directory string
	answers   bool
	mailList  bool
	// forget is the handle of the account whose answers are deleted.
	forget string
	apply  bool
}

func parseBillingTrialsOptions(args []string, directory string) (billingTrialsOptions, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		directory = "schemas/db/migrations"
	}
	var o billingTrialsOptions
	flags := flag.NewFlagSet("billing-trials", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.directory, "dir", directory, "migration bundle directory")
	flags.BoolVar(&o.answers, "answers", false, "list each account's answers")
	flags.BoolVar(&o.mailList, "mail-list", false, "list who agreed to advertising by e-mail")
	flags.StringVar(&o.forget, "delete-answers", "", "the handle of the account whose answers to delete")
	flags.BoolVar(&o.apply, "apply", false, "delete them, after reviewing")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return billingTrialsOptions{}, flag.ErrHelp
		}
		return billingTrialsOptions{}, errors.New("invalid billing-trials arguments\n" + billingTrialsUsage)
	}
	asked := 0
	for _, one := range []bool{o.answers, o.mailList, o.forget != ""} {
		if one {
			asked++
		}
	}
	if flags.NArg() != 0 || asked > 1 || o.apply && o.forget == "" {
		return billingTrialsOptions{}, errors.New("unexpected billing-trials arguments\n" + billingTrialsUsage)
	}
	return o, nil
}

type billingTrialsAnswer struct {
	Trials []domain.BillingTrialRow `json:"trials"`
	// Answered counts, for each question, how often each answer was given.
	Answered map[string]map[string]int      `json:"answered"`
	Answers  []domain.BillingTrialAnswerRow `json:"answers,omitempty"`
}

// billingTrialsMailList is all that --mail-list prints, so that nothing about
// anybody else is in the file it is saved to.
type billingTrialsMailList struct {
	MailList []domain.MarketingMailRow `json:"mail_list"`
}

// billingTrialAnswersDeletion is what --delete-answers prints: nothing of the
// answers themselves.
type billingTrialAnswersDeletion struct {
	Username string `json:"username"`
	Answered bool   `json:"answered"`
	Deleted  bool   `json:"deleted"`
}

func deleteTrialAnswers(ctx context.Context, storage *store.PostgresStore, username string, apply bool) (billingTrialAnswersDeletion, error) {
	user, err := storage.GetUserByUsername(ctx, username)
	if err != nil {
		return billingTrialAnswersDeletion{}, fmt.Errorf("billing-trials: nothing was changed: %w", err)
	}
	done := billingTrialAnswersDeletion{Username: user.Username}
	if apply {
		done.Deleted, err = storage.DeleteBillingTrialAnswers(ctx, user.ID)
		done.Answered = done.Deleted
		return done, err
	}
	_, err = storage.BillingTrialAnswers(ctx, user.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return done, nil
	}
	done.Answered = err == nil
	return done, err
}

func countTrialAnswers(rows []domain.BillingTrialAnswerRow) map[string]map[string]int {
	counts := map[string]map[string]int{"job_level": {}, "role": {}, "company_size": {}, "purposes": {}}
	for _, row := range rows {
		counts["job_level"][row.JobLevel]++
		counts["role"][row.Role]++
		counts["company_size"][row.CompanySize]++
		for _, purpose := range row.Purposes {
			counts["purposes"][purpose]++
		}
	}
	return counts
}

func runBillingTrials(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o, err := parseBillingTrialsOptions(args, os.Getenv("CXT_MIGRATIONS_DIR"))
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, billingTrialsUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for billing-trials; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("billing-trials PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if err := storage.VerifyMigrations(ctx, o.directory); err != nil {
		return fmt.Errorf("billing-trials needs the database of this release; run cxt-admin migrate first: %w", err)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if o.forget != "" {
		done, err := deleteTrialAnswers(ctx, storage, o.forget, o.apply)
		if err != nil {
			return err
		}
		return encoder.Encode(done)
	}
	if o.mailList {
		mail, err := storage.ListMarketingMail(ctx)
		if err != nil {
			return err
		}
		return encoder.Encode(billingTrialsMailList{MailList: mail})
	}
	trials, err := storage.ListBillingTrials(ctx, time.Now().UTC())
	if err != nil {
		return err
	}
	rows, err := storage.ListBillingTrialAnswers(ctx)
	if err != nil {
		return err
	}
	answer := billingTrialsAnswer{Trials: trials, Answered: countTrialAnswers(rows)}
	if o.answers {
		answer.Answers = rows
	}
	return encoder.Encode(answer)
}
