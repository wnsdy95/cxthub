package remotecfg

import (
	"context"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// storeEarlierRootPreference stores the preference for root documents the way
// an earlier version's cxt config capture.identity cxt-manifest-sha256-v1 did,
// for origin at its default endpoint. cxt itself no longer stores one.
func storeEarlierRootPreference(t *testing.T, root, origin string) {
	t.Helper()
	binding, err := captureBinding(origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := setField(context.Background(), root, "capture_document", binding); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureIdentityMalformedCannotSelectRoot(t *testing.T) {
	for _, value := range []any{map[string]any{"version": 1, "identity": "unknown"}, map[string]any{"version": 2, "identity": string(domain.DocumentIdentityRootV1)}, map[string]any{"version": 1, "identity": string(domain.DocumentIdentityRootV1), "repo_id": "invalid"}, "root"} {
		root := t.TempDir()
		ctx := context.Background()
		if err := setField(ctx, root, "capture_document", value); err != nil {
			t.Fatal(err)
		}
		if _, err := CaptureIdentity(ctx, root); err == nil {
			t.Fatalf("accepted malformed preference %#v", value)
		}
	}
}

// Clearing a preference an earlier version stored is local: it removes the
// preference, keeps every other setting, and clearing again changes nothing
// more.
func TestClearCaptureIdentityRemovesOnlyTheEarlierPreference(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := configFixtureSave(root, Remotes{"origin": migrationIdentity}); err != nil {
		t.Fatal(err)
	}
	storeEarlierRootPreference(t, root, migrationIdentity)
	if err := SetSegmentsAuto(ctx, root, "off"); err != nil {
		t.Fatal(err)
	}
	if identity, err := CaptureIdentity(ctx, root); err != nil || identity != domain.DocumentIdentityRootV1 {
		t.Fatal("fixture has no root preference", identity, err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := ClearCaptureIdentity(ctx, root); err != nil {
			t.Fatal(err)
		}
		if identity, err := CaptureIdentity(ctx, root); err != nil || identity != domain.DocumentIdentityLegacy {
			t.Fatal(identity, err)
		}
		remotes, err := Load(root)
		if err != nil || remotes["origin"] != migrationIdentity || SegmentsAuto(root) {
			t.Fatal("clearing changed another setting", remotes, err)
		}
	}
}
