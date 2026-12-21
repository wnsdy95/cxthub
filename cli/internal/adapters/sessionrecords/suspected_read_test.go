package sessionrecords

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedReadText holds a value .cxtsecrets lists and a password in an
// address, which only the pattern scrub masks.
const (
	suspectedReadListed   = "synthetic-listed-value-123"
	suspectedReadPassword = "synthetic-address-pass-456"
)

func suspectedReadText() string {
	return "use " + suspectedReadListed + " at https://user:" + suspectedReadPassword + "@example.invalid/path"
}

func suspectedReadRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".cxtsecrets"), []byte(suspectedReadListed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// checkSuspectedRead says what each reading leaves: the listed value is
// masked by both; the password only by the reader with the pattern scrub.
func checkSuspectedRead(t *testing.T, scrubbed, unscrubbed domain.SessionPartsRead) {
	t.Helper()
	with, _ := json.Marshal(domain.SessionPartsConversation(scrubbed.Parts))
	without, _ := json.Marshal(domain.SessionPartsConversation(unscrubbed.Parts))
	if strings.Contains(string(with), suspectedReadListed) || strings.Contains(string(without), suspectedReadListed) {
		t.Fatal("a value .cxtsecrets lists was read unmasked")
	}
	if strings.Contains(string(with), suspectedReadPassword) {
		t.Fatal("the reader with the pattern scrub left the password")
	}
	if !strings.Contains(string(without), suspectedReadPassword) {
		t.Fatal("the reader without the pattern scrub masked the password")
	}
}

func TestClaudeContentWithoutPatternScrubMasksOnlyListedValues(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "-work", "session-1.jsonl")
	writeClaudeContent(t, file, claudeContentLine(t, "user", "r1", suspectedReadText()))
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: file}
	root := suspectedReadRoot(t)
	scrubbed, err := NewClaudeContent().ReadSessionParts(context.Background(), root, records, []string{"r1"}, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	unscrubbed, err := NewClaudeContent().WithoutPatternScrub().ReadSessionParts(context.Background(), root, records, []string{"r1"}, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	checkSuspectedRead(t, scrubbed, unscrubbed)
}

func TestCodexContentWithoutPatternScrubMasksOnlyListedValues(t *testing.T) {
	home := codexContentHome(t, codexContentInsert("lead", "t1", "u", 1, map[string]any{"type": "userMessage", "content": []any{map[string]any{"type": "text", "text": suspectedReadText()}}}))
	records := domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: "lead"}
	root := suspectedReadRoot(t)
	scrubbed, err := NewCodexContent(home).ReadSessionParts(context.Background(), root, records, []string{"t1/u"}, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	unscrubbed, err := NewCodexContent(home).WithoutPatternScrub().ReadSessionParts(context.Background(), root, records, []string{"t1/u"}, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	checkSuspectedRead(t, scrubbed, unscrubbed)
}
