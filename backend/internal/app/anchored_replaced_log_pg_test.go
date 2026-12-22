//go:build postgres

package app

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The log names the report that dropped records and the one kept for it: an
// operator looks there for what can be recovered.
func TestPGReplacementThatDropsRecordsIsLogged(t *testing.T) {
	f := newReplacedPG(t)
	var logged bytes.Buffer
	writer, flags := log.Writer(), log.Flags()
	log.SetOutput(&logged)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(writer); log.SetFlags(flags) })

	f.put(f.report(f.document("Plan the parser.", "Planned."), "m1", "m2", 2))
	if strings.Contains(logged.String(), "session report ") {
		t.Fatalf("a first report was logged: %q", logged.String())
	}
	f.put(f.report(f.document("Planned."), "m2", "m2", 1))
	want := fmt.Sprintf("session report %s %s session-1: revision 2 (1 records) replaces revision 1 (2 records) and drops records; revision 1 is kept with its 1 conversation document(s) for the repository's retention period, with no time limit unless one is set\n",
		f.repo, domain.ProviderClaude)
	if logged.String() != want {
		t.Fatalf("logged %q, want %q", logged.String(), want)
	}
}
