package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// SuspectedSetting reads and sets secrets.suspected of the repository
// holding a folder.
type SuspectedSetting struct {
	Get func(cwd string) string
	// On turns it on; Off turns it off and says how many strings stay
	// masked, which it does not change. lost says that what was masked
	// before is not known any more, so that the step goes on.
	On  func(ctx context.Context, cwd string) error
	Off func(ctx context.Context, cwd string) (held int, lost bool, err error)
	// InUse reports whether strings are asked about or held masked.
	InUse func(cwd string) (bool, error)
}

// suspectedTerminal is where a person answers.
type suspectedTerminal struct {
	in  io.Reader
	out io.Writer
	// person says that a person can be there: standard input and output are
	// terminals and no coding agent started the command. A program can
	// imitate a terminal, so this is weaker than an answer in the tool's own
	// records.
	person bool
	// session is the Claude Code session whose agent runs the command, as
	// its CollectorSessionKey; empty for any other. The person answers in
	// its records.
	session string
	// place is where that session runs, which says what it can offer. What
	// counts is decided by the records.
	place domain.SuspectedAskPlace
	// codex says that the agent of a Codex session runs the command. Its
	// records do not show who answered, so none of them is read.
	codex bool
	// toAdd collects the codes the person said here to add to the team keys.
	toAdd *[]string
}

func terminalOf(in, out *os.File) suspectedTerminal {
	t := suspectedTerminal{in: in, out: out, person: IsTerminal(in) && IsTerminal(out) && !startedByAgent(os.Getenv)}
	t.session, t.place = agentSession(os.Getenv)
	t.codex = t.session == "" && os.Getenv("CODEX_THREAD_ID") != ""
	return t
}

// agentSession is the Claude Code session that runs the command, and where it
// runs.
func agentSession(getenv func(string) string) (session string, place domain.SuspectedAskPlace) {
	id := getenv("CLAUDE_CODE_SESSION_ID")
	if getenv("CLAUDECODE") == "" || !domain.ValidAnchoredSessionID(id) {
		return "", domain.SuspectedInApp
	}
	switch {
	case domain.SuspectedPersonAnswers(getenv("CLAUDE_CODE_ENTRYPOINT")):
		place = domain.SuspectedInTerminal
	case getenv("CLAUDE_CODE_REMOTE") == "true":
		place = domain.SuspectedInCloud
	}
	return domain.CollectorSessionKey(domain.ProviderClaude, id), place
}

// startedByAgent reports whether a coding agent's shell runs the command, as
// the variables say that Claude Code and Codex set for the commands they
// start.
func startedByAgent(getenv func(string) string) bool {
	return getenv("CLAUDECODE") != "" || getenv("CODEX_THREAD_ID") != "" || getenv("CODEX_SANDBOX") != ""
}

func configSecretsSuspected(ctx context.Context, c *Container, cwd, value string, set bool, t suspectedTerminal) error {
	if c == nil || c.SuspectedSetting == nil {
		return errors.New("secrets.suspected is unavailable")
	}
	setting := c.SuspectedSetting
	if set {
		switch value {
		case "ask":
			if err := setting.On(ctx, cwd); err != nil {
				return err
			}
		case "off", "default", "":
			if setting.Get(cwd) == "ask" && !t.person {
				return errors.New("secrets.suspected is turned off only in your own terminal: a coding agent must not upload unmasked what looks like a secret")
			}
			held, lost, err := setting.Off(ctx, cwd)
			if err != nil {
				return err
			}
			if lost {
				fmt.Fprintln(t.out, "What was masked before could not be read back, so text that looks like a secret goes on being masked and asked about. To end that, set secrets.suspected to ask, upload, answer, and then set it to off.")
			}
			if held > 0 {
				fmt.Fprintf(t.out, "Strings that stay masked as suspected secrets: %d. To upload one as written, say it is not a secret: cxt secrets suspected show <code>, or list the open ones with cxt secrets suspected.\n", held)
			}
		default:
			return fmt.Errorf("secrets.suspected must be ask|off: %q", value)
		}
	}
	switch setting.Get(cwd) {
	case "ask":
		fmt.Fprintln(t.out, "secrets.suspected = ask")
		if set {
			fmt.Fprintln(t.out, "Text that looks like a secret is uploaded masked from now on, until you say what it is: cxt secrets suspected. What was uploaded before is not looked through.")
		}
	case "unknown":
		return errors.New(".cxt/config could not be read")
	default:
		fmt.Fprintln(t.out, "secrets.suspected = off (default)")
	}
	return nil
}

// scrubOffNeedsAPerson keeps secrets.scrub off, which ends the step for
// suspected strings too, to a person's own terminal while the step is in use.
func scrubOffNeedsAPerson(c *Container, cwd, tier string) error {
	if tier != "off" || c == nil || c.SuspectedSetting == nil {
		return nil
	}
	if terminalOf(os.Stdin, os.Stdout).person {
		return nil
	}
	inUse, err := c.SuspectedSetting.InUse(cwd)
	if err != nil {
		return err
	}
	if inUse {
		return errors.New("secrets.scrub off would upload the strings masked as suspected secrets as written, so it is set only in your own terminal")
	}
	return nil
}

func runSecretsSuspected(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	if c == nil || c.Suspected == nil {
		return errors.New("session record reader unavailable")
	}
	t := terminalOf(os.Stdin, os.Stdout)
	var toAdd []string
	t.toAdd = &toAdd
	var released int
	var err error
	if len(parsed.positionals) == 3 && parsed.positionals[1] == "mask" {
		return maskSuspected(ctx, c, cwd, parsed.positionals[2], t)
	}
	if len(parsed.positionals) == 3 {
		released, err = showSuspected(ctx, c.Suspected, cwd, parsed.positionals[2], parsed.has("--reveal"), t)
	} else {
		if parsed.has("--scan-uploaded") {
			if err = scanUploaded(ctx, c.Suspected, cwd, t); err != nil {
				return err
			}
		}
		released, err = askSuspected(ctx, c.Suspected, cwd, t)
	}
	if len(toAdd) > 0 {
		if addErr := addSuspected(ctx, c, cwd, toAdd, t); err == nil {
			err = addErr
		}
	}
	if released > 0 {
		uploadAgain(c, cwd, t, "as you answered")
	}
	return err
}

// scanUploaded looks through what was uploaded before the setting was turned
// on, and says what it found.
func scanUploaded(ctx context.Context, questions inbound.SuspectedQuestions, cwd string, t suspectedTerminal) error {
	scan, err := questions.ScanUploaded(ctx, cwd)
	if err != nil {
		return err
	}
	fmt.Fprintf(t.out, "Sessions uploaded before that were looked through: %d.\n", scan.Read)
	if scan.Unread > 0 {
		fmt.Fprintf(t.out, "Sessions that could not be read: %d. Run it again later.\n", scan.Unread)
	}
	if scan.Gone > 0 {
		fmt.Fprintf(t.out, "Sessions whose records are no longer on this computer: %d. What was uploaded of them stays as it is.\n", scan.Gone)
	}
	if scan.Sent > 0 {
		fmt.Fprintf(t.out, "Strings that look like secrets and were uploaded as written: %d. (Some of them may have been masked: cxt after 0.6.1 masks most values that stand right after the name of a secret, as in DB_PASSWORD=…, but not all, nor the same value elsewhere. So treat each as sent.) Others may have read them, and masking them does not take that back: change every one that is a real key.\nNothing was uploaded or changed by looking. An answer below is what has the conversations uploaded again.\n", scan.Sent)
	}
	fmt.Fprintln(t.out)
	return nil
}

// uploadAgain has the conversations built again, or says how.
func uploadAgain(c *Container, cwd string, t suspectedTerminal, now string) {
	if wake := c.WakeSegmentCollector; wake != nil && remotecfg.SegmentsAuto(cwd) {
		wake(cwd)
		fmt.Fprintf(t.out, "The conversations that upload by themselves are built again in the background, now %s. For one you uploaded yourself, run cxt push.\n", now)
	} else {
		fmt.Fprintf(t.out, "Upload the conversations again, now %s: cxt push\n", now)
	}
}

func showSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd, code string, reveal bool, t suspectedTerminal) (released int, err error) {
	code, number := suspectedCode(code)
	if reveal && !t.person {
		return 0, errors.New("--reveal shows a string in full only in your own terminal")
	}
	if !reveal {
		list, err := takenSuspected(ctx, questions, cwd, code, t)
		if err != nil {
			return 0, err
		}
		for _, asked := range list.Asked {
			writeSuspectedAsked(t.out, asked, time.Local, time.Now())
		}
		if t.person && len(list.Asked) == 1 {
			released, err = answerSuspected(ctx, questions, cwd, list.Asked[0], bufio.NewReader(t.in), t)
		}
		if errors.Is(err, io.EOF) {
			err = nil
		}
		if err == nil && (t.session != "" || t.codex) {
			err = giveSuspected(ctx, questions, cwd, list, number, true, t)
		}
		return released, err
	}
	asked, values, err := questions.Reveal(ctx, cwd, code)
	if err != nil {
		return 0, err
	}
	for _, each := range asked.Strings {
		if number != 0 && each.Number != number {
			continue
		}
		value, ok := values[each.Number]
		if !ok {
			value = "(no longer in the records on this computer)"
		}
		fmt.Fprintf(t.out, "%s.%d  %s\n", asked.Code, each.Number, value)
	}
	return 0, nil
}

// suspectedCode reads a code as a person types it: S-7Q4K or s-7q4k.2.
func suspectedCode(typed string) (string, int) {
	code, rest, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(typed)), ".")
	number := 0
	if _, err := fmt.Sscanf(rest, "%d", &number); err != nil {
		number = 0
	}
	return code, number
}

// askSuspected prints the open questions and, in a person's terminal, takes
// the answers. It returns how many strings were said to be no secret.
func askSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd string, t suspectedTerminal) (int, error) {
	list, err := takenSuspected(ctx, questions, cwd, "", t)
	if err != nil {
		return 0, err
	}
	for _, ref := range list.ToAdd {
		fmt.Fprintf(t.out, "%s is masked but not in the team keys yet, as a person asked: cxt secrets add --suspected %s\n", ref, ref)
	}
	if len(list.Asked) == 0 {
		fmt.Fprintln(t.out, "No suspected secrets wait for an answer.")
		return 0, nil
	}
	released := 0
	var in *bufio.Reader
	if t.person {
		in = bufio.NewReader(t.in)
	}
	for index, asked := range list.Asked {
		if index > 0 {
			fmt.Fprintln(t.out)
		}
		writeSuspectedAsked(t.out, asked, time.Local, time.Now())
		if in == nil {
			continue
		}
		more, err := answerSuspected(ctx, questions, cwd, asked, in, t)
		released += more
		if errors.Is(err, io.EOF) {
			return released, nil
		}
		if err != nil {
			return released, err
		}
	}
	if left := list.Questions - len(list.Asked); left > 0 {
		fmt.Fprintf(t.out, "\n%d more questions: run cxt secrets suspected again once these are answered.\n", left)
	}
	if t.session != "" || t.codex {
		return released, giveSuspected(ctx, questions, cwd, list, 0, false, t)
	}
	if in == nil {
		fmt.Fprintf(t.out, "\n%d suspected strings wait for an answer and stay masked until then. Only a person answers, by running cxt secrets suspected in their own terminal; a coding agent must not answer for them.\n", list.Strings)
	}
	return released, nil
}

// takenSuspected lists questions after the answers already in the records of
// agent sessions are applied. A record that cannot be read stops no list.
func takenSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd, code string, t suspectedTerminal) (domain.SuspectedAskedList, error) {
	refused, _ := questions.Take(ctx, cwd)
	for _, each := range refused {
		if each.Session == t.session {
			fmt.Fprintf(t.out, "The answer \"%s\" about %s was not taken: %s. The string stays as it was, masked unless you said before that it is not a secret. %s\n\n", suspectedAnswerWords[each.Answer], each.Ref, suspectedDoubts[each.Why], suspectedElsewhere(t.place, each.Ref))
		}
	}
	return questions.Suspected(ctx, cwd, code)
}

var suspectedAnswerWords = map[domain.SuspectedAnswer]string{
	domain.SuspectedNotSecret: "Not a secret",
	domain.SuspectedTeamKey:   "Mask and add to team keys",
}

var suspectedDoubts = map[domain.SuspectedDoubt]string{
	domain.SuspectedNoTerminal: "outside a terminal the session's records do not show that a person gave it",
	domain.SuspectedAutomatic:  "the session's records do not show that a person gave it: a hook, a time limit or a program had a part in it",
	domain.SuspectedReworded:   "the question or its options were not exactly the ones cxt gave",
}

// suspectedElsewhere says how a person can say that ref is no secret when
// this session cannot take it.
func suspectedElsewhere(place domain.SuspectedAskPlace, ref string) string {
	if place == domain.SuspectedInCloud {
		return "In a cloud session it cannot be said that it is not a secret: that takes a session in a terminal of the person's own."
	}
	return "The person can say it in their own terminal, in this repository: " + domain.SuspectedCommand(ref)
}

// suspectedCardsAtOnce is how many questions Claude Code's question tool
// takes in one call.
const suspectedCardsAtOnce = 4

// giveSuspected prints the questions as the agent asks them and notes that
// they were given to its session. A session that could not be noted is given
// none: an answer would not count.
func giveSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd string, list domain.SuspectedAskedList, number int, each bool, t suspectedTerminal) error {
	var cards []domain.SuspectedCard
	for _, asked := range list.Asked {
		for _, card := range domain.SuspectedCards(asked, each, t.place) {
			if number == 0 || len(asked.Strings) == 1 || card.Ref == fmt.Sprintf("%s.%d", asked.Code, number) {
				cards = append(cards, card)
			}
		}
	}
	if len(cards) == 0 {
		return nil
	}
	if t.codex {
		return writeCodexCards(t.out, cards)
	}
	if err := questions.Give(ctx, cwd, t.session, cards); err != nil {
		fmt.Fprintln(t.out, "\nThe questions cannot be asked now: what cxt remembers about them could not be written. The strings stay as they are.")
		return err
	}
	fmt.Fprint(t.out, "\nFor the agent: ask the person now. Call AskUserQuestion once for each line below, with exactly that input:\n\n")
	if err := writeSuspectedCalls(t.out, cards, suspectedCardsAtOnce, false); err != nil {
		return err
	}
	fmt.Fprint(t.out, `
Without that tool, print each question with its options and ask the person to
type one option exactly, alone in a message. Do not answer for them or advise
"Not a secret". cxt reads the answer from this session's records; nothing else
is to be run. If they pick "Choose one by one", run: cxt secrets suspected show <code>
To only mask, as the person asks or if nobody is there: cxt secrets suspected mask <code>
`)
	if t.place == domain.SuspectedInTerminal {
		fmt.Fprint(t.out, `If they pick an option that adds to the team keys, run: cxt secrets add --suspected <code>
Never ask for the team passphrase in the conversation.
`)
	} else {
		fmt.Fprintf(t.out, `
"Not a secret" and adding to the team keys cannot be taken in this session. If
the person says either in any words, or picks "Decide …", tell them plainly in your next message: it was not
taken, and the string stays as it was: masked, unless they said before that it is not a secret. %s
`, suspectedElsewhere(t.place, "<code>"))
	}
	return nil
}

// writeSuspectedCalls prints cards as input of an agent's question tool, one
// line for each call of at most atOnce questions.
func writeSuspectedCalls(w io.Writer, cards []domain.SuspectedCard, atOnce int, codex bool) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	for from := 0; from < len(cards); from += atOnce {
		var questions []any
		for _, card := range cards[from:min(from+atOnce, len(cards))] {
			if codex {
				questions = append(questions, struct {
					ID       string                   `json:"id"`
					Header   string                   `json:"header"`
					Question string                   `json:"question"`
					Options  []domain.SuspectedOption `json:"options"`
				}{strings.ToLower(strings.NewReplacer("-", "_", ".", "_").Replace(card.Ref)), card.Ref, card.Question, card.Options})
				continue
			}
			questions = append(questions, struct {
				Question    string                   `json:"question"`
				Header      string                   `json:"header"`
				MultiSelect bool                     `json:"multiSelect"`
				Options     []domain.SuspectedOption `json:"options"`
			}{Question: card.Question, Header: card.Ref, Options: card.Options})
		}
		if err := encoder.Encode(struct {
			Questions []any `json:"questions"`
		}{questions}); err != nil {
			return err
		}
	}
	return nil
}

// codexCardsAtOnce is how many questions Codex's question tool takes in one
// call.
const codexCardsAtOnce = 3

// writeCodexCards prints the questions as the agent of a Codex session asks
// them. Any program that runs Codex can leave the record a person's answer
// leaves (docs/SUSPECTED_SECRETS.md, "Trust"), so nothing is noted and no
// answer is read: the agent records "mask", which it may do alone, and
// everything else takes the person's own terminal.
func writeCodexCards(w io.Writer, cards []domain.SuspectedCard) error {
	fmt.Fprint(w, "\nFor the agent: ask the person now. In Plan mode, call request_user_input once for each line below, with exactly that input:\n\n")
	if err := writeSuspectedCalls(w, cards, codexCardsAtOnce, true); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, `
In any other mode that tool is not available: print each question with its
options in a message and ask the person to choose one. Do not answer for them.
If they choose to mask, or nobody is there, run: cxt secrets suspected mask <code>
That writes in the repository's Git directory, so Codex may have to run it
outside its sandbox. Without it no answer is noted, and the strings stay as they are.

"Not a secret" and adding to the team keys cannot be taken in a Codex session. If
the person says either in any words, or picks "Decide …", tell them plainly in your next message: it was not
taken, and the string stays as it was: masked, unless they said before that it is not a secret. %s
`, suspectedElsewhere(domain.SuspectedInApp, "<code>"))
	return err
}

// maskSuspected answers a question with "mask on this computer only", which
// anyone may: it uploads nothing that was masked.
func maskSuspected(ctx context.Context, c *Container, cwd, typed string, t suspectedTerminal) error {
	code, number := suspectedCode(typed)
	masked, again, err := c.Suspected.Answer(ctx, cwd, code, number, domain.SuspectedMaskHere)
	if err != nil {
		if t.codex && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("not noted: %w\nThe strings stay as they are. Codex's sandbox keeps the Git directory read-only: to note the answer, ask to run this command outside the sandbox", err)
		}
		return err
	}
	fmt.Fprintf(t.out, "Strings of %s that are masked on this computer and not asked about again: %d.\n", code, masked)
	if again > 0 {
		fmt.Fprintf(t.out, "An earlier upload may hold %d of them as written: %s.\n", again, domain.SuspectedChangeWords(again))
		uploadAgain(c, cwd, t, "masked")
	}
	return nil
}

func writeSuspectedAsked(w io.Writer, asked domain.SuspectedAsked, zone *time.Location, now time.Time) {
	count := len(asked.Strings)
	if count == 1 {
		fmt.Fprintf(w, "1 suspected secret (%s)\n", asked.Code)
	} else {
		fmt.Fprintf(w, "%d suspected secrets from one source (%s)\n", count, asked.Code)
	}
	fmt.Fprintf(w, "Session: %s %s\n", asked.Session.Provider, asked.Session.SessionID)
	sent, maybe := asked.SentWords(), asked.MaybeSentWords()
	switch {
	case asked.Gone && sent != "":
		fmt.Fprintf(w, "The record that holds it is no longer on this computer. %s: %s.\n", strings.TrimSuffix(sent, "."), domain.SuspectedChangeWords(asked.SentCount()))
	case asked.Gone && asked.StaysMasked():
		fmt.Fprintln(w, "The record that holds it is no longer on this computer. It was uploaded masked and stays so.")
	case asked.Gone:
		fmt.Fprintln(w, "The record that holds it is no longer on this computer.")
	default:
		turn := "Before the first turn"
		if asked.Turn > 0 {
			turn = fmt.Sprintf("Turn %d", asked.Turn)
		}
		if at, err := time.Parse(time.RFC3339Nano, asked.At); err == nil {
			layout := "15:04"
			if at.In(zone).Format(time.DateOnly) != now.In(zone).Format(time.DateOnly) {
				layout = "2006-01-02 15:04"
			}
			turn += " · " + at.In(zone).Format(layout)
		}
		if asked.Prompt != "" {
			turn += ` · "` + asked.Prompt + `"`
		}
		fmt.Fprintln(w, turn)
		fmt.Fprintf(w, "Source: %s\n", asked.Source)
	}
	for _, each := range asked.Strings {
		context := each.Context
		if context == "" {
			context = each.Shown
		}
		line := ""
		if each.Line > 0 {
			line = fmt.Sprintf("line %d  ", each.Line)
		}
		label := ""
		if count > 1 {
			label = fmt.Sprintf("%s.%d  ", asked.Code, each.Number)
		}
		others := ""
		if each.Others == 1 {
			others = "; also in 1 other session"
		} else if each.Others > 1 {
			others = fmt.Sprintf("; also in %d other sessions", each.Others)
		}
		fmt.Fprintf(w, "  %s%s%s (%s, %d characters%s)\n", label, line, context, each.KindWord(), each.Length, others)
	}
	if asked.Gone {
		if maybe != "" {
			fmt.Fprintln(w, maybe)
		}
		return
	}
	defer func() {
		written := asked.SentCount()
		if written > 0 {
			fmt.Fprintf(w, "%s Once you answer that it is to be masked, the conversation is uploaded again so. Also %s.\n", sent, domain.SuspectedChangeWords(written))
		}
		if released := asked.ReleasedWords(); released != "" {
			fmt.Fprintln(w, released)
		}
		switch masked := asked.MaskedCount(); {
		case masked == count && count == 1:
			fmt.Fprintln(w, "It is masked in what is uploaded.")
		case masked == count:
			fmt.Fprintf(w, "All %d are masked in what is uploaded.\n", count)
		case masked > 0:
			fmt.Fprintln(w, "The rest is masked in what is uploaded.")
		}
		if maybe != "" {
			fmt.Fprintln(w, maybe)
		}
	}()
	commit := asked.Commit[:min(7, len(asked.Commit))]
	switch asked.Opens {
	case domain.SuspectedOpen:
		fmt.Fprintf(w, "Opens to the team: already open, in commit %s. Others read the masked text; \"not a secret\" would show them the string.\n", commit)
	case domain.SuspectedMayOpen:
		fmt.Fprintf(w, "Opens to the team: in commit %s, may open once pushed, or earlier if you show teammates what is not pushed yet\n", commit)
	default:
		fmt.Fprintln(w, "Opens to the team: not committed; only you read it until it is committed and pushed, unless you show teammates what is not pushed yet")
	}
}

// answerSuspected asks a person at a terminal about one question. It returns
// how many answers change what was uploaded, and io.EOF when the person is gone.
func answerSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd string, asked domain.SuspectedAsked, in *bufio.Reader, t suspectedTerminal) (int, error) {
	w, each := t.out, asked.Strings
	if len(each) > 1 {
		choice, err := chooseSuspected(ctx, in, w, "[t] Mask all and add to team keys  [m] Mask all on this computer only  [o] Choose one by one  [Enter] Later", "t", "m", "o")
		if err != nil {
			return 0, err
		}
		switch choice {
		case "":
			return 0, nil
		case "t":
			_, _, err := questions.Answer(ctx, cwd, asked.Code, 0, domain.SuspectedTeamKey)
			if err == nil && t.toAdd != nil {
				*t.toAdd = append(*t.toAdd, asked.Code)
			}
			return 0, err
		case "m":
			_, again, err := questions.Answer(ctx, cwd, asked.Code, 0, domain.SuspectedMaskHere)
			return again, err
		}
	}
	released := 0
	for _, one := range each {
		if len(each) > 1 {
			fmt.Fprintf(w, "%s.%d  %s\n", asked.Code, one.Number, one.Shown)
		}
		choice, err := chooseSuspected(ctx, in, w, "[t] Mask and add to team keys  [m] Mask on this computer only  [n] Not a secret  [Enter] Later", "t", "m", "n")
		if err != nil {
			return released, err
		}
		answer := domain.SuspectedMaskHere
		switch choice {
		case "":
			continue
		case "t":
			answer = domain.SuspectedTeamKey
		case "n":
			answer = domain.SuspectedNotSecret
		}
		_, again, err := questions.Answer(ctx, cwd, asked.Code, one.Number, answer)
		if err != nil {
			return released, err
		}
		if answer != domain.SuspectedTeamKey {
			released += again
		} else if t.toAdd != nil {
			*t.toAdd = append(*t.toAdd, fmt.Sprintf("%s.%d", asked.Code, one.Number))
		}
	}
	return released, nil
}

func chooseSuspected(ctx context.Context, in *bufio.Reader, w io.Writer, options string, choices ...string) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		fmt.Fprintf(w, "%s: ", options)
		line, err := in.ReadString('\n')
		typed := strings.ToLower(strings.TrimSpace(line))
		if err != nil {
			// A line that was not ended is no answer.
			fmt.Fprintln(w)
			return "", err
		}
		if typed == "" {
			return "", nil
		}
		for _, choice := range choices {
			if typed == choice {
				return choice, nil
			}
		}
	}
}
