package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type suspectedQuestionsFake struct {
	asked   []domain.SuspectedAsked
	answers []string
	given   []string
	giveErr error
	refused []domain.SuspectedRefusal
}

func (f *suspectedQuestionsFake) Suspected(_ context.Context, _, code string) (domain.SuspectedAskedList, error) {
	list := domain.SuspectedAskedList{Asked: f.asked, Questions: len(f.asked)}
	for _, asked := range f.asked {
		list.Strings += len(asked.Strings)
	}
	return list, nil
}

func (f *suspectedQuestionsFake) Reveal(context.Context, string, string) (domain.SuspectedAsked, map[int]string, error) {
	return f.asked[0], map[int]string{1: "in-full-one", 2: "in-full-two"}, nil
}

func (f *suspectedQuestionsFake) Answer(_ context.Context, _, code string, number int, answer domain.SuspectedAnswer) (answered, again int, err error) {
	f.answers = append(f.answers, fmt.Sprintf("%s.%d=%s", code, number, answer))
	for _, asked := range f.asked {
		for _, one := range asked.Strings {
			if asked.Code == code && (one.Number == number || number == 0 && one.Answer == "") {
				held := domain.SuspectedString{Answer: one.Answer, Sent: one.Sent, Released: one.Released}
				answered++
				if held.Answered(answer, "") {
					again++
				}
			}
		}
	}
	return answered, again, nil
}

func (f *suspectedQuestionsFake) Give(_ context.Context, _, session string, cards []domain.SuspectedCard) error {
	for _, card := range cards {
		f.given = append(f.given, session+" "+card.Ref)
	}
	return f.giveErr
}

func (f *suspectedQuestionsFake) Take(context.Context, string) ([]domain.SuspectedRefusal, error) {
	return f.refused, nil
}

func (f *suspectedQuestionsFake) ScanUploaded(context.Context, string) (domain.SuspectedScan, error) {
	return domain.SuspectedScan{}, nil
}

func suspectedAskedForTest() []domain.SuspectedAsked {
	return []domain.SuspectedAsked{
		{Code: "S-AAAA", Session: domain.SessionUploadKey{Provider: "claude", SessionID: "one"}, Turn: 12, At: "2031-01-02T14:32:09Z", Prompt: "check the deploy settings", Source: "output of `cat .env`",
			Opens: domain.SuspectedMayOpen, Commit: "a1b2c3d4e5f6",
			Strings: []domain.SuspectedAskedString{{Number: 1, Kind: "env_assignment", Length: 14, Shown: "●●●", Line: 2, Context: "DB_PASSWORD=●●●"},
				{Number: 2, Kind: "entropy_run", Length: 64, Shown: "Hq3m…0dLs", Line: 5, Context: "blob Hq3m…0dLs", Others: 2}}},
		{Code: "S-BBBB", Session: domain.SessionUploadKey{Provider: "claude", SessionID: "two"}, Gone: true, Strings: []domain.SuspectedAskedString{{Number: 1, Kind: "entropy_run", Length: 40, Shown: "●●●"}}},
	}
}

func TestSuspectedQuestionsAreAnsweredAtATerminal(t *testing.T) {
	for name, c := range map[string]struct {
		typed    string
		want     []string
		released int
	}{
		"later":                       {"\n\n", nil, 0},
		"mask all, then not a secret": {"m\nn\n", []string{"S-AAAA.0=mask", "S-BBBB.1=not_secret"}, 1},
		"one by one":                  {"O\nn\nm\n\n", []string{"S-AAAA.1=not_secret", "S-AAAA.2=mask"}, 1},
		"another word asks again":     {"n\nyes\nm\n\n", []string{"S-AAAA.0=mask"}, 0},
		"nobody there any more":       {"m", nil, 0},
	} {
		fake, out := &suspectedQuestionsFake{asked: suspectedAskedForTest()}, &bytes.Buffer{}
		released, err := askSuspected(context.Background(), fake, "/work", suspectedTerminal{in: strings.NewReader(c.typed), out: out, person: true})
		if err != nil || released != c.released || !reflect.DeepEqual(fake.answers, c.want) {
			t.Errorf("%s: %d released, %v, answers %v, want %v\n%s", name, released, err, fake.answers, c.want, out)
		}
	}
}

// Of the strings of a question that is said which was uploaded as written, and
// which an earlier upload may hold. Only an answer about one that was uploaded
// has the conversations uploaded again.
func TestASuspectedQuestionSaysWhatWasUploadedAsWritten(t *testing.T) {
	const (
		again = " Once you answer that it is to be masked, the conversation is uploaded again so. Also change it if it is a real key.\n"
		each  = " Once you answer that it is to be masked, the conversation is uploaded again so. Also change each one that is a real key.\n"
		may   = "An earlier upload may hold S-AAAA.1 as written: change it if it is a real key.\n"
	)
	for name, c := range map[string]struct {
		sent, maybe []int
		want, gone  string
		all, one    int
	}{
		"nothing":                {nil, nil, "All 2 are masked in what is uploaded.\n", "computer. It was uploaded masked and stays so.\n", 0, 0},
		"one may have been":      {nil, []int{1}, "All 2 are masked in what is uploaded.\n" + may, "computer. It was uploaded masked and stays so.\n", 0, 0},
		"one was, one may have":  {[]int{2}, []int{1, 2}, "S-AAAA.2 was uploaded as written before." + again + "The rest is masked in what is uploaded.\n" + may, "computer. S-AAAA.2 was uploaded as written before: change it if it is a real key.\n", 1, 0},
		"the one that is masked": {[]int{1}, nil, "S-AAAA.1 was uploaded as written before." + again + "The rest is masked in what is uploaded.\n", "computer. S-AAAA.1 was uploaded as written before: change it if it is a real key.\n", 1, 1},
		"both were":              {[]int{1, 2}, []int{1}, "This was uploaded as written before." + each, "computer. This was uploaded as written before: change each one that is a real key.\n", 2, 1},
	} {
		asked := suspectedAskedForTest()[0]
		for index := range asked.Strings {
			asked.Strings[index].Sent, asked.Strings[index].MaybeSent = slices.Contains(c.sent, index+1), slices.Contains(c.maybe, index+1)
		}
		out := &bytes.Buffer{}
		writeSuspectedAsked(out, asked, time.UTC, time.Now())
		if !strings.HasSuffix(out.String(), "may open once pushed, or earlier if you show teammates what is not pushed yet\n"+c.want) {
			t.Errorf("%s:\n%s", name, out)
		}
		gone := asked
		gone.Gone = true
		out.Reset()
		writeSuspectedAsked(out, gone, time.UTC, time.Now())
		if !strings.Contains(out.String(), c.gone) || strings.HasSuffix(out.String(), may) != strings.HasSuffix(c.want, may) {
			t.Errorf("%s, its record gone:\n%s", name, out)
		}
		for typed, want := range map[string]int{"m\n": c.all, "o\nm\n\n": c.one} {
			fake := &suspectedQuestionsFake{asked: []domain.SuspectedAsked{asked}}
			if released, err := askSuspected(context.Background(), fake, "/work", suspectedTerminal{in: strings.NewReader(typed), out: &bytes.Buffer{}, person: true}); err != nil || released != want {
				t.Errorf("%s, answered %q: %d to upload again, not %d, %v", name, typed, released, want, err)
			}
		}
	}
}

// A string answered "not a secret" is not said to be masked, and masking it
// after all has the conversations uploaded again.
func TestASuspectedQuestionSaysWhatIsUploadedAsAnswered(t *testing.T) {
	const gone = "The record that holds it is no longer on this computer."
	for name, c := range map[string]struct {
		released, sent []int
		before         bool // that answer was replaced since
		want, gone     string
		all, second    int
	}{
		"one of two":            {[]int{2}, nil, false, "S-AAAA.2 is uploaded as written, as you answered.\nThe rest is masked in what is uploaded.\n", gone + "\n", 0, 1},
		"one, the other before": {[]int{2}, []int{1}, false, "Also change it if it is a real key.\nS-AAAA.2 is uploaded as written, as you answered.\n", gone + " S-AAAA.1 was uploaded as written before: change it if it is a real key.\n", 1, 1},
		"both":                  {[]int{1, 2}, []int{2}, false, "yet\nThese are uploaded as written, as you answered.\n", gone + "\n", 0, 1},
		"one was":               {[]int{2}, nil, true, "All 2 are masked in what is uploaded.\nAn earlier upload may hold S-AAAA.2 as written: change it if it is a real key.\n", gone + "\n", 0, 0},
	} {
		asked := suspectedAskedForTest()[0]
		for index := range asked.Strings {
			one := &asked.Strings[index]
			one.Sent = slices.Contains(c.sent, index+1)
			if !slices.Contains(c.released, index+1) {
				continue
			}
			if one.Answer = domain.SuspectedNotSecret; c.before {
				one.Answer, one.Released, one.MaybeSent = domain.SuspectedMaskHere, true, true
			}
		}
		out := &bytes.Buffer{}
		writeSuspectedAsked(out, asked, time.UTC, time.Now())
		if !strings.HasSuffix(out.String(), c.want) {
			t.Errorf("%s:\n%s", name, out)
		}
		without := asked
		without.Gone = true
		out.Reset()
		writeSuspectedAsked(out, without, time.UTC, time.Now())
		if !strings.Contains(out.String(), c.gone) {
			t.Errorf("%s, its record gone:\n%s", name, out)
		}
		for typed, want := range map[string]int{"m\n": c.all, "o\n\nm\n": c.second} {
			fake := &suspectedQuestionsFake{asked: []domain.SuspectedAsked{asked}}
			if released, err := askSuspected(context.Background(), fake, "/work", suspectedTerminal{in: strings.NewReader(typed), out: &bytes.Buffer{}, person: true}); err != nil || released != want {
				t.Errorf("%s, answered %q: %d to upload again, not %d, %v", name, typed, released, want, err)
			}
		}
	}
}

// Without a person the list is printed and what stands on standard input is
// no answer.
func TestSuspectedQuestionsTakeNoAnswerWithoutAPerson(t *testing.T) {
	fake, out := &suspectedQuestionsFake{asked: suspectedAskedForTest()}, &bytes.Buffer{}
	terminal := suspectedTerminal{in: strings.NewReader("o\nn\nn\nn\n"), out: out}
	if _, err := askSuspected(context.Background(), fake, "/work", terminal); err != nil || fake.answers != nil {
		t.Fatalf("answers %v, %v", fake.answers, err)
	}
	for _, want := range []string{"2 suspected secrets from one source (S-AAAA)", `Turn 12 · `, `"check the deploy settings"`, "Source: output of `cat .env`",
		"  S-AAAA.1  line 2  DB_PASSWORD=●●● (assignment, 14 characters)", "(random-looking, 64 characters; also in 2 other sessions)", "in commit a1b2c3d, may open once pushed",
		"All 2 are masked", "1 suspected secret (S-BBBB)", "no longer on this computer", "3 suspected strings wait", "a coding agent must not answer"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if _, err := showSuspected(context.Background(), fake, "/work", "s-aaaa", true, terminal); err == nil || strings.Contains(out.String(), "in-full") {
		t.Fatalf("a string was shown in full without a person: %v", err)
	}
	terminal.person = true
	if _, err := showSuspected(context.Background(), fake, "/work", "s-aaaa.2", true, terminal); err != nil || strings.Contains(out.String(), "in-full-one") || !strings.Contains(out.String(), "S-AAAA.2  in-full-two") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestOneShownSuspectedQuestionIsAnsweredToo(t *testing.T) {
	fake := &suspectedQuestionsFake{asked: suspectedAskedForTest()[1:]}
	terminal := suspectedTerminal{in: strings.NewReader("n\n"), out: &bytes.Buffer{}, person: true}
	if released, err := showSuspected(context.Background(), fake, "/work", "S-BBBB", false, terminal); err != nil || released != 1 || !reflect.DeepEqual(fake.answers, []string{"S-BBBB.1=not_secret"}) {
		t.Fatalf("%d released, %v, %v", released, err, fake.answers)
	}
}

func TestACodingAgentIsNoPerson(t *testing.T) {
	for _, name := range []string{"CLAUDECODE", "CODEX_THREAD_ID", "CODEX_SANDBOX"} {
		if !startedByAgent(func(asked string) string { return map[string]string{name: "1"}[asked] }) {
			t.Errorf("%s is not taken for an agent's", name)
		}
	}
	if startedByAgent(func(string) string { return "" }) {
		t.Error("a plain shell is taken for an agent's")
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	if terminal := terminalOf(read, write); terminal.person {
		t.Error("a pipe is taken for a terminal")
	}
}

func TestSecretsSuspectedIsTurnedOffByAPersonOnly(t *testing.T) {
	value, held, lost := "", 0, false
	inUse, inUseErr := true, error(nil)
	c := &Container{SuspectedSetting: &SuspectedSetting{
		Get:   func(string) string { return value },
		On:    func(context.Context, string) error { value = "ask"; return nil },
		Off:   func(context.Context, string) (int, bool, error) { value = ""; return held, lost, nil },
		InUse: func(string) (bool, error) { return inUse, inUseErr },
	}}
	out := &bytes.Buffer{}
	set := func(to string, person bool) error {
		out.Reset()
		return configSecretsSuspected(context.Background(), c, "/work", to, true, suspectedTerminal{out: out, person: person})
	}
	if err := set("ask", false); err != nil || value != "ask" || !strings.Contains(out.String(), "secrets.suspected = ask") {
		t.Fatalf("%v %q\n%s", err, value, out)
	}
	if err := set("off", false); err == nil || value != "ask" {
		t.Fatalf("an agent turned it off: %v %q", err, value)
	}
	held = 3
	if err := set("off", true); err != nil || value != "" || !strings.Contains(out.String(), "stay masked as suspected secrets: 3.") {
		t.Fatalf("%v %q\n%s", err, value, out)
	}
	lost = true
	if err := set("default", true); err != nil || !strings.Contains(out.String(), "goes on being masked") {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := set("yes", true); err == nil {
		t.Fatal("another value was taken")
	}
	// The tests run without a terminal, as an agent does.
	if err := scrubOffNeedsAPerson(c, "/work", "off"); err == nil {
		t.Error("the scrub is turned off without a person")
	}
	if err := scrubOffNeedsAPerson(c, "/work", "strict"); err != nil {
		t.Error(err)
	}
	inUse = false
	if err := scrubOffNeedsAPerson(c, "/work", "off"); err != nil {
		t.Error(err)
	}
	inUseErr = errors.New("unreadable")
	if err := scrubOffNeedsAPerson(c, "/work", "off"); err == nil {
		t.Error("an unreadable state lets the scrub be turned off")
	}
}

func TestSuspectedTurnsOfTodayGiveTheHourOnly(t *testing.T) {
	asked := suspectedAskedForTest()[0]
	out := &bytes.Buffer{}
	writeSuspectedAsked(out, asked, time.UTC, time.Date(2031, 1, 2, 20, 0, 0, 0, time.UTC))
	if !strings.Contains(out.String(), "Turn 12 · 14:32 · ") {
		t.Error(out)
	}
	out.Reset()
	writeSuspectedAsked(out, asked, time.UTC, time.Date(2031, 1, 5, 20, 0, 0, 0, time.UTC))
	if !strings.Contains(out.String(), "Turn 12 · 2031-01-02 14:32 · ") {
		t.Error(out)
	}
}

func TestAnAgentIsGivenTheQuestionsToAsk(t *testing.T) {
	asked := suspectedAskedForTest()
	for index := range asked {
		asked[index].Total = len(asked[index].Strings)
	}
	fake, out := &suspectedQuestionsFake{asked: asked, refused: []domain.SuspectedRefusal{{Session: "claude/s", Ref: "S-ZZZZ", Why: domain.SuspectedReworded}, {Session: "claude/other", Ref: "S-YYYY", Why: domain.SuspectedReworded}}}, &bytes.Buffer{}
	terminal := suspectedTerminal{in: strings.NewReader("n\nn\n"), out: out, session: "claude/s", place: domain.SuspectedInTerminal}
	if _, err := askSuspected(context.Background(), fake, "/work", terminal); err != nil {
		t.Fatal(err)
	}
	// A string whose record is gone is asked about in no conversation.
	if !reflect.DeepEqual(fake.given, []string{"claude/s S-AAAA"}) || fake.answers != nil {
		t.Errorf("given %v, answers %v", fake.given, fake.answers)
	}
	for _, want := range []string{`about S-ZZZZ was not taken: the question or its options were not exactly`, `{"questions":[{"question":"2 suspected secrets from one source (S-AAAA): line 2 DB_PASSWORD=●●● (assignment, 14 characters); line 5 blob`,
		`"label":"Choose one by one S-AAAA"`, "Do not answer for them", "cxt secrets suspected mask <code>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "S-YYYY") {
		t.Error("another session's answer is reported")
	}
	// Shown alone, each string has its own question; .2 asks about that one.
	fake.asked, fake.given = asked[:1], nil
	if _, err := showSuspected(context.Background(), fake, "/work", "s-aaaa.2", false, terminal); err != nil || !reflect.DeepEqual(fake.given, []string{"claude/s S-AAAA.2"}) {
		t.Errorf("given %v, %v", fake.given, err)
	}
	// What could not be noted is not given: its answer would not count.
	out.Reset()
	fake.giveErr = errors.New("locked")
	if _, err := askSuspected(context.Background(), fake, "/work", terminal); err == nil || strings.Contains(out.String(), `{"questions"`) {
		t.Errorf("%v:\n%s", err, out)
	}
	fake.answers = nil
	if err := maskSuspected(context.Background(), &Container{Suspected: fake}, "/work", "s-aaaa.2", terminal); err != nil || !reflect.DeepEqual(fake.answers, []string{"S-AAAA.2=mask"}) {
		t.Errorf("answers %v, %v", fake.answers, err)
	}
}

// In Codex nothing is noted, since no answer in its records counts, and what
// a person has to say is not offered.
func TestACodexAgentIsGivenTheQuestionsToAsk(t *testing.T) {
	var asked []domain.SuspectedAsked
	for _, code := range []string{"S-AAAA", "S-BBBB", "S-CCCC", "S-DDDD"} {
		asked = append(asked, domain.SuspectedAsked{Code: code, Total: 2, Source: "output of `env`", Strings: []domain.SuspectedAskedString{{Number: 2, Kind: "entropy_run", Length: 40, Shown: "abcd…wxyz"}}})
	}
	fake, out := &suspectedQuestionsFake{asked: asked, giveErr: errors.New("read-only")}, &bytes.Buffer{}
	terminal := suspectedTerminal{in: strings.NewReader("n\n"), out: out, codex: true}
	if _, err := askSuspected(context.Background(), fake, "/work", terminal); err != nil {
		t.Fatal(err)
	}
	if fake.given != nil || fake.answers != nil {
		t.Errorf("given %v, answers %v", fake.given, fake.answers)
	}
	type call struct {
		Questions []struct {
			ID, Header, Question string
			Options              []domain.SuspectedOption
		}
	}
	var calls []call
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "{") {
			var one call
			decoder := json.NewDecoder(strings.NewReader(line))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&one); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, one)
		}
	}
	if len(calls) != 2 || len(calls[0].Questions) != 3 || len(calls[1].Questions) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	first := calls[0].Questions[0]
	if first.ID != "s_aaaa_2" || first.Header != "S-AAAA.2" || len(first.Options) != 2 || first.Options[0].Label != "Mask on this computer only S-AAAA.2" || first.Options[1].Label != "Decide in a terminal S-AAAA.2" {
		t.Errorf("%+v", first)
	}
	for _, want := range []string{"request_user_input", "cxt secrets suspected mask <code>", "Do not answer for them", "cxt secrets suspected show <code>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), `"Not a secret S-`) || strings.Contains(out.String(), "AskUserQuestion") {
		t.Error(out)
	}
}

func TestTheAgentSessionIsReadFromTheEnvironment(t *testing.T) {
	const id = "0a0a0a0a-0000-4000-8000-000000000001"
	for name, c := range map[string]struct {
		env     map[string]string
		session string
		place   domain.SuspectedAskPlace
	}{
		"in a terminal":  {map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": id, "CLAUDE_CODE_ENTRYPOINT": "cli"}, "claude/" + id, domain.SuspectedInTerminal},
		"in an app":      {map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": id, "CLAUDE_CODE_ENTRYPOINT": "claude-desktop"}, "claude/" + id, domain.SuspectedInApp},
		"in the cloud":   {map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": id, "CLAUDE_CODE_ENTRYPOINT": "remote_desktop", "CLAUDE_CODE_REMOTE": "true"}, "claude/" + id, domain.SuspectedInCloud},
		"nothing said":   {map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": id}, "claude/" + id, domain.SuspectedInApp},
		"no agent":       {map[string]string{"CLAUDE_CODE_SESSION_ID": id}, "", domain.SuspectedInApp},
		"no session":     {map[string]string{"CLAUDECODE": "1"}, "", domain.SuspectedInApp},
		"no name at all": {map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": "../x"}, "", domain.SuspectedInApp},
	} {
		if session, place := agentSession(func(key string) string { return c.env[key] }); session != c.session || place != c.place {
			t.Errorf("%s: %q %v", name, session, place)
		}
	}
}
