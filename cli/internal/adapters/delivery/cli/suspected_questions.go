package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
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
	// answers says that answers can be given here.
	answers bool
}

func terminalOf(in, out *os.File) suspectedTerminal {
	t := suspectedTerminal{in: in, out: out, person: IsTerminal(in) && IsTerminal(out) && !startedByAgent(os.Getenv)}
	// The questions are not tried in a Windows console yet.
	t.answers = t.person && runtime.GOOS != "windows"
	return t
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
	var released int
	var err error
	if len(parsed.positionals) == 3 {
		released, err = showSuspected(ctx, c.Suspected, cwd, parsed.positionals[2], parsed.has("--reveal"), t)
	} else {
		released, err = askSuspected(ctx, c.Suspected, cwd, t)
	}
	if released > 0 {
		wake := c.WakeSegmentCollector
		if wake != nil && remotecfg.SegmentsAuto(cwd) {
			wake(cwd)
			fmt.Fprintln(t.out, "The conversations that upload by themselves are built again in the background, now with what is not a secret as written. For one you uploaded yourself, run cxt push.")
		} else {
			fmt.Fprintln(t.out, "Upload the conversations again, now with what is not a secret as written: cxt push")
		}
	}
	return err
}

func showSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd, code string, reveal bool, t suspectedTerminal) (released int, err error) {
	code, number := suspectedCode(code)
	if reveal && !t.person {
		return 0, errors.New("--reveal shows a string in full only in your own terminal")
	}
	if !reveal {
		list, err := questions.Suspected(ctx, cwd, code)
		if err != nil {
			return 0, err
		}
		for _, asked := range list.Asked {
			writeSuspectedAsked(t.out, asked, time.Local, time.Now())
		}
		if t.answers && len(list.Asked) == 1 {
			released, err = answerSuspected(ctx, questions, cwd, list.Asked[0], bufio.NewReader(t.in), t.out)
		}
		if errors.Is(err, io.EOF) {
			err = nil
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
	list, err := questions.Suspected(ctx, cwd, "")
	if err != nil {
		return 0, err
	}
	if len(list.Asked) == 0 {
		fmt.Fprintln(t.out, "No suspected secrets wait for an answer.")
		return 0, nil
	}
	released := 0
	var in *bufio.Reader
	if t.answers {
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
		more, err := answerSuspected(ctx, questions, cwd, asked, in, t.out)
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
	if in == nil {
		fmt.Fprintf(t.out, "\n%d suspected strings wait for an answer and stay masked until then. ", list.Strings)
		if runtime.GOOS == "windows" {
			fmt.Fprintln(t.out, "Answers cannot be given on Windows yet.")
		} else {
			fmt.Fprintln(t.out, "Only a person answers, by running cxt secrets suspected in their own terminal; a coding agent must not answer for them.")
		}
	}
	return released, nil
}

var suspectedAskedKinds = map[string]string{"env_assignment": "assignment", "config_assignment": "assignment", "entropy_run": "random-looking"}

func writeSuspectedAsked(w io.Writer, asked domain.SuspectedAsked, zone *time.Location, now time.Time) {
	count := len(asked.Strings)
	if count == 1 {
		fmt.Fprintf(w, "1 suspected secret (%s)\n", asked.Code)
	} else {
		fmt.Fprintf(w, "%d suspected secrets from one source (%s)\n", count, asked.Code)
	}
	fmt.Fprintf(w, "Session: %s %s\n", asked.Session.Provider, asked.Session.SessionID)
	if asked.Gone {
		fmt.Fprintln(w, "The record that holds it is no longer on this computer. It was uploaded masked and stays so.")
	} else {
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
		fmt.Fprintf(w, "  %s%s%s (%s, %d characters%s)\n", label, line, context, suspectedName(suspectedAskedKinds, each.Kind), each.Length, others)
	}
	if asked.Gone {
		return
	}
	defer func() {
		if count == 1 {
			fmt.Fprintln(w, "It is masked in what is uploaded.")
		} else {
			fmt.Fprintf(w, "All %d are masked in what is uploaded.\n", count)
		}
	}()
	commit := asked.Commit[:min(7, len(asked.Commit))]
	switch asked.Opens {
	case domain.SuspectedOpen:
		fmt.Fprintf(w, "Opens to the team: already open, in commit %s. Others read the masked text; \"not a secret\" would show them the string.\n", commit)
	case domain.SuspectedMayOpen:
		fmt.Fprintf(w, "Opens to the team: in commit %s, may open once pushed\n", commit)
	default:
		fmt.Fprintln(w, "Opens to the team: not committed; only you read it until it is committed and pushed")
	}
}

// answerSuspected asks a person at a terminal about one question. It returns
// how many strings are no secret, and io.EOF when the person is gone.
func answerSuspected(ctx context.Context, questions inbound.SuspectedQuestions, cwd string, asked domain.SuspectedAsked, in *bufio.Reader, w io.Writer) (int, error) {
	each := asked.Strings
	if len(each) > 1 {
		choice, err := chooseSuspected(ctx, in, w, "[m] Mask all on this computer only  [o] Choose one by one  [Enter] Later", "m", "o")
		if err != nil {
			return 0, err
		}
		switch choice {
		case "":
			return 0, nil
		case "m":
			_, err := questions.Answer(ctx, cwd, asked.Code, 0, domain.SuspectedMaskHere)
			return 0, err
		}
	}
	released := 0
	for _, one := range each {
		if len(each) > 1 {
			fmt.Fprintf(w, "%s.%d  %s\n", asked.Code, one.Number, one.Shown)
		}
		choice, err := chooseSuspected(ctx, in, w, "[m] Mask on this computer only  [n] Not a secret  [Enter] Later", "m", "n")
		if err != nil {
			return released, err
		}
		answer := domain.SuspectedMaskHere
		switch choice {
		case "":
			continue
		case "n":
			answer = domain.SuspectedNotSecret
		}
		if _, err := questions.Answer(ctx, cwd, asked.Code, one.Number, answer); err != nil {
			return released, err
		}
		if answer == domain.SuspectedNotSecret {
			released++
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
