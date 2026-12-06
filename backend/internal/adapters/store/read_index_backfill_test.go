package store

import (
	"context"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// cxtd index goes on past a document it cannot index, indexes the others,
// and names the one it could not.
func TestFSReadIndexBackfillGoesOnPastADocumentItCannotIndex(t *testing.T) {
	ctx := context.Background()
	s := NewFSStore(t.TempDir())
	repo := domain.HashContent([]byte("backfill goes on"))
	broken := []byte("not a document")
	brokenHash := domain.HashContent(broken)
	if err := writeAtomic(s.docPath(repo, brokenHash), broken); err != nil {
		t.Fatal(err)
	}
	doc := domain.SessionDoc{CIR: domain.CIRDocument{Events: []domain.CIREvent{{Kind: domain.EventMessage, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "readable"}}}}}}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if err := writeAtomic(s.docPath(repo, doc.Hash), raw); err != nil {
		t.Fatal(err)
	}
	checked := 0
	err = s.BackfillReadIndexes(ctx, func(n int) { checked = n })
	if err == nil || !strings.Contains(err.Error(), "1 document(s) could not be indexed") ||
		!strings.Contains(err.Error(), string(brokenHash)) || strings.Contains(err.Error(), string(doc.Hash)) || checked != 2 {
		t.Fatalf("backfill: checked %d, %v", checked, err)
	}
}
