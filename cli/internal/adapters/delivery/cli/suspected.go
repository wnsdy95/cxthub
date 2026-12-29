package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// suspectedKindNames are the words the count prints for each kind.
var suspectedKindNames = map[string]string{
	"env_assignment":    "secret-named NAME=value",
	"config_assignment": "settings-style assignment",
	"entropy_run":       "random-looking string",
	"total":             "total",
}

// SuspectedCountArgs says whether args, what follows `cxt secrets`, ask for
// the count of suspected secrets, and with which options. They are read as the
// command reads them: a passphrase "suspected" is no subcommand.
func SuspectedCountArgs(args []string) (count, asJSON, timings bool) {
	parsed, help, err := parseCommand("secrets", args)
	if err != nil || help || parsed.first() != "suspected" {
		return false, false, false
	}
	return parsed.has("--count"), parsed.has("--json"), parsed.has("--timings")
}

// RunSecretsSuspectedCount prints how many strings that look like secrets the
// repository's sessions hold, and how many each filter leaves. It prints
// counts only: no string, part of one, hash or context.
func RunSecretsSuspectedCount(ctx context.Context, counter inbound.SuspectedCounter, cwd string, asJSON bool, w io.Writer) error {
	if counter == nil {
		return fmt.Errorf("session record reader unavailable")
	}
	count, err := counter.CountSuspected(ctx, cwd)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(w).Encode(count)
	}
	writeSuspectedCount(w, count)
	return nil
}

// suspectedSourceNames and suspectedShapeNames are the words the count
// prints for each place a string was seen in and each shape.
var suspectedSourceNames = map[string]string{
	"user_prompt":    "a person's message",
	"agent_text":     "the agent's own text",
	"file_write":     "a file the agent wrote",
	"command_output": "a command's output",
	"file_read":      "a file the agent read",
	"other_tool":     "another tool's input or output",
	"other":          "elsewhere",
}

var suspectedShapeNames = map[string]string{
	"key_prefix": "begins like a service key",
	"word_parts": "words between separators",
	"unbroken":   "no _ or - (base64, hash)",
	"other":      "other",
}

func suspectedName(names map[string]string, name string) string {
	if word := names[name]; word != "" {
		return word
	}
	return name
}

func writeSuspectedCount(w io.Writer, count domain.SuspectedCount) {
	fmt.Fprintln(w, "Strings that look like secrets in this repository's sessions")
	fmt.Fprintln(w, "Read from the records coding agents left on this computer. Nothing was written or uploaded, and no string is shown.")
	tier := count.Tier
	if tier == "" {
		tier = "standard"
	}
	fmt.Fprintf(w, "sessions read: %d", count.Sessions)
	if count.Unread > 0 {
		fmt.Fprintf(w, " · not read: %d", count.Unread)
	}
	fmt.Fprintf(w, " · secrets.scrub: %s\n\n", tier)
	fmt.Fprintf(w, "%-26s %6s %9s %7s %10s %6s %8s %7s %6s %8s\n", "kind", "found", "sessions", "paths", "stand-ins", "names", "tracked", "listed", "left", "left in")
	for _, kind := range append(append([]domain.SuspectedKindCount{}, count.Kinds...), count.Total) {
		fmt.Fprintf(w, "%-26s %6d %9d %7d %10d %6d %8d %7d %6d %8d\n", suspectedName(suspectedKindNames, kind.Kind), kind.Found, kind.Sessions,
			kind.Found-kind.AfterPathLike, kind.AfterPathLike-kind.AfterPlaceholder, kind.AfterPlaceholder-kind.AfterWords, kind.AfterWords-kind.AfterTracked,
			kind.AfterTracked-kind.AfterRegistered, kind.AfterRegistered, kind.RemainingSessions)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "found: distinct strings, and the sessions that hold them. paths, stand-ins (such as <your-key>")
	fmt.Fprintln(w, "or xxxx), names (random-looking, but made of words, as a test's name, or a digest such as")
	fmt.Fprintln(w, "sha512-… with its algorithm's name) and tracked (in a file the")
	fmt.Fprintln(w, "repository tracks at HEAD): how many each filter leaves out, in that order; listed: values")
	fmt.Fprintln(w, ".cxtsecrets lists. left: what `cxt config secrets.suspected ask` would ask about, and left in:")
	fmt.Fprintln(w, "the sessions that hold it.")
	if tier != "off" {
		fmt.Fprintln(w, "Of the first two kinds, cxt masks most by default where they follow the name of a secret;")
		fmt.Fprintln(w, "asked about, they are masked wherever they stand, and you can say that one is no secret.")
	}
	for _, left := range count.Left {
		if len(left.ByShape) == 0 && len(left.BySource) == 0 {
			continue
		}
		fmt.Fprintf(w, "\nWhat is left of %s, by\n", suspectedName(suspectedKindNames, left.Kind))
		if len(left.ByShape) > 0 {
			fmt.Fprintf(w, "  %-34s %6s %8s\n", "shape", "left", "left in")
			for _, bucket := range left.ByShape {
				fmt.Fprintf(w, "  %-34s %6d %8d\n", suspectedName(suspectedShapeNames, bucket.Name), bucket.Count, bucket.Sessions)
			}
		}
		fmt.Fprintf(w, "  %-34s %6s %8s\n", "where it was first seen", "left", "left in")
		for _, bucket := range left.BySource {
			fmt.Fprintf(w, "  %-34s %6d %8d\n", suspectedName(suspectedSourceNames, bucket.Name), bucket.Count, bucket.Sessions)
		}
	}
}

// SuspectedTimings adds up how long each step of the count took, for
// --timings. It keeps step names, durations and counts only.
type SuspectedTimings struct {
	mu      sync.Mutex
	started time.Time
	order   []string
	took    map[string]time.Duration
	count   map[string]int
	times   map[string]int
}

// NewSuspectedTimings starts the clock of the whole run.
func NewSuspectedTimings() *SuspectedTimings {
	return &SuspectedTimings{started: time.Now(), took: map[string]time.Duration{}, count: map[string]int{}, times: map[string]int{}}
}

// Add counts one run of a step.
func (t *SuspectedTimings) Add(step string, took time.Duration, count int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, seen := t.took[step]; !seen {
		t.order = append(t.order, step)
	}
	t.took[step] += took
	t.count[step] += count
	t.times[step]++
}

// Write prints each step in the order it first ran, then the whole run.
func (t *SuspectedTimings) Write(w io.Writer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, step := range t.order {
		runs := ""
		if t.times[step] > 1 {
			runs = fmt.Sprintf(", %d runs", t.times[step])
		}
		fmt.Fprintf(w, "timing: %-42s %8.3f s  (%d%s)\n", step, t.took[step].Seconds(), t.count[step], runs)
	}
	fmt.Fprintf(w, "timing: %-42s %8.3f s\n", "whole run", time.Since(t.started).Seconds())
}
