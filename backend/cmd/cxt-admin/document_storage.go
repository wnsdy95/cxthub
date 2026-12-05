//go:build postgres

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const documentStorageCheckUsage = `usage: cxt-admin document-storage-check
Checks that the S3 bucket and credentials of the CXT_DOCUMENT_S3_* settings
do what the server needs, as the server would do it: it writes a random 4 KiB
probe body under the server's key layout, describes it, reads it back, writes
it again (the write must answer that it is stored), reads the bucket's set-up
on it (storage class, encryption, versioning), deletes it and checks that it
is gone. It prints one JSON line per step and touches no database. With bucket
versioning on, the deleted probe stays as a noncurrent version until the
bucket's lifecycle rule expires it.`

// documentStorageProbe is what the check needs of the S3 tier.
type documentStorageProbe interface {
	outbound.DocumentBodyStore
	ObjectKey(domain.ContentHash) (string, error)
	Properties(context.Context, domain.ContentHash) (objectstore.S3Properties, error)
}

func runDocumentStorageCheck(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, documentStorageCheckUsage)
		return nil
	}
	if len(args) != 0 {
		return errors.New("unexpected document-storage-check arguments\n" + documentStorageCheckUsage)
	}
	config, err := objectstore.ParseS3Config(os.LookupEnv)
	if err != nil {
		return err
	}
	probe, err := objectstore.NewS3(config, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "checking %s\n", probe)
	return checkDocumentStorage(ctx, probe, rand.Reader, stdout)
}

type documentStorageStep struct {
	Step       string                    `json:"step"`
	OK         bool                      `json:"ok"`
	Millis     int64                     `json:"ms"`
	Key        string                    `json:"key,omitempty"`
	Properties *objectstore.S3Properties `json:"properties,omitempty"`
	Warning    string                    `json:"warning,omitempty"`
	Error      string                    `json:"error,omitempty"`
}

// checkDocumentStorage runs the steps in order and stops at the first that
// fails. The probe is deleted even when a step after the write fails.
func checkDocumentStorage(ctx context.Context, probe documentStorageProbe, random io.Reader, stdout io.Writer) (err error) {
	encoder := json.NewEncoder(stdout)
	body := make([]byte, 4096)
	if _, err := io.ReadFull(random, body); err != nil {
		return err
	}
	// The probe's content hash is that of random bytes, so it names no
	// chunk any repository holds.
	hash := domain.HashContent(body)
	key, err := probe.ObjectKey(hash)
	if err != nil {
		return err
	}
	step := func(name string, run func(*documentStorageStep) error) error {
		started := time.Now()
		record := documentStorageStep{Step: name}
		stepErr := run(&record)
		record.OK, record.Millis = stepErr == nil, time.Since(started).Milliseconds()
		if stepErr != nil {
			record.Error = stepErr.Error()
		}
		if encodeErr := encoder.Encode(record); encodeErr != nil && stepErr == nil {
			return encodeErr
		}
		if stepErr != nil {
			return fmt.Errorf("document storage check failed at %s: %w", name, stepErr)
		}
		return nil
	}
	var ref domain.DocumentBodyRef
	if err := step("write", func(record *documentStorageStep) error {
		record.Key = key
		var written error
		ref, written = probe.WriteDocumentBody(ctx, hash, body)
		return written
	}); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = probe.DeleteDocumentBody(context.WithoutCancel(ctx), hash)
		}
	}()
	steps := []struct {
		name string
		run  func(*documentStorageStep) error
	}{
		{"stat", func(*documentStorageStep) error {
			stat, err := probe.StatDocumentBody(ctx, hash)
			if err == nil && !stat.Same(ref) {
				err = fmt.Errorf("%w: the stored probe is described as another body", domain.ErrIntegrity)
			}
			return err
		}},
		{"read", func(*documentStorageStep) error {
			read, err := probe.ReadDocumentBody(ctx, ref, int64(len(body)))
			if err == nil && string(read) != string(body) {
				err = fmt.Errorf("%w: the probe read back other bytes", domain.ErrIntegrity)
			}
			return err
		}},
		{"write-again", func(*documentStorageStep) error {
			again, err := probe.WriteDocumentBody(ctx, hash, body)
			if err == nil && !again.Same(ref) {
				err = fmt.Errorf("%w: writing the probe again did not answer it as stored", domain.ErrIntegrity)
			}
			return err
		}},
		{"properties", func(record *documentStorageStep) error {
			properties, err := probe.Properties(ctx, hash)
			if err != nil {
				return err
			}
			record.Properties = &properties
			switch {
			case properties.StorageClass != "INTELLIGENT_TIERING":
				record.Warning = "the probe is not in INTELLIGENT_TIERING"
			case properties.Encryption == "":
				record.Warning = "S3 named no server-side encryption"
			case !properties.Versioned:
				record.Warning = "bucket versioning is off: a deleted body cannot be recovered"
			}
			return nil
		}},
		{"delete", func(*documentStorageStep) error { return probe.DeleteDocumentBody(ctx, hash) }},
		{"gone", func(*documentStorageStep) error {
			// A 404 here needs s3:ListBucket; without it S3 answers 403,
			// and the server could not tell a missing body from a refusal.
			_, err := probe.StatDocumentBody(ctx, hash)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err == nil {
				err = errors.New("the probe is still there after its deletion")
			}
			return err
		}},
	}
	for _, next := range steps {
		if err = step(next.name, next.run); err != nil {
			return err
		}
	}
	return nil
}
