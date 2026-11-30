//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const convertRootDocsUsage = `usage: cxt-admin convert-root-docs [--dir DIR] [--apply] [--limit N] [--only REPO:ROOT] [--after REPO:ROOT]
       [--pause DURATION] [--wait DURATION] [--max-db-bytes N]
Converts the conversation documents stored in the earlier manifest-root
format, which stored session reports still name, into the format the server
reads, and points those reports at them. Without --apply nothing is changed
and each document's line says what converting it would do. One document is
looked at at a time, --pause apart, until --limit documents were converted
(without --apply, looked at) or the database is --max-db-bytes. Prints one
JSON line per document, then a summary. Every option can also be given as CONVERT_<OPTION> in the
environment (CONVERT_APPLY=true, CONVERT_LIMIT=3, ...). Requires
CXT_POSTGRES_DSN, as the API's account; it runs while the API serves.`

type convertRootDocsOptions struct {
	directory   string
	apply       bool
	limit       int
	onlyRepo    domain.ContentHash
	onlyRoot    domain.ContentHash
	afterRepo   domain.ContentHash
	afterRoot   domain.ContentHash
	pause, wait time.Duration
	maxDatabase int64
}

func parseRootDocRef(name, value string) (domain.ContentHash, domain.ContentHash, error) {
	repo, root, ok := strings.Cut(strings.TrimSpace(value), ":sha256:")
	if !ok || domain.ValidateContentHash(domain.ContentHash(repo)) != nil || domain.ValidateContentHash(domain.ContentHash("sha256:"+root)) != nil {
		return "", "", fmt.Errorf("convert-root-docs --%s takes REPO:ROOT, two content hashes", name)
	}
	return domain.ContentHash(repo), domain.ContentHash("sha256:" + root), nil
}

// parseConvertRootDocsOptions reads the arguments, each defaulting to its
// CONVERT_ variable, as the job's image has no shell to pass arguments with.
func parseConvertRootDocsOptions(args []string, getenv func(string) string) (convertRootDocsOptions, error) {
	options := convertRootDocsOptions{}
	env := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv("CONVERT_" + name)); value != "" {
			return value
		}
		return fallback
	}
	directory := strings.TrimSpace(getenv("CXT_MIGRATIONS_DIR"))
	if directory == "" {
		directory = "schemas/db/migrations"
	}
	apply, err := strconv.ParseBool(env("APPLY", "false"))
	if err != nil {
		return options, errors.New("CONVERT_APPLY must be true or false")
	}
	limit, err := strconv.Atoi(env("LIMIT", "0"))
	if err != nil {
		return options, errors.New("CONVERT_LIMIT must be a number")
	}
	pause, err := time.ParseDuration(env("PAUSE", "1s"))
	if err != nil {
		return options, errors.New("CONVERT_PAUSE must be a duration such as 1s")
	}
	wait, err := time.ParseDuration(env("WAIT", "15m"))
	if err != nil {
		return options, errors.New("CONVERT_WAIT must be a duration such as 15m")
	}
	maxDatabase, err := strconv.ParseInt(env("MAX_DB_BYTES", "18000000000"), 10, 64)
	if err != nil {
		return options, errors.New("CONVERT_MAX_DB_BYTES must be a number of bytes")
	}
	var only, after string
	flags := flag.NewFlagSet("convert-root-docs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&options.directory, "dir", directory, "migration bundle directory")
	flags.BoolVar(&options.apply, "apply", apply, "convert, after reading what converting would do")
	flags.IntVar(&options.limit, "limit", limit, "convert at most this many documents, or without --apply look at that many (0: every one)")
	flags.StringVar(&only, "only", env("ONLY", ""), "only this document, as REPO:ROOT")
	flags.StringVar(&after, "after", env("AFTER", ""), "only the documents after this one, as REPO:ROOT")
	flags.DurationVar(&options.pause, "pause", pause, "the least time between two documents")
	flags.DurationVar(&options.wait, "wait", wait, "how long one document's job may take")
	flags.Int64Var(&options.maxDatabase, "max-db-bytes", maxDatabase, "stop before a document when the database is this large")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options, flag.ErrHelp
		}
		return options, errors.New("invalid convert-root-docs arguments\n" + convertRootDocsUsage)
	}
	switch {
	case flags.NArg() != 0:
		return options, errors.New("unexpected convert-root-docs arguments\n" + convertRootDocsUsage)
	case strings.TrimSpace(options.directory) == "":
		return options, errors.New("convert-root-docs --dir requires a nonempty migration directory")
	case options.limit < 0 || options.pause < 0 || options.wait <= 0 || options.maxDatabase <= 0:
		return options, errors.New("convert-root-docs --limit, --pause, --wait and --max-db-bytes cannot be negative\n" + convertRootDocsUsage)
	}
	if only != "" {
		if options.onlyRepo, options.onlyRoot, err = parseRootDocRef("only", only); err != nil {
			return options, err
		}
	}
	if after != "" {
		if options.afterRepo, options.afterRoot, err = parseRootDocRef("after", after); err != nil {
			return options, err
		}
	}
	return options, nil
}

// convertRootDocsSettings are the database settings of the conversion's
// connections: few of them, little memory for each statement (this database
// has little, and stopped once for a measurement that took more), no lock
// waited on for long while the API serves, and a name in pg_stat_activity.
var convertRootDocsSettings = [][2]string{
	{"application_name", "cxthub-convert-root-docs"},
	{"work_mem", "4MB"},
	{"lock_timeout", "5s"},
	{"idle_in_transaction_session_timeout", "60s"},
	{"pool_max_conns", "3"},
	{"pool_min_conns", "0"},
}

// convertRootDocsDSN is the address with those settings, replacing the same
// ones the address gives: a URL's query, or key=value words.
func convertRootDocsDSN(dsn string) (string, error) {
	dsn = strings.TrimSpace(dsn)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		address, err := url.Parse(dsn)
		if err != nil {
			return "", errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
		}
		query := address.Query()
		for _, setting := range convertRootDocsSettings {
			query.Set(setting[0], setting[1])
		}
		address.RawQuery = query.Encode()
		dsn = address.String()
	} else {
		for _, setting := range convertRootDocsSettings {
			dsn += " " + setting[0] + "=" + setting[1]
		}
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return "", errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	if config.RuntimeParams["work_mem"] != "4MB" || config.RuntimeParams["application_name"] != "cxthub-convert-root-docs" {
		return "", errors.New("CXT_POSTGRES_DSN: the conversion's settings were not taken")
	}
	return dsn, nil
}

type convertRootDocsLine struct {
	Ordinal int `json:"ordinal"`
	app.RootConversion
	ElapsedMS     int64 `json:"elapsed_ms"`
	DatabaseBytes int64 `json:"db_bytes"`
}

type convertRootDocsSummary struct {
	Applied          bool           `json:"applied"`
	Documents        int            `json:"documents"`
	States           map[string]int `json:"states"`
	Chunks           int            `json:"chunks"`
	StreamBytes      int64          `json:"stream_bytes"`
	MaxStreamBytes   int64          `json:"max_stream_bytes"`
	Events           int64          `json:"events"`
	MaxEvents        int64          `json:"max_events"`
	MaxEventBytes    int64          `json:"max_event_bytes"`
	Sessions         int            `json:"sessions"`
	NULDocuments     int            `json:"nul_documents"`
	PendingRootJobs  int64          `json:"pending_root_jobs"`
	RightsMissing    []string       `json:"rights_missing"`
	DatabaseBytes    int64          `json:"db_bytes"`
	StoppedFor       string         `json:"stopped_for,omitempty"`
	NextCursor       string         `json:"next_cursor,omitempty"`
	FailedOrSkipped  int            `json:"failed_or_skipped"`
	MemoryLimitBytes int64          `json:"memory_limit_bytes"`
}

func runConvertRootDocs(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseConvertRootDocsOptions(args, os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, convertRootDocsUsage)
		return err
	}
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if raw == "" {
		return errors.New("CXT_POSTGRES_DSN is required for convert-root-docs; PostgreSQL only")
	}
	dsn, err := convertRootDocsDSN(raw)
	if err != nil {
		return err
	}
	// The job's machine is small: the Go heap stays well inside it, and what
	// a large document's job spools goes to a bounded temporary file.
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(320 << 20)
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("convert-root-docs PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if err := storage.VerifyMigrations(ctx, options.directory); err != nil {
		return fmt.Errorf("convert-root-docs needs the database of this release: %w", err)
	}
	restoreSpools, err := storage.ConfigureTransientSpoolBudget(1 << 30)
	if err != nil {
		return err
	}
	defer func() { _ = restoreSpools() }()
	service := app.NewService(storage, storage, storage)
	workers, err := service.DocumentWorkersForProfile(documentquery.VerifiedRoots)
	if err != nil {
		return fmt.Errorf("convert-root-docs document worker: %w", err)
	}
	target, err := service.RootConversionTarget()
	if err != nil {
		return err
	}
	summary := convertRootDocsSummary{Applied: options.apply, States: map[string]int{}, MemoryLimitBytes: debug.SetMemoryLimit(-1)}
	if summary.RightsMissing, err = target.RootConversionRightsMissing(ctx); err != nil {
		return err
	}
	if summary.PendingRootJobs, err = target.PendingRootDocJobs(ctx); err != nil {
		return err
	}
	// A manifest-root job not ended yet publishes a document no report can
	// name any more, as the server refuses such a report: it is counted, and
	// left to the space cleanup.
	encoder := json.NewEncoder(stdout)
	if options.apply && len(summary.RightsMissing) > 0 {
		summary.StoppedFor = "the account lacks rights the conversion needs; nothing was changed"
		if err := encoder.Encode(map[string]any{"summary": summary}); err != nil {
			return err
		}
		return errors.New("convert-root-docs: " + summary.StoppedFor)
	}
	afterRepo, afterRoot := options.afterRepo, options.afterRoot
	// The cursor printed when the run stops is the last document it looked
	// at: --after takes the documents after it, so a run given it goes on
	// with the first one this run did not look at.
	cursor := ""
	if options.afterRepo != "" {
		cursor = string(options.afterRepo) + ":" + string(options.afterRoot)
	}
	converted, ordinal := 0, 0
	var last time.Time
work:
	for {
		items, err := target.RootConversionWork(ctx, afterRepo, afterRoot, 200)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			afterRepo, afterRoot = item.Repo, item.Root
			if options.onlyRoot != "" && (item.Repo != options.onlyRepo || item.Root != options.onlyRoot) {
				continue
			}
			if counted := map[bool]int{true: converted, false: ordinal}[options.apply]; options.limit > 0 && counted >= options.limit {
				summary.StoppedFor = "limit"
				summary.NextCursor = cursor
				break work
			}
			size, err := target.DatabaseBytes(ctx)
			if err != nil {
				return err
			}
			if options.apply && size >= options.maxDatabase {
				summary.StoppedFor = "max-db-bytes"
				summary.NextCursor = cursor
				break work
			}
			if !last.IsZero() {
				if wait := options.pause - time.Since(last); wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return ctx.Err()
					case <-timer.C:
					}
				}
			}
			started := time.Now()
			result, err := service.ConvertRootDocument(ctx, workers.Finalization, item, app.RootConversionOptions{Apply: options.apply, Wait: options.wait})
			if err != nil {
				summary.StoppedFor = "error"
				summary.NextCursor = cursor
				_ = encoder.Encode(map[string]any{"summary": summary})
				return fmt.Errorf("convert-root-docs: %s:%s: %w", item.Repo, item.Root, err)
			}
			last = time.Now()
			cursor = string(item.Repo) + ":" + string(item.Root)
			ordinal++
			if result.State == "converted" {
				converted++
			}
			if strings.HasPrefix(result.State, "skip:") || strings.HasPrefix(result.State, "failed:") {
				summary.FailedOrSkipped++
			}
			summary.Documents++
			summary.States[result.State]++
			summary.Chunks += result.Chunks
			summary.StreamBytes += result.StreamBytes
			summary.MaxStreamBytes = max(summary.MaxStreamBytes, result.StreamBytes)
			summary.Events += result.Events
			summary.MaxEvents = max(summary.MaxEvents, result.Events)
			summary.MaxEventBytes = max(summary.MaxEventBytes, result.MaxEventBytes)
			summary.Sessions += result.Sessions
			if result.NUL > 0 {
				summary.NULDocuments++
			}
			if err := encoder.Encode(convertRootDocsLine{Ordinal: ordinal, RootConversion: result, ElapsedMS: time.Since(started).Milliseconds(), DatabaseBytes: size}); err != nil {
				return err
			}
		}
	}
	if summary.DatabaseBytes, err = target.DatabaseBytes(ctx); err != nil {
		return err
	}
	if err := encoder.Encode(map[string]any{"summary": summary}); err != nil {
		return err
	}
	if summary.StoppedFor == "max-db-bytes" {
		return fmt.Errorf("convert-root-docs: stopped before the database grew past %d bytes; documents are left to convert after next_cursor", options.maxDatabase)
	}
	if summary.FailedOrSkipped > 0 {
		return fmt.Errorf("convert-root-docs: %d documents were left as they were; their lines say why", summary.FailedOrSkipped)
	}
	if !options.apply {
		_, err = fmt.Fprintln(stderr, "nothing was changed; run it again with --apply (CONVERT_APPLY=true) to convert")
	}
	return err
}
