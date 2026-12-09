//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const documentOrphansUsage = `usage: cxt-admin document-orphans
Compares the rows of blob_remote_bodies with the objects of the S3 bucket of
the CXT_DOCUMENT_S3_* settings, under the server's key layout, and reports:
rows with no object (a moved body that cannot be read), rows whose object has
another size, objects with no row (a move that did not commit, or a deletion
still queued), and keys outside the layout. It only reads: nothing is written
or deleted anywhere. It needs CXT_POSTGRES_DSN, CXT_DOCUMENT_STORAGE=s3 and
s3:ListBucket on the prefix. It prints one JSON line with the counts and at
most 20 examples of each, and fails when a row has no object or another size.`

const documentOrphanExamples = 20
const documentOrphanPage = 1000

type documentOrphanRows interface {
	ListRemoteBodies(context.Context, domain.ContentHash, int) ([]store.RemoteBodyRow, error)
	QueuedRemoteDeletions(context.Context, []domain.ContentHash) (map[domain.ContentHash]bool, error)
}

type documentOrphanObjects interface {
	ListDocumentBodies(context.Context, string, int) ([]objectstore.S3Listed, string, error)
}

type documentOrphanReport struct {
	Rows                 int                  `json:"rows"`
	Objects              int                  `json:"objects"`
	RowsWithoutObject    int                  `json:"rows_without_object"`
	SizeMismatches       int                  `json:"size_mismatches"`
	ObjectsWithoutRow    int                  `json:"objects_without_row"`
	QueuedForDeletion    int                  `json:"objects_queued_for_deletion"`
	OutsideLayout        int                  `json:"keys_outside_layout"`
	RowExamples          []domain.ContentHash `json:"rows_without_object_examples,omitempty"`
	SizeExamples         []domain.ContentHash `json:"size_mismatch_examples,omitempty"`
	ObjectExamples       []domain.ContentHash `json:"objects_without_row_examples,omitempty"`
	OutsideLayoutExample []string             `json:"keys_outside_layout_examples,omitempty"`
}

func runDocumentOrphans(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(stdout, documentOrphansUsage)
		return err
	}
	if len(args) != 0 {
		return errors.New("unexpected document-orphans arguments\n" + documentOrphansUsage)
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for document-orphans")
	}
	bodies, err := documentStorageS3()
	if err != nil {
		return err
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("document-orphans PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	fmt.Fprintf(stderr, "comparing blob_remote_bodies with %s\n", bodies)
	report, err := checkDocumentOrphans(ctx, storage, bodies)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		return err
	}
	if report.RowsWithoutObject > 0 || report.SizeMismatches > 0 {
		return fmt.Errorf("%d moved bodies have no object and %d another size", report.RowsWithoutObject, report.SizeMismatches)
	}
	return nil
}

// checkDocumentOrphans walks the rows and the objects together, both in hash
// order (an object's key orders as its hash), a page at a time.
func checkDocumentOrphans(ctx context.Context, rows documentOrphanRows, objects documentOrphanObjects) (documentOrphanReport, error) {
	var report documentOrphanReport
	var rowPage []store.RemoteBodyRow
	var objectPage []objectstore.S3Listed
	var rowAfter domain.ContentHash
	rowsDone, objectCursor, objectsDone := false, "", false
	var unmatched []domain.ContentHash
	fillRows := func() error {
		if len(rowPage) > 0 || rowsDone {
			return nil
		}
		page, err := rows.ListRemoteBodies(ctx, rowAfter, documentOrphanPage)
		if err != nil {
			return err
		}
		rowPage, rowsDone = page, len(page) < documentOrphanPage
		if len(page) > 0 {
			rowAfter = page[len(page)-1].Hash
		}
		return nil
	}
	fillObjects := func() error {
		for len(objectPage) == 0 && !objectsDone {
			page, next, err := objects.ListDocumentBodies(ctx, objectCursor, documentOrphanPage)
			if err != nil {
				return err
			}
			objectCursor, objectsDone = next, next == ""
			for _, object := range page {
				report.Objects++
				if object.Hash == "" {
					report.OutsideLayout++
					if len(report.OutsideLayoutExample) < documentOrphanExamples {
						report.OutsideLayoutExample = append(report.OutsideLayoutExample, object.Key)
					}
					continue
				}
				objectPage = append(objectPage, object)
			}
		}
		return nil
	}
	flush := func() error {
		if len(unmatched) == 0 {
			return nil
		}
		queued, err := rows.QueuedRemoteDeletions(ctx, unmatched)
		if err != nil {
			return err
		}
		for _, hash := range unmatched {
			if queued[hash] {
				report.QueuedForDeletion++
				continue
			}
			report.ObjectsWithoutRow++
			if len(report.ObjectExamples) < documentOrphanExamples {
				report.ObjectExamples = append(report.ObjectExamples, hash)
			}
		}
		unmatched = unmatched[:0]
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if err := fillRows(); err != nil {
			return report, err
		}
		if err := fillObjects(); err != nil {
			return report, err
		}
		haveRow, haveObject := len(rowPage) > 0, len(objectPage) > 0
		switch {
		case !haveRow && !haveObject:
			return report, flush()
		case haveRow && (!haveObject || rowPage[0].Hash < objectPage[0].Hash):
			report.Rows++
			report.RowsWithoutObject++
			if len(report.RowExamples) < documentOrphanExamples {
				report.RowExamples = append(report.RowExamples, rowPage[0].Hash)
			}
			rowPage = rowPage[1:]
		case haveObject && (!haveRow || objectPage[0].Hash < rowPage[0].Hash):
			unmatched = append(unmatched, objectPage[0].Hash)
			objectPage = objectPage[1:]
			if len(unmatched) == documentOrphanPage {
				if err := flush(); err != nil {
					return report, err
				}
			}
		default:
			report.Rows++
			if rowPage[0].StoredBytes != objectPage[0].Bytes {
				report.SizeMismatches++
				if len(report.SizeExamples) < documentOrphanExamples {
					report.SizeExamples = append(report.SizeExamples, rowPage[0].Hash)
				}
			}
			rowPage, objectPage = rowPage[1:], objectPage[1:]
		}
	}
}
