package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
)

// cxt doctor says whom uploads go as, and a refusal of the upload token the
// server answered since it last worked.
func TestDoctorSaysWhomUploadsGoAs(t *testing.T) {
	setTestHome(t)
	for kind, want := range map[authcfg.UploadIdentityKind]string{
		authcfg.UploadAsSignedIn:   "Uploads as: signed in",
		authcfg.UploadAsToken:      "Uploads as: upload token (CXT_UPLOAD_TOKEN)",
		authcfg.UploadAsCloudToken: "Uploads as: cloud upload token",
		authcfg.UploadAsNobody:     "Uploads as: nobody",
	} {
		var out strings.Builder
		printUploadIdentity(&out, kind)
		if !strings.HasPrefix(out.String(), want) || strings.Contains(out.String(), "refused") {
			t.Fatalf("%s: %q", kind, out.String())
		}
	}
	authcfg.NoteUploadTokenRefused(time.Now(), authcfg.UploadTokenInvalid)
	var out strings.Builder
	printUploadIdentity(&out, authcfg.UploadAsCloudToken)
	if !strings.Contains(out.String(), "The server refused it") || !strings.Contains(out.String(), "header Cxt-Upload-Token and no prefix") {
		t.Fatalf("%q", out.String())
	}
	setTestHome(t)
	authcfg.NoteUploadTokenRefused(time.Now(), authcfg.UploadTokenNotReceived)
	out.Reset()
	printUploadIdentity(&out, authcfg.UploadAsCloudToken)
	if !strings.Contains(out.String(), "It did not reach the server") || strings.Contains(out.String(), "no upload token is set") {
		t.Fatalf("a dropped header read as a wrong token: %q", out.String())
	}
}

// setTestHome gives the test its own home folder, on Windows too.
func setTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}
