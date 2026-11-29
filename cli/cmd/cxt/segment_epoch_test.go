package main

import (
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/sessionrecords"
)

// A conversation is built again when the masking policy, the document
// identity or what the readers make of the same records changes: each is in
// the epoch, and each apart.
func TestSegmentContentEpochNamesTheReadersContentVersion(t *testing.T) {
	epoch := segmentContentEpoch("policy", "identity")
	if sessionrecords.ContentVersion == "" || epoch != "policy\nidentity\n"+sessionrecords.ContentVersion {
		t.Fatalf("epoch %q for content version %q", epoch, sessionrecords.ContentVersion)
	}
	if strings.Count(epoch, "\n") != 2 || segmentContentEpoch("policy", "other") == epoch || segmentContentEpoch("other", "identity") == epoch {
		t.Fatalf("epoch %q does not tell its parts apart", epoch)
	}
}
