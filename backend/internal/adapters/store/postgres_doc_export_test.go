//go:build postgres

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A document is read back as the bytes it was uploaded as, from its chunks
// or stored whole, inside a read-only transaction; what the repository lacks
// of it is listed, and bytes that are not the ones its hash names are refused.
func TestPGStoredDocumentBytesReadsTheUploadedBytesAndListsWhatIsMissing(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("CXT_TEST_DSN unset")
	}
	ctx := context.Background()
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.ApplyMigrations(ctx, "../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	unique := t.Name() + time.Now().String()
	repo := domain.HashContent([]byte(unique))
	if _, err := s.PutRepo(ctx, domain.Repo{ID: repo}); err != nil {
		t.Fatal(err)
	}
	document := func(events, long int) (domain.SessionDoc, []byte) {
		t.Helper()
		doc := domain.SessionDoc{CIR: domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "1", SourceProvider: domain.ProviderClaude, SessionOriginID: unique}}}
		for index := 0; index < events; index++ {
			text := fmt.Sprintf("event %d of %s <b>&</b>", index, unique) + strings.Repeat(" a long answer", long)
			doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
		}
		canonical, err := domain.CanonicalBytes(doc.CIR)
		if err != nil {
			t.Fatal(err)
		}
		doc.Hash = domain.HashContent(canonical)
		return doc, canonical
	}
	read := func(doc domain.ContentHash) ([]byte, error) {
		var body []byte
		err := s.WithinReadSnapshot(ctx, func(ctx context.Context) error {
			readOnly, err := s.TransactionReadOnly(ctx)
			if err != nil || !readOnly {
				return fmt.Errorf("the read is not read-only: %v", err)
			}
			body, err = s.StoredDocumentBytes(ctx, repo, doc)
			return err
		})
		return body, err
	}
	if readOnly, err := s.TransactionReadOnly(ctx); err != nil || readOnly {
		t.Fatalf("outside a read snapshot: %v %v", readOnly, err)
	}

	// A document stored as chunks reads back whole.
	chunked, canonical := document(40, 3000)
	if _, err := s.PutDoc(ctx, repo, chunked); err != nil {
		t.Fatal(err)
	}
	var chunks []domain.ContentHash
	if err := s.WithinReadSnapshot(ctx, func(ctx context.Context) error {
		manifest, err := s.GetDocManifest(ctx, repo, chunked.Hash)
		chunks = manifest.Chunks
		return err
	}); err != nil || len(chunks) < 2 {
		t.Fatalf("the fixture needs a document of several chunks: %d %v", len(chunks), err)
	}
	if body, err := read(chunked.Hash); err != nil || !bytes.Equal(body, canonical) {
		t.Fatalf("the chunked document: %v", err)
	}

	// A document stored whole reads back as its canonical bytes, also when
	// it was stored in another order of its keys.
	whole, wholeCanonical := document(3, 0)
	var generic map[string]any
	if err := json.Unmarshal(wholeCanonical, &generic); err != nil {
		t.Fatal(err)
	}
	indented, err := json.MarshalIndent(generic, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(whole.Hash), docCompress(indented)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, string(repo), string(whole.Hash)); err != nil {
		t.Fatal(err)
	}
	if body, err := read(whole.Hash); err != nil || !bytes.Equal(body, wholeCanonical) {
		t.Fatalf("the whole document: %v", err)
	}

	// What the repository does not hold is listed: the document, or every
	// chunk of it that is missing.
	absent := domain.HashContent([]byte("no such document " + unique))
	var missing *MissingStoredDocument
	if _, err := read(absent); !errors.As(err, &missing) || !missing.Whole || missing.Doc != absent || !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a document the repository does not hold: %v", err)
	}
	for _, chunk := range []domain.ContentHash{chunks[0], chunks[len(chunks)-1]} {
		if _, err := s.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=$2`, string(repo), string(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := read(chunked.Hash); !errors.As(err, &missing) || missing.Whole || !slices.Equal(missing.Chunks, []domain.ContentHash{chunks[0], chunks[len(chunks)-1]}) ||
		!strings.Contains(err.Error(), "lacks 2 chunks") {
		t.Fatalf("a document that lacks chunks: %v", err)
	}
	for _, chunk := range []domain.ContentHash{chunks[0], chunks[len(chunks)-1]} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'chunk',$2)`, string(repo), string(chunk)); err != nil {
			t.Fatal(err)
		}
	}

	// Bytes that are not the document's are refused. The bytes are put back
	// afterwards: other tests of this database read every stored object.
	corrupt := func(hash domain.ContentHash, with []byte) {
		t.Helper()
		var kept []byte
		if err := s.pool.QueryRow(ctx, `SELECT bytes FROM blobs WHERE hash=$1`, string(hash)).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := s.pool.Exec(context.Background(), `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(hash), kept); err != nil {
				t.Error(err)
			}
		})
		if _, err := s.pool.Exec(ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(hash), with); err != nil {
			t.Fatal(err)
		}
	}
	corrupt(chunks[1], []byte(`{"kind":"message","seq":1}`))
	if _, err := read(chunked.Hash); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("a chunk that is not its bytes: %v", err)
	}
	corrupt(whole.Hash, docCompress([]byte(`{"envelope":{},"events":[]}`)))
	if _, err := read(whole.Hash); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("a whole document that is not its bytes: %v", err)
	}
}

// The username of an account is read by that column alone, in the caller's
// read-only transaction: "" for an account without one, ErrNotFound for one
// that is not stored.
func TestPGStoredUsernameReadsTheUsernameAlone(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("CXT_TEST_DSN unset")
	}
	ctx := context.Background()
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.ApplyMigrations(ctx, "../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	unique := strings.ToLower(domain.NewID("")[:10])
	named := domain.User{ID: "dev:named-" + unique + "@example.test", Email: "named-" + unique + "@example.test", Name: "Named", Username: "named-" + unique}
	unnamed := domain.User{ID: "dev:unnamed-" + unique + "@example.test", Email: "unnamed-" + unique + "@example.test", Name: "Unnamed"}
	for _, user := range []domain.User{named, unnamed} {
		if err := s.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{named.ID: named.Username, unnamed.ID: "", "dev:nobody-" + unique + "@example.test": "not found"} {
		var got string
		err := s.WithinReadSnapshot(ctx, func(ctx context.Context) error {
			var err error
			got, err = s.StoredUsername(ctx, id)
			return err
		})
		if want == "not found" {
			if !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("an account that is not stored: %q %v", got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatalf("the username of %s: %q %v, not %q", id, got, err, want)
		}
	}
}
