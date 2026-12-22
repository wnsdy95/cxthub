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

const deletionUsage = `usage: cxt-admin deletion --list
       cxt-admin deletion --id ID
       cxt-admin deletion --id ID --confirm NAME --meeting YYYY-MM-DD --asked-by ACCOUNT_ID [--release-holds] --apply
Lists the deletions that wait, shows what one of them would delete for good,
or deletes it for good before its three months are over, on request after an
online meeting that confirmed who was asking. ACCOUNT_ID is the account that
asked; it must be one that could delete it for good itself. NAME is the name
that --id shows. It cannot be undone. A legal hold refuses it; --release-holds
releases the holds instead and deletes nothing. The API's worker deletes the
content after it. Requires CXT_POSTGRES_DSN with the migration credential.`

type deletionOptions struct {
	list, holds, apply bool
	id, confirm        string
	meeting, askedBy   string
}

func parseDeletionOptions(args []string) (deletionOptions, error) {
	var o deletionOptions
	flags := flag.NewFlagSet("deletion", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&o.list, "list", false, "list the deletions that wait")
	flags.StringVar(&o.id, "id", "", "the deletion's ID")
	flags.StringVar(&o.confirm, "confirm", "", "the name of what it deleted")
	flags.StringVar(&o.meeting, "meeting", "", "the date of the online meeting")
	flags.StringVar(&o.askedBy, "asked-by", "", "the ID of the account that asked")
	flags.BoolVar(&o.holds, "release-holds", false, "release its legal holds instead")
	flags.BoolVar(&o.apply, "apply", false, "apply after reviewing what it deletes")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, flag.ErrHelp
		}
		return o, errors.New("invalid deletion arguments\n" + deletionUsage)
	}
	given := o.confirm != "" || o.meeting != "" || o.askedBy != "" || o.holds
	switch {
	case flags.NArg() != 0,
		o.list == (o.id != ""),
		o.list && (given || o.apply),
		o.apply && (o.confirm == "" || o.meeting == "" || o.askedBy == ""):
		return o, errors.New("deletion needs --list, --id, or --id with --confirm, --meeting, --asked-by and --apply\n" + deletionUsage)
	}
	return o, nil
}

// deletionReport is what the operator sees. People are only counted: names
// and addresses are not the operator's to read.
type deletionReport struct {
	ID              string                `json:"id"`
	Kind            domain.SpaceKind      `json:"kind"`
	Name            string                `json:"name"`
	DeletedAt       time.Time             `json:"deleted_at"`
	DeletableFrom   time.Time             `json:"deletable_from"`
	DeletedBy       string                `json:"deleted_by"`
	Holds           []domain.DeletionHold `json:"legal_holds"`
	Contains        []domain.DeletionName `json:"contains"`
	People          int                   `json:"people"`
	OnlyWhoDeleted  bool                  `json:"deleted_before_the_archive,omitempty"`
	BelongsToParent bool                  `json:"parent_deleted,omitempty"`
}

func reportDeletion(d domain.DeletionDetail) deletionReport {
	return deletionReport{ID: d.ID, Kind: d.Kind, Name: d.Name, DeletedAt: d.DeletedAt, DeletableFrom: domain.DeletionGraceEnds(d.DeletedAt), DeletedBy: d.DeletedBy,
		Holds: d.Holds, Contains: d.Names, People: len(d.People), OnlyWhoDeleted: d.Bare, BelongsToParent: d.ParentDeleted}
}

func runDeletion(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseDeletionOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, deletionUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for deletion; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("deletion PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	service := app.NewIdentityService(nil, storage)
	if options.list {
		reports := []deletionReport{}
		for after := ""; ; {
			waiting, err := storage.ListWaitingDeletions(ctx, after, 100)
			if err != nil {
				return err
			}
			for _, d := range waiting {
				after = d.ID
				detail, err := storage.ReadDeletion(ctx, d.ID)
				if err != nil {
					return err
				}
				reports = append(reports, reportDeletion(detail))
			}
			if len(waiting) < 100 {
				return encoder.Encode(reports)
			}
		}
	}
	detail, err := service.OperatorDeletionDetail(ctx, options.id)
	if err != nil {
		return fmt.Errorf("deletion: nothing was changed: %w", err)
	}
	report := reportDeletion(detail)
	// Printed first: what --apply does cannot be undone.
	if err := encoder.Encode(report); err != nil {
		return err
	}
	if !options.apply {
		_, err = fmt.Fprintln(stderr, "nothing was changed; this is what --apply deletes for good, with all content")
		return err
	}
	done, err := service.DeleteForGoodByOperator(ctx, app.OperatorDeletion{ID: options.id, Confirm: options.confirm, Meeting: options.meeting, AskedBy: options.askedBy, Holds: options.holds})
	if err != nil {
		return fmt.Errorf("deletion: nothing was changed: %w", err)
	}
	if options.holds {
		_, err = fmt.Fprintf(stderr, "released %d legal hold(s); nothing was deleted\n", done.Released)
		return err
	}
	_, err = fmt.Fprintln(stderr, "it is being deleted for good; the API's worker deletes the content within minutes")
	return err
}
