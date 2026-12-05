//go:build postgres

package store

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestPGDocumentBodiesReadTheStoredBytesOfAChunk(t *testing.T) {
	st, ctx := chunkReusePG(t)
	repo := domain.HashContent([]byte(t.Name() + time.Now().String()))
	if _, err := st.PutRepo(ctx, domain.Repo{ID: repo}); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte(string(repo)+" a chunk of a conversation "), 2048)
	hash := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{hash: body}); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := st.pool.QueryRow(ctx, `SELECT bytes FROM blobs WHERE hash=$1`, string(hash)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	bodies := st.DocumentBodies()
	ref, err := bodies.StatDocumentBody(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	want, err := domain.NewDocumentBodyRef(hash, stored)
	if err != nil {
		t.Fatal(err)
	}
	if !ref.Same(want) {
		t.Fatalf("stat %+v does not describe the stored bytes %+v", ref, want)
	}
	read, err := bodies.ReadDocumentBody(ctx, ref, domain.MaxDocumentBodyBytes)
	if err != nil || !bytes.Equal(read, stored) {
		t.Fatal("the stored bytes did not read back", err)
	}
	decoded, err := docDecompress(read)
	if err != nil || domain.HashContent(decoded) != hash {
		t.Fatal("the stored bytes are not the chunk's encoding", err)
	}
	if _, err := bodies.ReadDocumentBody(ctx, ref, ref.Bytes-1); !errors.Is(err, domain.ErrDocumentResourceLimit) {
		t.Fatal("a body above the limit was read", err)
	}
	other := ref
	other.SHA256[0] ^= 1
	if _, err := bodies.ReadDocumentBody(ctx, other, domain.MaxDocumentBodyBytes); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("bytes that are not the referenced ones were returned", err)
	}
	other = ref
	other.Bytes++
	if _, err := bodies.ReadDocumentBody(ctx, other, domain.MaxDocumentBodyBytes); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("bytes of another length were returned", err)
	}
	missing := domain.HashContent([]byte(t.Name() + " absent"))
	if _, err := bodies.StatDocumentBody(ctx, missing); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("an absent body was described", err)
	}
	if _, err := bodies.ReadDocumentBody(ctx, domain.DocumentBodyRef{Hash: missing, Bytes: ref.Bytes, SHA256: ref.SHA256}, domain.MaxDocumentBodyBytes); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("an absent body was read", err)
	}
	if _, err := bodies.StatDocumentBody(ctx, "sha256:bad"); err == nil {
		t.Fatal("an invalid hash was looked up")
	}
}
