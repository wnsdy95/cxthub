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

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const documentMoveUsage = `usage: cxt-admin document-move [--dry-run] [--limit N] [--cold-days N] [--repo ID] [--after HASH]
Moves stored chunk bodies to the S3 bucket of the CXT_DOCUMENT_S3_* settings,
at most --limit bodies (default 100). The chunks that the current report of a
session updated within --cold-days days (default 30) names stay in
PostgreSQL; 0 keeps none. Every other body that only chunk grants name moves:
the chunks of cold sessions and those of documents no stored report names.
Manifests, memory, session reports and the indexes stay in PostgreSQL. A body
in use is skipped and moved on a later run. --repo limits the run to the
chunks of one context repository. Bodies are taken in hash order; a run that
stops at its limit prints "more": true and "next", and --after next resumes
there (a run from the start finds the same bodies, after reading past those
already moved). It needs CXT_POSTGRES_DSN and CXT_DOCUMENT_STORAGE=s3, and
migration 0197. --dry-run counts the bodies and stored bytes that would move
and writes nothing anywhere; it needs no bucket. It prints one JSON line.`

type documentMoveOptions struct {
	dryRun   bool
	limit    int
	coldDays int
	repo     domain.ContentHash
	after    domain.ContentHash
}

func parseDocumentMoveOptions(args []string) (documentMoveOptions, error) {
	flags := flag.NewFlagSet("document-move", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	options := documentMoveOptions{}
	flags.BoolVar(&options.dryRun, "dry-run", false, "")
	flags.IntVar(&options.limit, "limit", 100, "")
	flags.IntVar(&options.coldDays, "cold-days", 30, "")
	repo := flags.String("repo", "", "")
	after := flags.String("after", "", "")
	if err := flags.Parse(args); err != nil {
		return documentMoveOptions{}, err
	}
	if flags.NArg() != 0 {
		return documentMoveOptions{}, errors.New("unexpected document-move arguments\n" + documentMoveUsage)
	}
	if options.limit < 1 || options.limit > 100000 {
		return documentMoveOptions{}, errors.New("--limit must be 1 to 100000")
	}
	if options.coldDays < 0 || options.coldDays > 3650 {
		return documentMoveOptions{}, errors.New("--cold-days must be 0 to 3650")
	}
	if *repo != "" {
		options.repo = domain.ContentHash(*repo)
		if err := domain.ValidateContentHash(options.repo); err != nil {
			return documentMoveOptions{}, errors.New("--repo must be a context repository ID (sha256:<64 hex digits>)")
		}
	}
	if *after != "" {
		options.after = domain.ContentHash(*after)
		if err := domain.ValidateContentHash(options.after); err != nil {
			return documentMoveOptions{}, errors.New("--after must be the next of an earlier run (sha256:<64 hex digits>)")
		}
	}
	return options, nil
}

func runDocumentMove(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseDocumentMoveOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stdout, documentMoveUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for document-move")
	}
	var bodies *objectstore.S3
	if !options.dryRun {
		if bodies, err = documentStorageS3(); err != nil {
			return err
		}
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("document-move PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if bodies != nil {
		storage.UseDocumentBodyStore(bodies)
		fmt.Fprintf(stderr, "moving to %s\n", bodies)
	}
	report, err := storage.MoveColdDocumentBodies(ctx, store.DocumentMoveOptions{
		ColdBefore: time.Now().Add(-time.Duration(options.coldDays) * 24 * time.Hour),
		Limit:      options.limit, DryRun: options.dryRun, RepoID: options.repo, After: options.after})
	if writeErr := writeDocumentMoveReport(stdout, report); writeErr != nil && err == nil {
		err = writeErr
	}
	return err
}

// documentStorageS3 is the bucket of CXT_DOCUMENT_STORAGE=s3; any other
// storage is refused, so a server's settings decide where bodies go.
func documentStorageS3() (*objectstore.S3, error) {
	storage, err := domain.ParseDocumentStorage(os.Getenv("CXT_DOCUMENT_STORAGE"))
	if err != nil || storage != domain.DocumentStorageS3 {
		return nil, errors.New("CXT_DOCUMENT_STORAGE=s3 and the CXT_DOCUMENT_S3_* settings are required")
	}
	config, err := objectstore.ParseS3Config(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	return objectstore.NewS3(config, nil)
}

func writeDocumentMoveReport(stdout io.Writer, report store.DocumentMoveReport) error {
	return json.NewEncoder(stdout).Encode(report)
}
