package sessionrecords

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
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

// The count reads the settings a fixed number of times, however many records
// a session holds.
func TestLookingReadsTheSettingsOnceForAnyNumberOfRecords(t *testing.T) {
	defer func(load func(string) capture.ScrubOptions) { capture.LoadScrubOptions = load }(capture.LoadScrubOptions)
	var reads atomic.Int64
	capture.LoadScrubOptions = func(string) capture.ScrubOptions { reads.Add(1); return capture.ScrubOptions{} }
	root := suspectedReadRoot(t)
	ctx := context.Background()
	claude := func(records int) int64 {
		file := filepath.Join(t.TempDir(), "session-1.jsonl")
		lines, ids := []string{claudeContentLine(t, "user", "listed", suspectedReadText())}, []string{"listed"}
		for number := range records {
			ids = append(ids, "r"+strconv.Itoa(number))
			lines = append(lines, claudeContentLine(t, "user", ids[number+1], "nothing"))
		}
		writeClaudeContent(t, file, lines...)
		before := reads.Load()
		index := NewClaudeLineIndex()
		index.LookAs(root)
		readClaudeFileAtOnce(file, nil, index)
		session := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: file}
		if _, read, err := NewClaudeContent().WithoutPatternScrub().WithLineIndex(index).SuspectedIn(ctx, root, session, ids); err != nil || !read {
			t.Fatal(read, err)
		}
		return reads.Load() - before
	}
	codex := func(records int) int64 {
		var rows []string
		var ids []string
		for number := range records {
			id := "u" + strconv.Itoa(number)
			ids = append(ids, "t1/"+id)
			rows = append(rows, codexContentInsert("lead", "t1", id, number+1, map[string]any{"type": "userMessage", "content": []any{map[string]any{"type": "text", "text": "nothing"}}}))
		}
		home := codexContentHome(t, strings.Join(rows, "\n"))
		before := reads.Load()
		if _, err := NewCodexContent(home).WithoutPatternScrub().ReadSessionParts(ctx, root, domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: "lead"}, ids, domain.SessionPartResume{}); err != nil {
			t.Fatal(err)
		}
		return reads.Load() - before
	}
	for name, count := range map[string]func(int) int64{"claude": claude, "codex": codex} {
		few, many := count(3), count(90)
		if few != many || few == 0 {
			t.Errorf("%s: the settings were read %d times for few records, %d for many", name, few, many)
		}
	}
}
