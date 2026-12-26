package sessionrecords

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

const suspectedMark = "«redacted:suspected»"

// suspectedValue makes a synthetic value of n characters from seed.
func suspectedValue(seed string, n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	sum := domain.Fingerprint([]string{"synthetic", seed})
	var b strings.Builder
	for b.Len() < n {
		for i := 0; i+1 < len(sum) && b.Len() < n; i += 2 {
			b.WriteByte(alphabet[(int(sum[i])*31+int(sum[i+1])*7+i)%len(alphabet)])
		}
		sum = domain.Fingerprint([]string{sum})
	}
	return "Q7a" + b.String()[3:]
}

type suspectedFixture struct {
	t     *testing.T
	repo  string
	dir   string
	files *capture.SuspectedFiles
	opt   capture.ScrubOptions
}

func newSuspectedFixture(t *testing.T) *suspectedFixture {
	t.Helper()
	f := &suspectedFixture{t: t, repo: t.TempDir(), dir: t.TempDir(), files: capture.NewSuspectedFiles(), opt: capture.ScrubOptions{Suspected: capture.SuspectedAsk}}
	f.git("init", "-b", "main")
	load, store := capture.LoadScrubOptions, capture.SuspectedStrings
	t.Cleanup(func() { capture.LoadScrubOptions, capture.SuspectedStrings = load, store })
	capture.LoadScrubOptions = func(string) capture.ScrubOptions { return f.opt }
	capture.SuspectedStrings = f.files
	return f
}

// anotherProcess names the repository in another way, for which this process
// knows no string: they are read back as by a run that starts.
func (f *suspectedFixture) anotherProcess() { f.repo += string(filepath.Separator) + "." }

func (f *suspectedFixture) git(args ...string) {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.repo, "-c", "user.name=cxt test", "-c", "user.email=cxt@example.test", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// session writes a session of messages r0, r1 … and returns its records and
// their identifiers.
func (f *suspectedFixture) session(id string, texts ...string) (domain.SessionRecordRanges, []string) {
	f.t.Helper()
	path := filepath.Join(f.dir, id+".jsonl")
	var raw strings.Builder
	var ids []string
	for index, text := range texts {
		record := fmt.Sprintf("%s-r%d", id, index)
		line, err := json.Marshal(map[string]any{"type": "user", "uuid": record, "sessionId": id, "timestamp": fmt.Sprintf("2031-01-02T03:00:%02d.000Z", index), "message": map[string]any{"content": text}})
		if err != nil {
			f.t.Fatal(err)
		}
		raw.Write(append(line, '\n'))
		ids = append(ids, record)
	}
	if err := os.WriteFile(path, []byte(raw.String()), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: id, Source: path, Ranges: [][]string{ids}}, ids
}

func (f *suspectedFixture) read(reader *ClaudeContent, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) domain.SessionPartsRead {
	f.t.Helper()
	read, err := reader.ReadSessionParts(context.Background(), f.repo, records, ids, from)
	if err != nil || len(read.Missing) > 0 {
		f.t.Fatalf("missing %v, %v", read.Missing, err)
	}
	return read
}

func suspectedJSON(t *testing.T, parts []domain.SessionPartRead) string {
	t.Helper()
	raw, err := json.Marshal(domain.SessionPartsConversation(parts))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// nowhere fails when a file of the repository holds one of the values.
func (f *suspectedFixture) nowhere(values ...string) {
	f.t.Helper()
	_ = filepath.WalkDir(f.repo, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, _ := os.ReadFile(path)
		for _, value := range values {
			if strings.Contains(string(raw), value) {
				f.t.Errorf("%s holds a value", filepath.Base(path))
			}
		}
		return nil
	})
}

func (f *suspectedFixture) state() domain.SuspectedState {
	f.t.Helper()
	state, _, err := f.files.Load(f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

func (f *suspectedFixture) answer(value string, answer domain.SuspectedAnswer) {
	f.t.Helper()
	err := f.files.Update(f.repo, func(state *domain.SuspectedState) error {
		held := state.String(state.Of(value))
		if held == nil {
			return fmt.Errorf("the value was not asked about")
		}
		held.Answer = answer
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

// Each kind is masked wherever it stands, in the record it was found in and
// in any other; the filters and the standard scrub do what they do; and the
// questions hold no value.
func TestSuspectedStringsAreMaskedEverywhereAndAskedAboutOnce(t *testing.T) {
	f := newSuspectedFixture(t)
	env, setting, run := suspectedValue("env", 24), suspectedValue("setting", 18), suspectedValue("run", 48)
	tracked, listed, known := suspectedValue("tracked", 44), suspectedValue("listed", 26), "gh"+"p_"+suspectedValue("github", 36)
	name := "TestSessionKeeps" + "EverySegmentOnce_WhenTheServerAnswersLate2"
	if err := os.WriteFile(filepath.Join(f.repo, "lock.txt"), []byte("integrity "+tracked+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git("add", "lock.txt")
	f.git("commit", "-m", "lock")
	if err := os.WriteFile(filepath.Join(f.repo, ".cxtsecrets"), []byte(listed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	records, ids := f.session("s", "the bare "+setting+" before it is known",
		"export SERVICE_"+"TOKEN="+env+"\ndb:\n  pass"+"word: "+setting,
		"blob "+run+", again "+env+"x",
		"lock "+tracked+" listed "+listed+" known "+known+" test "+name+" mount "+run[:16]+"/"+run[16:32]+"/"+run[32:]+"Zz9")
	out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
	for _, value := range []string{env, setting, run, listed, known} {
		if strings.Contains(out, value) {
			t.Errorf("a value is uploaded:\n%s", out)
		}
	}
	for _, kept := range []string{tracked, name, run[:16] + "/" + run[16:32]} {
		if !strings.Contains(out, kept) {
			t.Errorf("%d characters are masked that are no suspected string", len(kept))
		}
	}
	if got := strings.Count(out, suspectedMark); got != 5 {
		t.Errorf("%d marks, want 5:\n%s", got, out)
	}
	state := f.state()
	if len(state.Questions) != 2 || len(state.Questions[0].Strings) != 2 || len(state.Questions[1].Strings) != 1 || state.Open() != 3 || len(state.Passed) != 1 {
		t.Fatalf("state = %+v", state)
	}
	// The same records and answers give the same document, and ask nothing.
	if again := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts); again != out {
		t.Errorf("the second read differs:\n%s\n%s", out, again)
	}
	if !reflect.DeepEqual(f.state(), state) {
		t.Error("the second read changed the state")
	}
	// The tracked file is gone at HEAD; the document is still the same.
	f.git("rm", "-q", "lock.txt")
	f.git("commit", "-m", "no lock")
	if again := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts); again != out {
		t.Error("the document changed with HEAD")
	}
	if err := os.Remove(filepath.Join(f.repo, ".cxtsecrets")); err != nil {
		t.Fatal(err)
	}
	f.nowhere(env, setting, run)
}

// A string said to be no secret goes up as written, the fingerprint changes
// once for any number of answers, and the others stay masked.
func TestAReleasedSuspectedStringIsUploadedAsWritten(t *testing.T) {
	for _, tier := range []capture.ScrubTier{capture.ScrubStandard, capture.ScrubStrict} {
		f := newSuspectedFixture(t)
		f.opt.Tier = tier
		one, two, three := suspectedValue("one", 44), suspectedValue("two", 44), suspectedValue("three", 20)
		f.opt.Suspected = ""
		off, err := capture.ScrubPolicyFingerprint(f.repo)
		if err != nil {
			t.Fatal(err)
		}
		f.opt.Suspected = capture.SuspectedAsk
		records, ids := f.session("s", one+" and "+two, "API_"+"TOKEN="+three+" "+one)
		f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{})
		asked, err := capture.ScrubPolicyFingerprint(f.repo)
		if err != nil || asked != off {
			t.Fatalf("%s: the questions changed the fingerprint: %v", tier, err)
		}
		f.answer(one, domain.SuspectedNotSecret)
		f.answer(three, domain.SuspectedMaskHere)
		first, _ := capture.ScrubPolicyFingerprint(f.repo)
		out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
		if first == off || strings.Count(out, one) != 2 || strings.Contains(out, two) || strings.Contains(out, three) || strings.Count(out, suspectedMark) != 2 {
			t.Fatalf("%s: after the answer:\n%s", tier, out)
		}
	}
}

// Off, a conversation is what ScrubDoc makes of it, no state is written, and
// nothing is asked.
func TestSuspectedStepOffChangesNothing(t *testing.T) {
	f := newSuspectedFixture(t)
	f.opt.Suspected = ""
	value := suspectedValue("off", 48)
	records, ids := f.session("s", "blob "+value)
	read := f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{})
	if out := suspectedJSON(t, read.Parts); !strings.Contains(out, value) || read.Suspected != "" || read.Again {
		t.Fatalf("read = %+v", read)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".git", "cxt")); !os.IsNotExist(err) {
		t.Fatalf("a state was written: %v", err)
	}
}

// Turned off after strings were masked, those stay masked, in this process
// and in one that knows none of them, and new ones are not asked about.
func TestSuspectedStringsStayMaskedOnceTheSettingIsOff(t *testing.T) {
	f := newSuspectedFixture(t)
	held, fresh := suspectedValue("held-"+t.Name(), 24), suspectedValue("fresh-"+t.Name(), 48)
	records, ids := f.session("s", "API_"+"TOKEN="+held)
	f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{})
	for _, setting := range []string{"", capture.SuspectedOff} {
		f.anotherProcess()
		f.opt.Suspected = setting
		later, laterIDs := f.session("later", "it was "+held+", and "+fresh)
		out := suspectedJSON(t, f.read(NewClaudeContent(), later, laterIDs, domain.SessionPartResume{}).Parts)
		if strings.Contains(out, held) || !strings.Contains(out, fresh) {
			t.Fatalf("setting %q:\n%s", setting, out)
		}
	}
	// The state is lost: what was held is not known, so everything that
	// looks like a secret is masked again.
	path := filepath.Join(f.repo, ".git", "cxt", "suspected-v1.json")
	f.anotherProcess()
	for _, broken := range []string{"", "{\"version\":1", "[]"} {
		if broken == "" {
			_ = os.Remove(path)
		} else if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
		if strings.Contains(out, held) {
			t.Fatalf("with the state %q a held string is uploaded", broken)
		}
	}
	if !f.state().Asking {
		t.Fatal("a new state after a broken one does not keep asking")
	}
}

// A state that cannot be read or changed holds the conversation back; it is
// never uploaded with less masked.
func TestSuspectedStateThatCannotBeUsedHoldsTheConversation(t *testing.T) {
	f := newSuspectedFixture(t)
	value := suspectedValue("locked", 48)
	records, ids := f.session("s", value)
	dir := filepath.Join(f.repo, ".git", "cxt")
	cases := map[string]func(){
		"a folder in its place": func() { _ = os.MkdirAll(filepath.Join(dir, "suspected-v1.json"), 0o700) },
		"a newer version": func() {
			_ = os.MkdirAll(dir, 0o700)
			_ = os.WriteFile(filepath.Join(dir, "suspected-v1.json"), []byte(`{"version":9}`), 0o600)
		},
		"a file in the folder's place": func() { _ = os.WriteFile(dir, nil, 0o600) },
	}
	for name, spoil := range cases {
		_ = os.RemoveAll(dir)
		spoil()
		read, err := NewClaudeContent().ReadSessionParts(context.Background(), f.repo, records, ids, domain.SessionPartResume{})
		if err == nil || len(read.Parts) != 0 || strings.Contains(err.Error(), value) {
			t.Errorf("%s: %d parts, %v", name, len(read.Parts), err)
		}
	}
}

// Going on from sealed parts gives the parts of a whole read; a string that
// stands in one of them as written has the session read again from its start.
func TestSuspectedStringsInPartsSealedBefore(t *testing.T) {
	f := newSuspectedFixture(t)
	bare, other := suspectedValue("bare", 24), suspectedValue("other", 48)
	pad := strings.Repeat("plain words ", 40)
	texts := []string{pad + bare, pad + "nothing here", pad + other, pad, "TOKEN_" + "SECRET=" + bare, pad}
	reader := NewClaudeContent()
	reader.partBytes = 400
	after := func(read domain.SessionPartsRead, kept int) (domain.SessionPartResume, int) {
		from, held := claudePartsAfter(read, kept)
		from.Suspected = read.Suspected
		return from, held
	}
	// The first four records: other is asked about, bare is not known.
	records, ids := f.session("s", texts...)
	early := f.read(reader, records, ids[:4], domain.SessionPartResume{})
	if out := suspectedJSON(t, early.Parts); !strings.Contains(out, bare) || strings.Contains(out, other) {
		t.Fatalf("early:\n%s", out)
	}
	from, held := after(early, 3)
	if read := f.read(reader, records, ids[held:], from); !read.Again || len(read.Parts) != 0 {
		t.Fatalf("a string in a sealed part does not ask for the whole session: %+v", read)
	}
	whole := f.read(reader, records, ids, domain.SessionPartResume{})
	if out := suspectedJSON(t, whole.Parts); strings.Contains(out, bare) || strings.Contains(out, other) {
		t.Fatalf("whole:\n%s", out)
	}
	for kept := 1; kept < len(whole.Parts); kept++ {
		from, held := after(whole, kept)
		read := f.read(reader, records, ids[held:], from)
		if read.Again || read.Suspected != whole.Suspected || !reflect.DeepEqual(read.Parts, whole.Parts[kept:]) {
			t.Fatalf("after %d parts the read differs (again %v)", kept, read.Again)
		}
	}
	// Parts sealed without the step, or with a state that is lost, are read
	// again too.
	from, held = after(whole, 1)
	for _, note := range []string{"", "0123456789abcdef." + domain.Fingerprint(nil)} {
		from.Suspected = note
		if !f.read(reader, records, ids[held:], from).Again {
			t.Errorf("note %q: the sealed parts are taken as looked through", note)
		}
	}
}

// What was uploaded before the setting was turned on is not looked through,
// but a string met since is masked there as well.
func TestSuspectedStringsUploadedBeforeAreNotAskedAbout(t *testing.T) {
	f := newSuspectedFixture(t)
	old, both := suspectedValue("old", 48), suspectedValue("both", 24)
	f.opt.Suspected = ""
	if err := capture.TurnSuspectedOn(f.repo, map[string]string{"claude/s": "2031-01-02T03:00:01.000Z"}); err != nil {
		t.Fatal(err)
	}
	f.opt.Suspected = capture.SuspectedAsk
	records, ids := f.session("s", old, "bare "+both, "API_"+"KEY="+both)
	out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
	if !strings.Contains(out, old) || strings.Contains(out, both) || f.state().Open() != 1 {
		t.Fatalf("open %d:\n%s", f.state().Open(), out)
	}
}

// The marks of the first time speak of a session the later ones do not name, as
// when its copy on this computer was deleted in between.
func TestTheKeptMarksSpeakOfASessionTheNewOnesDoNotName(t *testing.T) {
	f := newSuspectedFixture(t)
	turnOn := func(uploaded map[string]string) {
		t.Helper()
		f.opt.Suspected = ""
		if err := capture.TurnSuspectedOn(f.repo, uploaded); err != nil {
			t.Fatal(err)
		}
		f.opt.Suspected = capture.SuspectedAsk
	}
	known, fresh := suspectedValue("kept known", 44), suspectedValue("kept fresh", 44)
	turnOn(map[string]string{"claude/s": "2031-01-02T03:00:01.000Z"})
	records, ids := f.session("o", "of another session: "+known)
	f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{})
	turnOn(nil)
	records, ids = f.session("s", "plain "+known, "nothing", "goes on: "+fresh)
	f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{})
	state := f.state()
	held, met := state.String(state.Of(known)), state.String(state.Of(fresh))
	if held == nil || !held.MaybeSent || held.Sent {
		t.Errorf("of the string known since the first time: %+v", held)
	}
	if met == nil || met.MaybeSent || met.Sent {
		t.Errorf("of the new string: %+v", met)
	}
}

// With the setting turned off and on again, a string goes on being masked: what
// was uploaded in between does not hold it as written, and nothing is said of an
// earlier upload. That is said of a string the uploads before it was asked about
// may hold, whichever time the setting was turned on after them.
func TestTurnedOffAndOnAStringKeepsWhatWasUploadedBefore(t *testing.T) {
	f := newSuspectedFixture(t)
	value := func(name string) string { return suspectedValue("again "+name, 44) }
	texts := []string{"plain " + value("A"), "nothing", "of the first time: " + value("A") + " " + value("C") + " " + value("F")}
	mark := func(second int) string { return fmt.Sprintf("2031-01-02T03:00:%02d.000Z", second) }
	turnOn := func(uploaded map[string]string) {
		t.Helper()
		f.opt.Suspected = ""
		if err := capture.TurnSuspectedOn(f.repo, uploaded); err != nil {
			t.Fatal(err)
		}
		f.opt.Suspected = capture.SuspectedAsk
	}
	read := func(id string, texts ...string) string {
		t.Helper()
		records, ids := f.session(id, texts...)
		return suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
	}
	says := func(when string, want map[string]string) {
		t.Helper()
		state := f.state()
		for name, mark := range want {
			got := "not known"
			if held := state.String(state.Of(value(name))); held != nil {
				got = map[bool]string{true: "maybe", false: ""}[held.MaybeSent]
				if held.Sent {
					got = "sent"
				}
			}
			if got != mark {
				t.Errorf("%s, of %s: %q, not %q", when, name, got, mark)
			}
		}
	}

	turnOn(map[string]string{"claude/s": mark(1), "claude/o": mark(0)})
	read("s", texts...)
	says("the first time", map[string]string{"A": "maybe", "C": "", "F": ""})

	// Off, the strings asked about stay masked, and a new one is not.
	f.opt.Suspected = ""
	texts = append(texts, "while it is off: "+value("C")+" "+value("D"))
	if out := read("s", texts...); strings.Contains(out, value("C")) || !strings.Contains(out, value("D")) {
		t.Fatalf("off:\n%s", out)
	}
	turnOn(map[string]string{"claude/s": mark(3), "claude/o": mark(0), "claude/p": mark(0)})
	texts = append(texts, "of the second time: "+value("C")+" "+value("D")+" "+value("G"))
	read("s", texts...)
	// Another session was uploaded before the first time, and holds one of them.
	other := "plain " + value("F")
	read("o", other)
	says("the second time", map[string]string{"A": "maybe", "C": "", "D": "maybe", "F": "maybe"})
	scan := func() {
		t.Helper()
		if err := capture.ScanSuspectedUploaded(f.repo); err != nil {
			t.Fatal(err)
		}
		read("s", texts...)
		read("o", other)
	}
	scan()
	says("the second time, looked through", map[string]string{"A": "sent", "C": "", "D": "sent", "F": "sent"})

	f.opt.Suspected = ""
	texts = append(texts, "off once more: "+value("D")+" "+value("E"))
	read("s", texts...)
	turnOn(map[string]string{"claude/s": mark(5), "claude/o": mark(0), "claude/p": mark(0)})
	texts = append(texts, "of the third time: "+value("C")+" "+value("E"))
	read("s", texts...)
	says("the third time", map[string]string{"A": "sent", "C": "", "D": "sent", "E": "maybe", "F": "sent", "G": ""})
	// A session first uploaded between the first time and the second.
	read("p", "plain "+value("G"))
	says("the third time, in another session", map[string]string{"C": "", "E": "maybe", "G": "sent"})

	scan()
	says("the third time, looked through", map[string]string{"A": "sent", "C": "", "D": "sent", "E": "sent", "F": "sent", "G": "sent"})
}

// The time of what was uploaded before the setting was turned on says nothing
// about the messages of a converted Codex thread: cxt up to 0.6.0 could leave
// them out as copies of another thread's. They are looked through, and the
// thread's other records are not.
func TestAConvertedCodexThreadIsLookedThroughWhole(t *testing.T) {
	f := newSuspectedFixture(t)
	message := func(turn, id string, ordinal int, text string) string {
		return codexContentInsert("lead", turn, id, ordinal, map[string]any{"type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}})
	}
	missed, plain, sent, late := suspectedValue("converted missed", 44), "nothing here", suspectedValue("converted sent", 44), suspectedValue("converted late", 44)
	home := codexContentHome(t, message("rollout-2", "item-1", 1, "DB_"+"PASSWORD="+missed)+message("rollout-4", "item-2", 2, plain)+
		message("turn-b", "m1", 3, "API_"+"KEY="+sent)+message("turn-b", "m2", 4, "API_"+"KEY="+late))
	thread := domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: "lead"}
	ids := []string{"rollout-2/item-1", "rollout-4/item-2", "turn-b/m1", "turn-b/m2"}
	read := func(partBytes int) string {
		t.Helper()
		reader := NewCodexContent(home)
		if partBytes > 0 {
			reader.partBytes = partBytes
		}
		out, err := reader.ReadSessionParts(context.Background(), f.repo, thread, ids, domain.SessionPartResume{})
		if err != nil || len(out.Missing) > 0 {
			t.Fatalf("missing %v, %v", out.Missing, err)
		}
		if partBytes > 0 && len(out.Parts) != len(ids) {
			t.Fatalf("%d parts", len(out.Parts))
		}
		return suspectedJSON(t, out.Parts)
	}

	f.opt.Suspected = ""
	if out := read(0); !strings.Contains(out, missed) || !strings.Contains(out, sent) || !strings.Contains(out, late) {
		t.Fatalf("masked with the setting off:\n%s", out)
	}
	// The last upload before ended with turn-b/m1.
	if err := capture.TurnSuspectedOn(f.repo, map[string]string{"codex/lead": time.UnixMilli(1003).UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	f.opt.Suspected = capture.SuspectedAsk
	for _, partBytes := range []int{0, 1} {
		out := read(partBytes)
		if strings.Contains(out, missed) || !strings.Contains(out, sent) || strings.Contains(out, late) || strings.Count(out, suspectedMark) != 2 {
			t.Errorf("parts of %d bytes:\n%s", partBytes, out)
		}
	}
	state := f.state()
	if held := state.String(state.Of(missed)); state.Open() != 2 || held == nil || held.Places[0].Record != "rollout-2/item-1" {
		t.Errorf("%d questions, %+v", state.Open(), held)
	}
}

// A string met in one tool's session is masked in the other's, by a process
// that has to read it back.
func TestSuspectedStringsAreKnownAcrossToolsAndProcesses(t *testing.T) {
	f := newSuspectedFixture(t)
	value, fromCodex := suspectedValue("cross-"+t.Name(), 24), suspectedValue("codex-"+t.Name(), 24)
	home := codexContentHome(t,
		codexContentInsert("lead", "t1", "u", 1, map[string]any{"type": "userMessage", "content": []any{map[string]any{"type": "text", "text": "the plain " + value}}})+
			codexContentInsert("lead", "t1", "c", 2, map[string]any{"type": "commandExecution", "command": "cat .env", "cwd": "/work/app", "aggregatedOutput": "DB_" + "PASSWORD=" + fromCodex, "exitCode": 0, "status": "completed"}))
	thread := domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: "lead"}
	records, ids := f.session("s", "API_"+"TOKEN="+value, "then "+fromCodex)
	readers := func() (*ClaudeContent, *CodexContent) {
		claude, codex := NewClaudeContent(), NewCodexContent(home)
		return claude.LearningFrom(codex), codex.LearningFrom(claude)
	}
	claude, _ := readers()
	f.read(claude, records, ids, domain.SessionPartResume{})
	f.anotherProcess()
	_, codex := readers()
	read, err := codex.ReadSessionParts(context.Background(), f.repo, thread, []string{"t1/u", "t1/c"}, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	if out := suspectedJSON(t, read.Parts); strings.Contains(out, value) || strings.Contains(out, fromCodex) || strings.Count(out, suspectedMark) != 2 {
		t.Fatalf("codex:\n%s", out)
	}
	f.anotherProcess()
	claude, _ = readers()
	if out := suspectedJSON(t, f.read(claude, records, ids, domain.SessionPartResume{}).Parts); strings.Contains(out, value) || strings.Contains(out, fromCodex) {
		t.Fatalf("claude:\n%s", out)
	}
	if open := f.state().Open(); open != 2 {
		t.Fatalf("%d questions", open)
	}
}

// A value cut by a tool's output limit is another string: the piece is asked
// about itself where it still looks like a secret, and nothing of the whole
// value is left beside it.
func TestACutSuspectedValueIsMaskedToo(t *testing.T) {
	f := newSuspectedFixture(t)
	value := suspectedValue("cut", 60)
	records, ids := f.session("s", "API_"+"TOKEN="+value, "API_"+"TOKEN="+value[:20]+"\n… truncated …", value+value[:30])
	out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
	for at := 0; at+12 <= len(value); at++ {
		if strings.Contains(out, value[at:at+12]) {
			t.Fatalf("a piece is left:\n%s", out)
		}
	}
}

// Several uploads and answers at once lose no question.
func TestSuspectedStateIsSharedByRunsAtTheSameTime(t *testing.T) {
	f := newSuspectedFixture(t)
	var sessions []domain.SessionRecordRanges
	var idsOf [][]string
	for index := range 12 {
		records, ids := f.session(fmt.Sprintf("s%d", index), "API_"+"TOKEN="+suspectedValue(fmt.Sprint("at once ", index), 24), "API_"+"TOKEN="+suspectedValue("shared", 24))
		sessions, idsOf = append(sessions, records), append(idsOf, ids)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(sessions))
	for index := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[index] = NewClaudeContent().ReadSessionParts(context.Background(), f.repo, sessions[index], idsOf[index], domain.SessionPartResume{})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if state := f.state(); state.Open() != 13 {
		t.Fatalf("%d strings are asked about, want 13", state.Open())
	}
}

// A digest of a dependency that is in no tracked file yet goes up as written
// and is not asked about. One an earlier cxt asked about stays masked until a
// person answers.
func TestASuspectedStepLeavesDigestsWithTheirAlgorithm(t *testing.T) {
	digest := func(seed string) string {
		for {
			sum := sha512.Sum512([]byte("synthetic " + seed))
			// Two slashes would make it a path, which is not asked about.
			if value := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); strings.Count(value, "/") < 2 {
				return value
			}
			seed += "."
		}
	}
	fresh, asked, key := digest("one"), digest("two"), suspectedValue("run", 48)
	for _, value := range []string{fresh, asked} {
		found := map[string]capture.SuspectedKind{}
		capture.FindSuspected(value, found)
		if found[value] != capture.SuspectedEntropy || capture.SuspectedPath(capture.SuspectedEntropy, value) {
			t.Fatal("the digest would not reach the filter")
		}
	}
	f := newSuspectedFixture(t)
	if err := f.files.Update(f.repo, func(state *domain.SuspectedState) error {
		state.Questions = []domain.SuspectedQuestion{{Code: "S-AAAA", Session: "claude/s", Record: "s-r1", Strings: []domain.SuspectedString{{Number: 1, HMAC: state.Of(asked), Kind: string(capture.SuspectedEntropy), Length: len(asked),
			Places: []domain.SuspectedPlace{{Provider: domain.ProviderClaude, SessionID: "s", Record: "s-r1"}}}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	records, ids := f.session("s", `"integrity": "`+fresh+`"`, `"integrity": "`+asked+`"`, "blob "+key)
	out := suspectedJSON(t, f.read(NewClaudeContent(), records, ids, domain.SessionPartResume{}).Parts)
	if !strings.Contains(out, fresh) || strings.Contains(out, asked) || strings.Contains(out, key) || strings.Count(out, suspectedMark) != 2 {
		t.Error("the new digest is masked, or the one asked about or the key is not")
	}
	if open := f.state().Open(); open != 2 {
		t.Errorf("%d strings are asked about, want the earlier digest and the key", open)
	}
}
