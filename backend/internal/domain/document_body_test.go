package domain

import (
	"errors"
	"testing"
)

func TestParseDocumentStorageDefaultsToPostgres(test *testing.T) {
	for configured, want := range map[string]DocumentStorage{
		"": DocumentStoragePostgres, " \t": DocumentStoragePostgres,
		"postgres": DocumentStoragePostgres, " postgres\n": DocumentStoragePostgres,
		"s3": DocumentStorageS3, " s3 ": DocumentStorageS3,
	} {
		if got, err := ParseDocumentStorage(configured); err != nil || got != want {
			test.Fatalf("ParseDocumentStorage(%q) = %q, %v; want %q", configured, got, err, want)
		}
	}
	for _, configured := range []string{"S3", "Postgres", "on", "true", "1", "db", "s3,postgres", "minio"} {
		if got, err := ParseDocumentStorage(configured); got != "" || !errors.Is(err, ErrValidation) {
			test.Fatalf("ParseDocumentStorage(%q) = %q, %v; want a refusal", configured, got, err)
		}
	}
}

func TestDocumentBodyRefChecksStoredBytes(test *testing.T) {
	stored := []byte("\x28\xb5\x2f\xfd a stored body")
	hash := HashContent([]byte("the canonical bytes of the chunk"))
	ref, err := NewDocumentBodyRef(hash, stored)
	if err != nil {
		test.Fatal(err)
	}
	if err := ref.Validate(); err != nil {
		test.Fatal(err)
	}
	if ref.Hash != hash || ref.Bytes != int64(len(stored)) {
		test.Fatalf("reference %+v does not describe the stored bytes", ref)
	}
	if err := ref.Check(stored); err != nil {
		test.Fatal(err)
	}
	same, _ := NewDocumentBodyRef(hash, append([]byte(nil), stored...))
	if !ref.Same(same) {
		test.Fatal("equal stored bytes gave different references")
	}
	changed := append([]byte(nil), stored...)
	changed[len(changed)-1] ^= 1
	for name, candidate := range map[string][]byte{
		"changed byte": changed,
		"truncated":    stored[:len(stored)-1],
		"extended":     append(append([]byte(nil), stored...), 0),
		"empty":        nil,
	} {
		if err := ref.Check(candidate); !errors.Is(err, ErrIntegrity) {
			test.Fatalf("%s: %v, want an integrity violation", name, err)
		}
	}
	other, _ := NewDocumentBodyRef(hash, changed)
	if ref.Same(other) {
		test.Fatal("different stored bytes gave the same reference")
	}
}

func TestDocumentBodyRefRefusesWhatCannotNameABody(test *testing.T) {
	hash := HashContent([]byte("chunk"))
	if _, err := NewDocumentBodyRef("sha256:short", []byte("x")); !errors.Is(err, ErrIntegrity) {
		test.Fatal("an invalid content hash was taken", err)
	}
	if _, err := NewDocumentBodyRef(hash, nil); !errors.Is(err, ErrValidation) {
		test.Fatal("an empty body was taken", err)
	}
	if _, err := NewDocumentBodyRef(hash, make([]byte, MaxDocumentBodyBytes+1)); !errors.Is(err, ErrValidation) {
		test.Fatal("a body above the bound was taken", err)
	}
	valid, err := NewDocumentBodyRef(hash, []byte("x"))
	if err != nil {
		test.Fatal(err)
	}
	for name, ref := range map[string]DocumentBodyRef{
		"zero":        {},
		"no digest":   {Hash: hash, Bytes: 1},
		"no length":   {Hash: hash, SHA256: valid.SHA256},
		"over bound":  {Hash: hash, Bytes: MaxDocumentBodyBytes + 1, SHA256: valid.SHA256},
		"bad hash":    {Hash: "sha256:00", Bytes: 1, SHA256: valid.SHA256},
		"negative":    {Hash: hash, Bytes: -1, SHA256: valid.SHA256},
		"upper hex":   {Hash: ContentHash("sha256:" + "A" + string(hash)[8:]), Bytes: 1, SHA256: valid.SHA256},
		"other algo":  {Hash: ContentHash("sha512:" + string(hash)[7:]), Bytes: 1, SHA256: valid.SHA256},
		"empty hash":  {Bytes: 1, SHA256: valid.SHA256},
		"spaced hash": {Hash: " " + hash, Bytes: 1, SHA256: valid.SHA256},
	} {
		if err := ref.Validate(); err == nil {
			test.Fatalf("%s: reference %+v was taken", name, ref)
		}
	}
}
