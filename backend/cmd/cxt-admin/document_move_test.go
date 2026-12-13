//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestDocumentMoveOptionsDefaultAndBounds(test *testing.T) {
	options, err := parseDocumentMoveOptions(nil)
	if err != nil || options.dryRun || options.limit != 100 || options.coldDays != 30 || options.repo != "" || options.after != "" {
		test.Fatalf("defaults %+v %v", options, err)
	}
	repo, after := domain.HashContent([]byte("repo")), domain.HashContent([]byte("after"))
	options, err = parseDocumentMoveOptions([]string{"--dry-run", "--limit", "7", "--cold-days", "90", "--repo", string(repo), "--after", string(after)})
	if err != nil || !options.dryRun || options.limit != 7 || options.coldDays != 90 || options.repo != repo || options.after != after {
		test.Fatalf("options %+v %v", options, err)
	}
	// 0 days keeps no recent session's chunks.
	if options, err = parseDocumentMoveOptions([]string{"--cold-days", "0"}); err != nil || options.coldDays != 0 {
		test.Fatalf("--cold-days 0: %+v %v", options, err)
	}
	for _, args := range [][]string{{"--limit", "0"}, {"--limit", "100001"}, {"--cold-days", "-1"}, {"--cold-days", "3651"}, {"--repo", "repo"}, {"--after", "next"}, {"extra"}} {
		if _, err := parseDocumentMoveOptions(args); err == nil {
			test.Fatal("refused nothing for", args)
		}
	}
	if _, err := parseDocumentMoveOptions([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		test.Fatal("help", err)
	}
}

func TestDocumentMoveNeedsS3UnlessDryRun(test *testing.T) {
	test.Setenv("CXT_POSTGRES_DSN", "postgres://unused.invalid/db")
	for _, storage := range []string{"", "postgres"} {
		test.Setenv("CXT_DOCUMENT_STORAGE", storage)
		err := runDocumentMove(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "CXT_DOCUMENT_STORAGE=s3") {
			test.Fatal("a move ran without s3", storage, err)
		}
		if err := runDocumentOrphans(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "CXT_DOCUMENT_STORAGE=s3") {
			test.Fatal("the orphan check ran without s3", storage, err)
		}
	}
}

func TestDocumentMoveReportPrintsOneLine(test *testing.T) {
	var out bytes.Buffer
	next := domain.HashContent([]byte("next"))
	report := store.DocumentMoveReport{DryRun: true, RecentSessions: 4, RecentChunks: 40, Kept: 2, Bodies: 3, Bytes: 300, More: true, Next: next}
	if err := writeDocumentMoveReport(&out, report); err != nil {
		test.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		test.Fatalf("%d lines: %s", len(lines), out.String())
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &summary); err != nil || summary["dry_run"] != true || summary["recent_sessions"] != float64(4) ||
		summary["recent_chunks"] != float64(40) || summary["kept"] != float64(2) || summary["bodies"] != float64(3) || summary["bytes"] != float64(300) ||
		summary["moved"] != float64(0) || summary["more"] != true || summary["next"] != string(next) {
		test.Fatal("the line", lines[0], err)
	}
	out.Reset()
	if err := writeDocumentMoveReport(&out, store.DocumentMoveReport{Moved: 1}); err != nil || strings.Contains(out.String(), "next") {
		test.Fatal("a finished run names where to resume", out.String(), err)
	}
}

type orphanRowsFake struct {
	rows   []store.RemoteBodyRow
	queued map[domain.ContentHash]bool
}

func (fake orphanRowsFake) ListRemoteBodies(_ context.Context, after domain.ContentHash, limit int) ([]store.RemoteBodyRow, error) {
	var out []store.RemoteBodyRow
	for _, row := range fake.rows {
		if row.Hash > after && len(out) < limit {
			out = append(out, row)
		}
	}
	return out, nil
}

func (fake orphanRowsFake) QueuedRemoteDeletions(_ context.Context, hashes []domain.ContentHash) (map[domain.ContentHash]bool, error) {
	out := map[domain.ContentHash]bool{}
	for _, hash := range hashes {
		if fake.queued[hash] {
			out[hash] = true
		}
	}
	return out, nil
}

type orphanObjectsFake struct{ objects []objectstore.S3Listed }

func (fake orphanObjectsFake) ListDocumentBodies(_ context.Context, cursor string, limit int) ([]objectstore.S3Listed, string, error) {
	var out []objectstore.S3Listed
	for _, object := range fake.objects {
		if object.Key > cursor && len(out) < limit {
			out = append(out, object)
		}
	}
	next := ""
	if len(out) == limit {
		next = out[len(out)-1].Key
	}
	return out, next, nil
}

func TestDocumentOrphansFindsEachKindOfMismatch(test *testing.T) {
	hash := func(digit string) domain.ContentHash {
		return domain.ContentHash("sha256:" + strings.Repeat(digit, 64))
	}
	object := func(h domain.ContentHash, size int64) objectstore.S3Listed {
		digest := strings.TrimPrefix(string(h), "sha256:")
		return objectstore.S3Listed{Key: "documents/v1/chunk/" + digest[:2] + "/" + digest, Hash: h, Bytes: size}
	}
	rows := orphanRowsFake{rows: []store.RemoteBodyRow{{Hash: hash("1"), StoredBytes: 10}, {Hash: hash("2"), StoredBytes: 20}, {Hash: hash("4"), StoredBytes: 40}},
		queued: map[domain.ContentHash]bool{hash("5"): true}}
	objects := orphanObjectsFake{objects: []objectstore.S3Listed{object(hash("1"), 10), object(hash("2"), 21), object(hash("3"), 30), object(hash("5"), 50),
		{Key: "documents/v1/chunk/zz/stray"}}}
	report, err := checkDocumentOrphans(context.Background(), rows, objects)
	if err != nil {
		test.Fatal(err)
	}
	if report.Rows != 3 || report.Objects != 5 || report.RowsWithoutObject != 1 || report.RowExamples[0] != hash("4") ||
		report.SizeMismatches != 1 || report.SizeExamples[0] != hash("2") || report.ObjectsWithoutRow != 1 || report.ObjectExamples[0] != hash("3") ||
		report.QueuedForDeletion != 1 || report.OutsideLayout != 1 {
		test.Fatalf("report %+v", report)
	}
	clean, err := checkDocumentOrphans(context.Background(), orphanRowsFake{rows: rows.rows[:1]}, orphanObjectsFake{objects: objects.objects[:1]})
	if err != nil || clean.Rows != 1 || clean.Objects != 1 || clean.RowsWithoutObject+clean.SizeMismatches+clean.ObjectsWithoutRow+clean.OutsideLayout != 0 {
		test.Fatalf("clean report %+v %v", clean, err)
	}
}
