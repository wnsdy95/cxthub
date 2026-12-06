package authcfg

import (
	"testing"
	"time"
)

// A login decides; then CXT_UPLOAD_TOKEN; then, in a Claude Code cloud
// container, the placeholder its network secret replaces.
func TestUploadIdentity(t *testing.T) {
	setTestHome(t)
	for _, c := range []struct {
		signedIn      bool
		token, remote string
		kind          UploadIdentityKind
		sent          string
	}{
		{true, "cxt_up_x", "1", UploadAsSignedIn, ""},
		{false, "cxt_up_x", "1", UploadAsToken, "cxt_up_x"},
		{false, " ", "1", UploadAsCloudToken, CloudUploadTokenPlaceholder},
		{false, "", "", UploadAsNobody, ""},
	} {
		t.Setenv(UploadTokenEnv, c.token)
		t.Setenv(ClaudeCodeRemoteEnv, c.remote)
		if kind, sent := UploadIdentity(c.signedIn); kind != c.kind || sent != c.sent {
			t.Fatalf("%+v: %s %q", c, kind, sent)
		}
	}
	if !NoteUploadTokenRefused(time.Now(), UploadTokenInvalid) || NoteUploadTokenRefused(time.Now(), UploadTokenInvalid) {
		t.Fatal("a refusal is said the first time only")
	}
	ClearUploadTokenRefused()
	if !NoteUploadTokenRefused(time.Now(), UploadTokenInvalid) {
		t.Fatal("a refusal after the token worked is said again")
	}
}

// setTestHome gives the test its own home folder, on Windows too.
func setTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}
