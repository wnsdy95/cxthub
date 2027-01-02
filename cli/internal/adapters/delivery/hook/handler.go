// Package hook contains the handler of `cxt hook`, which the agent tools run
// at the events of a session.
//
// Usage: cxt hook --provider <claude|codex> --event <Name>[@user]
//
// What an event does:
//
//	SessionStart, UserPromptSubmit: give the session the most recent
//	    summaries along the branch its folder is on, once for each branch it
//	    comes to; SessionStart also gives a short note on the CXTHub MCP
//	    tools, and both say in one line when strings masked as suspected
//	    secrets wait for the person's answer (cxt secrets suspected), and
//	    when the automatic uploads have failed for hours
//	Stop, SessionEnd: wake the collector that reads the tools' own session
//	    records and Git
//
// The end of a turn is the one moment an agent hook wakes the collector. A
// commit and a push usually happen in the middle of a turn, and Git has no
// hook after a push: the Git hooks wake the collector while the turn is still
// being written, and the end of the turn lets it read the rest. Nothing is
// recorded between the end of a turn and the next prompt, so the start of a
// session and a prompt wake nothing.
//
// A hook carries no data to the server and decides nothing: what a session
// said and did is read from the tool's records, whether or not a hook ran.
//
// Where the hook runs: in a set-up repository it acts for that repository;
// a hook that runs in every folder (Codex's, and the user-level Claude Code
// entry, --event <Name>@user) acts there only when the repository is listed
// in ~/.cxt/repositories.json with its origin. In any other folder (a
// session started above a clone, as in a folder of projects or a cloud
// container's home folder) it acts for the listed repositories under that
// folder, at most eight, and the one holding it: it wakes the collector of
// each, and gives a summary only when the folder is in no Git repository
// and holds that one repository and no other. Claude Code runs the
// user-level and the project's entry for one event; the user-level one
// steps aside where the project's runs, and a summary is given by the
// first hook to claim it (see WithOnce).
//
// Safety contract:
//   - Always exit 0 (errors reported only to stderr — cmd/cxt hook branch ensures)
//   - Terminate within 10 seconds (hooks.json timeout:10) — double defense with 8-second context timeout
//   - Never write to the tool's own files
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// Handler is the hook event handler.
type Handler struct {
	// summaries gives a session the most recent summaries along its branch.
	summaries inbound.BranchSummaries
	// wakeCollector starts the detached session report collector at the end
	// of a turn and of a session. A hook only wakes it; the collector reads
	// what the tools recorded.
	wakeCollector func(string)
	// summariesFor gives the summaries for a repository other than the one
	// the hook runs in, for a session started in a folder above it.
	summariesFor func(repo string) inbound.BranchSummaries
	// repositories finds the listed repositories a hook in a folder that is
	// not itself one acts for: those under it, and the one holding it
	// (WithRepositories). othersUnder says whether the folder holds a Git
	// repository other than one of them. listed says whether the set-up
	// repository holding a folder is listed with its origin: a hook from
	// the user-level settings or from Codex, which run in every folder,
	// acts only for a listed one.
	repositories func(ctx context.Context, cwd string) (under []string, holder string)
	othersUnder  func(ctx context.Context, cwd, repo string) bool
	listed       func(ctx context.Context, cwd string) bool
	// claim says whether this hook is the first to act on this input of
	// this event; projectHook whether the project's own entry runs too.
	claim       func(ctx context.Context, provider, event string, input []byte) bool
	projectHook func(provider, event string) bool
	noteRun     func(provider string)
	// adopt starts the detached connection of a Git checkout where cxt is
	// not set up, when its Git origin belongs to a CXTHub repository.
	adopt func(worktree string)
	// notice takes, once, what a session in a checkout cxt just connected
	// is told about it; pending holds it until it is written.
	notice  func(worktree string) string
	pending string
	// titleNote is what this run also says of a cloud session's title.
	titleNote []string
	// gave says that what was pending was written.
	gave bool
	// lines are what a session is told besides the summary.
	lines []Line
	// user says the hook runs from the user-level settings (--event <Name>@user).
	user   bool
	stdin  io.Reader // for testing. nil means os.Stdin (no read from terminal)
	stdout io.Writer // for testing. nil means os.Stdout (additionalContext JSON emission channel)
}

// FromUserSettings marks the hook as run from the user-level settings
// (`--event <Name>@user`): it steps aside where the project's own entry runs for
// the same event.
func (h *Handler) FromUserSettings() *Handler {
	h.user = true
	return h
}

// WithRepositories makes a hook in a folder that is not itself a set-up
// repository act for the listed repositories under it and the one holding
// it, and makes a hook from the user-level settings or from Codex act only
// for a listed repository. summariesFor reads a repository's summaries.
func (h *Handler) WithRepositories(repositories func(ctx context.Context, cwd string) ([]string, string), othersUnder func(ctx context.Context, cwd, repo string) bool, listed func(ctx context.Context, cwd string) bool, summariesFor func(repo string) inbound.BranchSummaries) *Handler {
	h.repositories, h.othersUnder, h.listed, h.summariesFor = repositories, othersUnder, listed, summariesFor
	return h
}

// WithOnce makes only one of the hooks run for the same event act: claim
// is taken by the first, and projectHook says, for a hook from the
// user-level settings, that the project's entry runs too. noteRun
// remembers that a tool ran a hook.
func (h *Handler) WithOnce(claim func(ctx context.Context, provider, event string, input []byte) bool, projectHook func(provider, event string) bool, noteRun func(provider string)) *Handler {
	h.claim, h.projectHook, h.noteRun = claim, projectHook, noteRun
	return h
}

// WithAdopt makes a hook in a Git checkout where cxt is not set up start
// the detached adoption of that checkout (cxt git-hook adopt). The hook
// itself only starts it; the checkout is connected, if at all, for the next
// event.
// notice gives, once, what the first session in a checkout cxt connected
// is told: which CXTHub repository and how to keep a checkout out.
func (h *Handler) WithAdopt(adopt func(worktree string), notice func(worktree string) string) *Handler {
	h.adopt, h.notice = adopt, notice
	return h
}

// Line gives one line for the person that the start of a session and a prompt
// tell the session, empty when there is nothing to say, and told, called once
// the line was written.
type Line func(ctx context.Context, provider domain.ProviderKind, cwd, sessionID string, start bool) (line string, told func())

// WithLines makes the start of a session and a prompt give these lines, in
// their order: that strings masked as suspected secrets wait for the person's
// answer, and that the automatic uploads fail.
func (h *Handler) WithLines(lines ...Line) *Handler {
	h.lines = lines
	return h
}

// NewHandler creates a Handler.
func NewHandler() *Handler {
	return &Handler{}
}

// WithSegmentCollector makes the end of a turn and the end of a session wake
// the session report collector.
func (h *Handler) WithSegmentCollector(wake func(string)) *Handler {
	h.wakeCollector = wake
	return h
}

// hookPayload contains the known keys from provider hook stdin JSON.
type hookPayload struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	// Source says how a session starts (startup, resume, clear, compact), and
	// Title is the title it has by then.
	Source string `json:"source,omitempty"`
	Title  string `json:"session_title,omitempty"`
}

// readPayload attempts best-effort parsing of stdin JSON. If not from a terminal (not a pipe),
// it reads only known keys even if the schema differs — failure results in an empty payload (fallback), not an error.
// It also returns what was read, which names this run of the event.
func (h *Handler) readPayload() (hookPayload, []byte) {
	var p hookPayload
	r := h.stdin
	if r == nil {
		fi, err := os.Stdin.Stat()
		if err != nil || fi.Mode()&os.ModeCharDevice != 0 {
			return p, nil
		}
		r = os.Stdin
	}
	b, err := io.ReadAll(io.LimitReader(r, 256<<10))
	if err != nil {
		return p, nil
	}
	_ = json.Unmarshal(b, &p)
	return p, b
}

// Run handles hook events. Unknown events are no-op (fail-open).
// Return errors are reported only to stderr by the caller (cmd/cxt) and exit 0 is maintained.
func (h *Handler) Run(provider domain.ProviderKind, event string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return h.run(ctx, provider, event)
}

// fanOutLimit bounds how many repositories a hook in a folder above them
// acts for, and fanOutWait how long it looks for them, inside the hook's
// time limit.
const (
	fanOutLimit = 8
	fanOutWait  = 3 * time.Second
)

func (h *Handler) run(ctx context.Context, provider domain.ProviderKind, event string) error {
	p, input := h.readPayload()
	cwd := p.Cwd
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	switch event {
	case "SessionStart", "UserPromptSubmit", "Stop", "SessionEnd":
	default:
		return nil
	}
	h.titleNote = cloudTitleLines(provider, event, p, os.Getenv)
	// Claude Code runs the user-level and the project-level entry for the
	// same event. Where the project's entry runs, the user-level one steps
	// aside; the claim below covers what this cannot see.
	if h.user && h.projectHook != nil && h.projectHook(string(provider), event) {
		return nil
	}
	// Codex hooks and the user-level Claude Code hooks run in every folder.
	// A folder where `cxt setup` or `cxt init` ran is handled as it is: both
	// write .cxt/HEAD, and a bare .cxt directory is not the user's choice.
	// A hook that runs in every folder acts there only when the repository
	// is listed with its origin: a clone can bring a .cxt folder of its own.
	// Any other folder is handled for the listed repositories under it and
	// the one that holds it.
	state := gitctx.InspectContextRoot(ctx, cwd)
	if err := ctx.Err(); err != nil {
		return err
	}
	// A hook that runs in every folder writes nothing in a repository that
	// is not listed, not even .gitignore: it is not the user's choice to set
	// cxt up there. The project's own entry keeps a leftover .cxt out of Git.
	everywhere := h.user || provider == domain.ProviderCodex
	if state.GitRepository && state.Initialized {
		if everywhere && h.listed != nil && !h.listed(ctx, cwd) {
			return nil
		}
		_ = githooks.EnsureIgnored(state.Root)
		if h.notice != nil && (event == "SessionStart" || event == "UserPromptSubmit") {
			h.pending = h.notice(state.WorktreeRoot)
		}
		err := h.act(ctx, provider, event, cwd, input, p.SessionID, []string{cwd}, cwd, false)
		if h.pending != "" {
			if werr := h.writeContext(event, nil); err == nil {
				err = werr
			}
		}
		return err
	}
	if !everywhere && state.GitRepository && state.Exists {
		_ = githooks.EnsureIgnored(state.Root)
	}
	// A checkout of a repository already on CXTHub is connected without
	// setup; a .cxt that Git tracks came with the clone and is never adopted.
	if h.adopt != nil && state.GitRepository && !state.Exists && state.WorktreeRoot != "" {
		h.adopt(state.WorktreeRoot)
	}
	if h.repositories == nil {
		return nil
	}
	look, cancel := context.WithTimeout(ctx, fanOutWait)
	under, holder := h.repositories(look, cwd)
	if len(under) > fanOutLimit {
		under = under[:fanOutLimit]
	}
	// A summary goes to a session above exactly one listed repository, in no
	// Git repository of its own, when the folder holds no other repository:
	// only then is that repository surely the one the session works in. The
	// repository holding a clone of its own is woken, never summarized.
	summarize := ""
	if !state.GitRepository && holder == "" && len(under) == 1 && (h.othersUnder == nil || !h.othersUnder(look, cwd, under[0])) {
		summarize = under[0]
	}
	cancel()
	wake := under
	if holder != "" {
		wake = append(wake, holder)
	}
	return h.act(ctx, provider, event, cwd, input, p.SessionID, wake, summarize, true)
}

// act wakes the collectors of wake at the end of a turn and of a session,
// and gives the summary of the repository at summarize at the start of a
// session and at a prompt; above says the session runs above it.
func (h *Handler) act(ctx context.Context, provider domain.ProviderKind, event, cwd string, input []byte, sessionID string, wake []string, summarize string, above bool) error {
	if len(wake) == 0 {
		return nil
	}
	if h.noteRun != nil {
		h.noteRun(string(provider))
	}
	if event == "Stop" || event == "SessionEnd" {
		// A second wake is merged by the collector itself (a running
		// collector takes the request, and one runs per repository), so the
		// end of a turn takes no claim: a claim would also swallow the next
		// turn's end when it comes with the same input within its window.
		if h.wakeCollector != nil {
			for _, target := range wake {
				h.wakeCollector(target)
			}
		}
		return nil
	}
	if summarize == "" {
		return nil
	}
	if h.claim != nil && !h.claim(ctx, string(provider), event, append([]byte(cwd+"\x00"), input...)) {
		return nil
	}
	h.gave = false
	var told []func()
	for _, give := range h.lines {
		line, after := give(ctx, provider, summarize, sessionID, event == "SessionStart")
		if line == "" {
			continue
		}
		told = append(told, after)
		if h.pending != "" {
			line = h.pending + "\n\n" + line
		}
		h.pending = line
	}
	summaries := h.summaries
	if above {
		summaries = nil
		if h.summariesFor != nil {
			summaries = h.summariesFor(summarize)
		}
	}
	err := h.giveSummary(ctx, summaries, provider, event, summarize, sessionID, above)
	// The tool reads one answer of a hook: what the summary did not take
	// with it is written now.
	if h.pending != "" {
		err = errors.Join(err, h.writeContext(event, nil))
	}
	// A summary that fails after its note took the lines along still told them.
	if h.gave {
		for _, after := range told {
			after()
		}
	}
	return err
}

// WithBranchSummaries makes a session's hooks tell it what the newest commits
// of the branch its folder is on did, once for each branch it comes to, and
// give it the note on the CXTHub MCP tools when it starts. It takes the place
// of the queued handoff: what is told is read from Git and from the server as
// they are when the hook runs, whatever ran at the checkout.
func (h *Handler) WithBranchSummaries(summaries inbound.BranchSummaries) *Handler {
	h.summaries = summaries
	return h
}

// branchSummaryWait bounds how long a prompt waits for the server's answer.
const branchSummaryWait = 4 * time.Second

// giveSummary uses the documented SessionStart/UserPromptSubmit JSON channel:
// https://learn.chatgpt.com/docs/hooks and https://code.claude.com/docs/en/hooks.
// The summary counts as given only after the complete JSON write.
func (h *Handler) giveSummary(ctx context.Context, summaries inbound.BranchSummaries, provider domain.ProviderKind, event, cwd, sessionID string, above bool) error {
	if summaries == nil {
		return nil
	}
	read, cancel := context.WithTimeout(ctx, branchSummaryWait)
	defer cancel()
	in := inbound.BranchSummaryInput{Cwd: cwd, Provider: provider, SessionID: sessionID, SessionStart: event == "SessionStart", Above: above}
	// The pending lines ask the person something, and the note on the title
	// asks the agent for a call: they go out whole, before the summary, which
	// says of itself that it asks for nothing, and which takes what they leave.
	for _, first := range append([]string{h.pending}, h.titleNote...) {
		if first != "" {
			in.Taken += domain.TextUnits(first + contextBreak)
		}
	}
	return summaries.DeliverBranchSummary(read, in, func(text string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return h.writeContext(event, append(slices.Clone(h.titleNote), text))
	})
}

// contextBreak parts what a hook gives in one text.
const contextBreak = "\n\n"

func (h *Handler) writeContext(event string, entries []string) error {
	pending := h.pending != ""
	if pending {
		entries = append([]string{h.pending}, entries...)
		h.pending = ""
	}
	if len(entries) == 0 {
		return nil
	}
	out := map[string]interface{}{"hookSpecificOutput": map[string]interface{}{"hookEventName": event, "additionalContext": strings.Join(entries, contextBreak)}}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	w := h.stdout
	if w == nil {
		w = os.Stdout
	}
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	h.gave = h.gave || pending && err == nil
	return err
}
