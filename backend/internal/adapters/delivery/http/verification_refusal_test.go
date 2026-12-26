package http

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
)

// Anybody can send a request that leads to no attempt, with any enterprise in the
// path. The log neither names that enterprise nor fills up with such requests, and
// a refusal of an attempt is still logged.
func TestRefusalsWithoutAnAttemptDoNotFillTheLog(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	s := &Server{}
	refuse := func(path, attempt string, reason app.VerificationReason) string {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.SetPathValue("enterpriseID", path)
		w := httptest.NewRecorder()
		s.refuseVerification(w, r, "saml", attempt, reason)
		if w.Code != http.StatusSeeOther {
			t.Fatal(w.Code)
		}
		return w.Header().Get("Location")
	}
	for i := range 500 {
		id := fmt.Sprintf("ep_%032x", i)
		reason := app.VerificationMalformed
		if i%2 == 0 {
			reason = app.VerificationUnknownAttempt
		}
		if got := refuse(id, "", reason); got != "/settings/enterprises?enterprise="+id+"&refused=failed" {
			t.Fatal(got)
		}
	}
	// The allowance refills by one a second, so a slow machine may log a few more.
	if lines := strings.Count(logged.String(), "enterprise=unknown"); lines < 60 || lines > 90 || strings.Contains(logged.String(), "ep_") {
		t.Fatalf("%d lines, or an enterprise of the path in them", lines)
	}
	attempt := "ep_" + strings.Repeat("a", 32)
	refuse(attempt, attempt, app.VerificationInvalidProof)
	if !strings.HasSuffix(logged.String(), "enterprise="+attempt+" protocol=saml reason=invalid_proof\n") {
		t.Fatal("the refusal of an attempt is not logged")
	}
}
