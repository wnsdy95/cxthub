// Package sessionrecords reads the session records coding agents keep on this
// computer and turns them into tool-neutral records. It only reads: it never
// writes to a tool's files, and it keeps no state of its own.
//
// Reading is separate from the linking and cutting rules, which live in the
// domain and work on these records alone. A reader that resumes from where it
// last stopped can therefore replace these full reads without touching a rule.
package sessionrecords

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ClaudeRecords reads Claude Code session files:
//
//	<projects>/<folder>/<session>.jsonl
//	<projects>/<folder>/<session>/subagents/agent-<agent>.jsonl
//	<projects>/<folder>/<session>/subagents/workflows/<name>/agent-<agent>.jsonl
//
// Every project folder is read, because a session belongs to a repository by
// the working folders its records name, not by the folder its file sits in.
type ClaudeRecords struct {
	projects string
	// cache is the directory of the read cache; empty reads every file anew.
	cache string
	// narrow decodes only the files whose folders a scan finds in the
	// repository (claude_scan.go), several at a time.
	narrow bool
	// index, when set, is told what the lines of each file decoded are.
	index *ClaudeLineIndex
	// remote is the cloud session this program runs in, as its environment
	// names it, when it does.
	remote string
}

// NewClaudeRecords reads the session files under the given projects directory.
func NewClaudeRecords(projects string) *ClaudeRecords { return &ClaudeRecords{projects: projects} }

// WithCache keeps what was made of each session file under dir and reads
// again only a file whose size or modification time changed. Without it
// nothing is written anywhere.
func (r *ClaudeRecords) WithCache(dir string) *ClaudeRecords {
	r.cache = dir
	return r
}

// Narrowed decodes only the session files a scan of their working folders
// finds in the repository, and decodes those several at a time. It gives
// the sessions of the repository that reading every file gives; what it
// leaves out are the files of other folders, with what could not be read in
// them. It writes nothing anywhere.
func (r *ClaudeRecords) Narrowed() *ClaudeRecords {
	r.narrow = true
	return r
}

// WithRemoteSession says which cloud session the records are of
// (CLAUDE_CODE_REMOTE_SESSION_ID): a title the service gave is this session's
// only when it is of that one (claude_title.go).
func (r *ClaudeRecords) WithRemoteSession(id string) *ClaudeRecords {
	r.remote = id
	return r
}

// WithLineIndex fills index for a ClaudeContent, when Narrowed and without a
// cache.
func (r *ClaudeRecords) WithLineIndex(index *ClaudeLineIndex) *ClaudeRecords {
	r.index = index
	return r
}

// read returns a session file's records, from the cache when the file is as
// it was when it was last read.
func (r *ClaudeRecords) read(path string, wanted map[string]struct{}) claudeFile {
	if r.narrow && r.cache == "" {
		return readClaudeFileAtOnce(path, wanted, r.index)
	}
	if r.cache == "" {
		return readClaudeFileOf(path, r.remote, wanted, false)
	}
	before, ok := stampOf(path)
	if !ok {
		return readClaudeFileOf(path, r.remote, wanted, false)
	}
	entry := cacheFile(r.cache, "claude", path)
	var cached claudeFileCache
	known := loadCache(entry, &cached) && cached.Version == recordCacheVersion && cached.Layout == claudeCacheLayout && cached.Remote == r.remote
	if !known || cached.Stamp != before {
		// The file is another one than it was. When it only grew, the read
		// goes on where the last one ended; in every other case, and as the
		// one fallback, the file is read from its beginning.
		file, went := claudeFile{}, false
		if known {
			file, went = continueClaudeFile(cached.file(path), nil, true)
		}
		if !went {
			file = readClaudeFileOf(path, r.remote, nil, true)
		}
		if file.openErr != nil || file.readErr != nil {
			return wantedCalls(file, wanted)
		}
		cached = cacheOfClaudeFile(file, before)
		// A file that changed while it was read is kept for this run only.
		if after, ok := stampOf(path); ok && after == before {
			storeCache(entry, cached)
		}
	}
	return wantedCalls(cached.file(path), wanted)
}

// cacheOfClaudeFile is what is kept of a read of a session file.
func cacheOfClaudeFile(file claudeFile, stamp sourceStamp) claudeFileCache {
	pending := make(map[string]claudeCachedCommand, len(file.end.pending))
	for id, command := range file.end.pending {
		pending[id] = claudeCachedCommand{StartedMs: command.StartedMs, Folder: command.Folder, Moved: command.Moved, Folders: command.Folders, Commits: command.Commits}
	}
	// Where each record was written is kept beside the records, which gob
	// writes without it (domain.RecordedItem.Origin).
	origins := make([]domain.SessionOrigin, len(file.items))
	// So are the files each record's calls wrote.
	wrote := make([][]string, len(file.items))
	// And when each was said, where that is not when it was written.
	said := make([]int64, len(file.items))
	for index, item := range file.items {
		origins[index] = item.Origin()
		wrote[index] = item.Wrote()
		said[index] = item.Said()
	}
	return claudeFileCache{Version: recordCacheVersion, Layout: claudeCacheLayout, Stamp: stamp, Session: file.session, Items: file.items, Origins: origins, Wrote: wrote, Said: said, Calls: file.calls, Runs: file.runs, Tasks: file.tasks, Reports: file.reports,
		BadLines: file.badLines, FirstBadLine: file.firstBadLine, BadEntries: file.badEntries, Titles: file.titles, Remote: file.remote,
		Offset: file.end.offset, PrefixHash: file.end.hash, Lines: file.end.lines, Turn: file.end.turn, Pending: pending, Asked: file.end.asked, Asks: file.end.asks, Queue: file.end.queue}
}

// file is the read a cache entry was kept of.
func (c claudeFileCache) file(path string) claudeFile {
	pending := make(map[string]claudePending, len(c.Pending))
	for id, command := range c.Pending {
		pending[id] = claudePending{StartedMs: command.StartedMs, Folder: command.Folder, Moved: command.Moved, Folders: command.Folders, Commits: command.Commits}
	}
	items := c.Items
	if len(c.Origins) == len(c.Items) {
		items = make([]domain.RecordedItem, len(c.Items))
		for index, item := range c.Items {
			item.SetOrigin(c.Origins[index])
			if len(c.Wrote) == len(c.Items) {
				item.SetWrote(c.Wrote[index])
			}
			if len(c.Said) == len(c.Items) {
				if item.SetSaid(c.Said[index]); c.Said[index] < 0 {
					item.SetSaidElsewhere()
				}
			}
			items[index] = item
		}
	}
	return claudeFile{path: path, session: c.Session, items: items, calls: c.Calls, runs: c.Runs, tasks: c.Tasks, reports: c.Reports,
		badLines: c.BadLines, firstBadLine: c.FirstBadLine, badEntries: c.BadEntries, titles: c.Titles, remote: c.Remote,
		end: claudeEnd{offset: c.Offset, hash: c.PrefixHash, lines: c.Lines, turn: c.Turn, pending: pending, asked: c.Asked, asks: c.Asks, queue: c.Queue}}
}

// wantedCalls narrows a file read with every tool call to the wanted ones.
func wantedCalls(file claudeFile, wanted map[string]struct{}) claudeFile {
	calls := map[string]string{}
	for id := range wanted {
		if record, ok := file.calls[id]; ok {
			calls[id] = record
		}
	}
	file.calls = calls
	return file
}

type claudeEntry struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	SessionID string `json:"sessionId"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	GitBranch string `json:"gitBranch"`
	// Entrypoint is how the tool was started: "remote" in a cloud session,
	// "cli" in a terminal. Only its kind is kept (claudeOrigin).
	Entrypoint string `json:"entrypoint"`
	PromptID   string `json:"promptId"`
	// Copied is set by cxt on what it copied into a session it made: what
	// was run and written there belongs to the session it was copied from.
	Copied claudeLenientString `json:"cxtCopied"`
	// Forked is set by Claude Code on what it copied into a session begun
	// from another one, and SentAtMs is when a person sent the message, where
	// that is not when the record was written.
	Forked   claudeGiven     `json:"forkedFrom"`
	SentAtMs claudeCount     `json:"sentAtMs"`
	Message  json.RawMessage `json:"message"`
	// A tool result's record names the record of its call, and what the
	// tool returned besides the result: for a workflow, the run it started.
	// Neither makes a record unreadable.
	SourceToolAssistantUUID claudeLenientString `json:"sourceToolAssistantUUID"`
	ToolUseResult           claudeToolUseResult `json:"toolUseResult"`
	// Origin names the sub-agent that wrote the message, if one did.
	Origin claudeSender `json:"origin"`
}

// claudeLenientString is a text field that reads as empty when it holds
// anything else.
type claudeLenientString string

func (s *claudeLenientString) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*s = claudeLenientString(text)
	}
	return nil
}

// claudeGiven is whether a field is there and not null.
type claudeGiven bool

func (g *claudeGiven) UnmarshalJSON(raw []byte) error {
	*g = string(raw) != "null"
	return nil
}

// claudeToolUseResult is what is read of what a tool returned: the run a
// workflow started, the sub-agent a call started or heard from, and the task
// that goes on in the background. The tool writes some of these as plain text,
// and many are large, so only an object that names one is decoded, and nothing
// that is there fails the record.
type claudeToolUseResult struct {
	RunID, Agent, Task string
}

func (r *claudeToolUseResult) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || raw[0] != '{' || !slices.ContainsFunc(claudeResultNames, func(name []byte) bool { return bytes.Contains(raw, name) }) {
		return nil
	}
	var named struct {
		RunID   claudeLenientString `json:"runId"`
		Agent   claudeLenientString `json:"agentId"`
		Command claudeLenientString `json:"backgroundTaskId"`
		Task    claudeLenientString `json:"taskId"`
	}
	if json.Unmarshal(raw, &named) == nil {
		*r = claudeToolUseResult{RunID: string(named.RunID), Agent: string(named.Agent), Task: string(cmp.Or(named.Agent, named.Command, named.Task))}
	}
	return nil
}

var claudeResultNames = [][]byte{[]byte(`"runId"`), []byte(`"agentId"`), []byte(`"backgroundTaskId"`), []byte(`"taskId"`)}

// claudeRun is the call that started a workflow run, and the record that
// made the call.
type claudeRun struct {
	Call   string
	Record string
}

type claudeBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	Input     claudeToolInput `json:"input"`
	// tokens is claudeResultTokens of the content, when tokensRead says it
	// was read with the line (strictLine) and Content was not kept.
	tokens     []string
	tokensRead bool
}

// claudeToolInput is what is read of a tool call's input: the command a Bash
// call runs, the file a file-writing call writes, the task whose output a call
// asks for, and whether a call names a cloud session. Nothing in an input fails
// the record.
type claudeToolInput struct {
	Command   string
	File      string
	Task      string
	OfSession bool
}

func (in *claudeToolInput) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	var named struct {
		Command  claudeLenientString `json:"command"`
		FilePath claudeLenientString `json:"file_path"`
		Notebook claudeLenientString `json:"notebook_path"`
		Task     claudeLenientString `json:"task_id"`
		Agent    claudeLenientString `json:"agentId"`
		Shell    claudeLenientString `json:"bash_id"`
		Session  json.RawMessage     `json:"session_id"`
	}
	if json.Unmarshal(raw, &named) == nil {
		in.OfSession = len(named.Session) > 0
		in.Command = string(named.Command)
		in.File = string(named.FilePath)
		if in.File == "" {
			in.File = string(named.Notebook)
		}
		in.Task = string(cmp.Or(named.Task, named.Agent, named.Shell))
	}
	return nil
}

// claudeWritingTools are the Claude Code tools whose calls write the file
// their input names (domain.RecordedItem.Wrote).
var claudeWritingTools = map[string]bool{"Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true}

// claudeWrittenFile is the folder key of the file a writing call names, read
// against the record's working folder when it is not absolute; empty when
// there is none.
func claudeWrittenFile(file, cwd string) string {
	if file == "" {
		return ""
	}
	if !filepath.IsAbs(file) {
		if cwd == "" {
			return ""
		}
		file = filepath.Join(cwd, file)
	}
	return platform.FolderKey(filepath.Clean(file))
}

type claudeFile struct {
	path string
	// session is the session identifier the records themselves carry.
	session string
	items   []domain.RecordedItem
	// calls maps a wanted tool-call identifier to the record that made it.
	calls map[string]string
	// runs maps a workflow run to the call that started it. The first tool
	// result that names a run decides.
	runs map[string]claudeRun
	// tasks maps what goes on in the background to the call that started it,
	// and reports are the records that hold what came of such work or of a
	// sub-agent (claude_reports.go).
	tasks   map[string]string
	reports []claudeReport
	// What could not be read. A last line still being written is neither.
	openErr, readErr       error
	badLines, firstBadLine int
	badEntries             int
	// titles are the titles the file gives the session, and remote the cloud
	// session it was read as a file of (ClaudeRecords.WithRemoteSession).
	titles claudeTitles
	remote string
	// end is where the read ended.
	end claudeEnd
}

type claudeSubFile struct {
	path, folderSession, agent string
	// run is the workflow run whose folder holds the file, if any.
	run string
}

// ReadSessionRecords returns the sessions whose records name a working folder
// inside the repository.
func (r *ClaudeRecords) ReadSessionRecords(ctx context.Context, scope domain.SessionRecordScope) (domain.SessionRecordBatch, error) {
	var batch domain.SessionRecordBatch
	sessions, subs, err := r.list()
	if err != nil {
		batch.Unread = append(batch.Unread, domain.UnreadSessionRecord{Provider: domain.ProviderClaude, Source: r.projects, Reason: "session folder could not be listed"})
		return batch, nil
	}

	// A sub-session file is copied along when its session is forked. The copy
	// keeps the records' own session identifier, so that identifier, not the
	// folder a file sits in, names the parent and tells copies apart.
	type subKey struct{ parent, agent string }
	type subGroup struct {
		file   claudeSubFile
		parent string
		copies int
	}
	groups := map[subKey]*subGroup{}
	var order []subKey
	for _, sub := range subs {
		if err := ctx.Err(); err != nil {
			return domain.SessionRecordBatch{}, err
		}
		parent := peekClaudeSession(sub.path)
		key := subKey{parent, sub.agent}
		if parent == "" {
			// Without a recorded parent nothing says two files are the same
			// session, so each one stands alone.
			key = subKey{"\x00" + sub.path, sub.agent}
		}
		group, seen := groups[key]
		switch {
		case !seen:
			groups[key] = &subGroup{file: sub, parent: parent}
			order = append(order, key)
		case sub.folderSession == parent && group.file.folderSession != parent:
			group.file = sub
			group.copies++
		default:
			group.copies++
		}
	}
	wanted := map[string]struct{}{}
	spawnCall := map[subKey]string{}
	for _, key := range order {
		if call := readClaudeSpawnCall(groups[key].file.path); call != "" {
			spawnCall[key] = call
			wanted[call] = struct{}{}
		}
	}

	inScope := newScopeMemo(scope)
	var decoded []claudeFile
	var decodedSubs map[string]claudeFile
	skipSub := map[string]bool{}
	if r.narrow {
		subPaths := make([]string, 0, len(order))
		for _, key := range order {
			subPaths = append(subPaths, groups[key].file.path)
		}
		sessions, skipSub = narrowClaudeFiles(sessions, subPaths, inScope)
		decoded = make([]claudeFile, len(sessions))
		claudeEach(len(sessions), func(index int) {
			decoded[index] = r.read(sessions[index], wanted)
		})
		// The files of the sub-sessions are read beside each other too.
		var keep []string
		for _, path := range subPaths {
			if !skipSub[path] {
				keep = append(keep, path)
			}
		}
		read := make([]claudeFile, len(keep))
		claudeEach(len(keep), func(index int) { read[index] = r.read(keep[index], nil) })
		decodedSubs = make(map[string]claudeFile, len(keep))
		for index, path := range keep {
			decodedSubs[path] = read[index]
		}
	}
	// One session can be written into files under several project folders:
	// Claude Code begins a new file under another folder when the session
	// goes on from another working folder, starting it with a copy of
	// earlier records. The files that hold work in the repository are one
	// session here, and what any of them says of its calls and runs is the
	// session's. A file of it that holds none is read on its own, as every
	// file was before, so a session that went on in another repository does
	// not bring that work here, nor take this work there.
	files := map[string][]claudeFile{}
	var ids []string
	for index, path := range sessions {
		if err := ctx.Err(); err != nil {
			return domain.SessionRecordBatch{}, err
		}
		id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if _, seen := files[id]; !seen {
			ids = append(ids, id)
		}
		if decoded != nil {
			files[id] = append(files[id], decoded[index])
			continue
		}
		files[id] = append(files[id], r.read(path, wanted))
	}
	markClaudeCopies(files, inScope)
	calls := map[string]map[string]string{}
	runs := map[string]map[string]claudeRun{}
	beside := map[string][]string{}
	var tellers []claudeTeller
	recent := map[string]bool{}
	for _, id := range ids {
		var held, aside []claudeFile
		for _, file := range files[id] {
			if claudeFileWorksIn(file, inScope) {
				held = append(held, file)
				continue
			}
			aside = append(aside, file)
			beside[id] = append(beside[id], domain.RecordedSession{Items: file.items}.Folders()...)
			alone := domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder, Source: file.path, UsageRead: true, Items: file.items}
			addClaudeSession(&batch, alone, inScope, file)
		}
		if len(held) == 0 {
			continue
		}
		merged := mergeClaudeFiles(held)
		calls[id], runs[id] = merged.calls, merged.runs
		session := domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder,
			Source: merged.sources[0], Continued: merged.sources[1:], UsageRead: true, Items: merged.items, Aside: claudeAside(files[id], aside)}
		session.SetTitle(merged.titles.recorded())
		addClaudeSession(&batch, session, inScope, merged.files...)
		tellers = append(tellers, claudeTeller{session: session, root: id, reports: merged.reports, runs: merged.runs})
		recent[id] = session.SaidSince()
	}
	for _, key := range order {
		if err := ctx.Err(); err != nil {
			return domain.SessionRecordBatch{}, err
		}
		group := groups[key]
		// One that worked elsewhere is read for where it was, when it can have
		// reported to a session that may have marks.
		skipped := skipSub[group.file.path]
		if skipped && !recent[group.parent] {
			continue
		}
		file, held := decodedSubs[group.file.path]
		if !held {
			file = r.read(group.file.path, nil)
		}
		session := domain.RecordedSession{
			Provider: domain.ProviderClaude, ID: group.file.agent, Sub: true, Parent: group.parent,
			Scope: domain.SessionScopeFolder, FileCopies: group.copies, Source: group.file.path, UsageRead: true, Items: file.items,
		}
		// The call that spawned the sub-session: the one the tool recorded
		// beside its file, or for a workflow's sub-session the call that
		// started the run whose folder holds the file.
		if call := spawnCall[key]; call != "" {
			if item := calls[group.parent][call]; item != "" {
				session.SpawnItem, session.SpawnCall = item, call
			}
		}
		if started, ok := runs[group.parent][group.file.run]; ok && session.SpawnItem == "" && group.file.run != "" && started.Record != "" {
			session.SpawnItem, session.SpawnCall = started.Record, started.Call
		}
		tellers = append(tellers, claudeTeller{session: session, root: group.parent, call: spawnCall[key], run: group.file.run, reports: file.reports, runs: file.runs})
		if !skipped {
			addClaudeSession(&batch, session, inScope, file)
		}
	}
	said := inScope.newSaidReports(&batch, beside)
	said.takeClaudeReports(tellers)
	said.mark()
	inScope.giveAliases(&batch)
	return batch, nil
}

// claudeSessionFiles is one session read from all of its files.
type claudeSessionFiles struct {
	// files are in the order they are read in, and sources are their paths.
	files   []claudeFile
	sources []string
	items   []domain.RecordedItem
	calls   map[string]string
	runs    map[string]claudeRun
	reports []claudeReport
	titles  claudeTitles
}

// mergeClaudeFiles reads the files of one session as one. A record is the
// one of the first file that holds it: a copy is the same record, and the
// copy a new file begins with carries that file's folder, branch and turn,
// not the record's. So the file a copy was made from comes first. The files
// are ordered by their first record's time, as a copy's is never earlier
// than its original's; when the copy begins at the session's very first
// record, by their last record's time, as the original ends where the
// session went on; and when that is the same too, the file written first.
// The records of all files are then put in time order, each file's own
// order kept. Calls and runs are the first that a file in this order names.
func mergeClaudeFiles(files []claudeFile) claudeSessionFiles {
	type place struct {
		file                 claudeFile
		first, last, written int64
	}
	places := make([]place, len(files))
	for index, file := range files {
		places[index].file = file
		if len(file.items) > 0 {
			places[index].first, places[index].last = file.items[0].AtMs, file.items[len(file.items)-1].AtMs
		}
		if len(files) > 1 {
			if stamp, ok := stampOf(file.path); ok {
				places[index].written = stamp.ModTimeNs
			}
		}
	}
	sort.SliceStable(places, func(i, j int) bool {
		a, b := places[i], places[j]
		if aHas, bHas := len(a.file.items) > 0, len(b.file.items) > 0; aHas != bHas || !aHas {
			return aHas
		}
		switch {
		case a.first != b.first:
			return a.first < b.first
		case a.last != b.last:
			return a.last < b.last
		}
		return a.written < b.written
	})
	ordered := make([]claudeFile, len(places))
	for index, place := range places {
		ordered[index] = place.file
	}
	out := claudeSessionFiles{files: ordered, calls: map[string]string{}, runs: map[string]claudeRun{}}
	for _, file := range ordered {
		out.sources = append(out.sources, file.path)
		out.reports = append(out.reports, file.reports...)
		for call, record := range file.calls {
			if _, known := out.calls[call]; !known {
				out.calls[call] = record
			}
		}
		for run, started := range file.runs {
			if _, known := out.runs[run]; !known {
				out.runs[run] = started
			}
		}
	}
	if len(ordered) == 1 {
		out.items, out.titles = ordered[0].items, ordered[0].titles
		return out
	}
	// What each file holds of its own: the records no earlier file holds.
	owned := make([][]domain.RecordedItem, len(ordered))
	seen := map[string]struct{}{}
	for index, file := range ordered {
		for _, item := range file.items {
			if _, dup := seen[item.ID]; dup {
				continue
			}
			seen[item.ID] = struct{}{}
			owned[index] = append(owned[index], item)
		}
	}
	out.titles = mergeClaudeTitles(ordered, owned)
	next := make([]int, len(owned))
	for {
		pick := -1
		for index, items := range owned {
			if next[index] < len(items) && (pick < 0 || items[next[index]].AtMs < owned[pick][next[pick]].AtMs) {
				pick = index
			}
		}
		if pick < 0 {
			return out
		}
		out.items = append(out.items, owned[pick][next[pick]])
		next[pick]++
	}
}

// claudeAside says what was set aside of a session read from some of its
// files: the folders the other files worked in, and the records of all its
// files in the order they would be read in together. A report the server
// holds of the session may name those records, from when the folders were
// the repository's, as a worktree since removed is; nothing of them is sent.
//
// A file's folder is where its first record worked. It is named as a worktree
// that is gone only when no folder is there now, as after git worktree
// remove, so that adding a worktree there again is a way back. A folder that
// is there was not removed with a worktree: it is the folder a session began
// in before it went into the repository, as the home folder, or a folder of
// another repository, and is said as such.
func claudeAside(files, aside []claudeFile) *domain.RecordedAside {
	if len(aside) == 0 {
		return nil
	}
	out := &domain.RecordedAside{}
	seen := map[string]struct{}{}
	for _, file := range aside {
		folder := ""
		for _, item := range file.items {
			if item.Folder != "" {
				folder = item.Folder
				break
			}
		}
		if _, err := os.Lstat(folder); folder == "" || !errors.Is(err, os.ErrNotExist) {
			out.Elsewhere = true
			continue
		}
		if _, known := seen[folder]; !known {
			seen[folder] = struct{}{}
			out.Folders = append(out.Folders, folder)
		}
	}
	for _, item := range mergeClaudeFiles(files).items {
		out.Read = append(out.Read, item.ID)
	}
	return out
}

// claudeFileWorksIn reports whether a session file holds a record of work
// inside the repository.
func claudeFileWorksIn(file claudeFile, inScope *scopeMemo) bool {
	for _, item := range file.items {
		if inScope.holds(item.Folder) {
			return true
		}
	}
	return false
}

// addClaudeSession keeps a session that worked inside the repository, with
// whatever of its files could not be read. A session whose files gave no
// record at all cannot be placed in any repository, so their unread parts
// are reported rather than dropped.
func addClaudeSession(b *domain.SessionRecordBatch, session domain.RecordedSession, inScope *scopeMemo, files ...claudeFile) {
	held := false
	for _, item := range session.Items {
		if inScope.holds(item.Folder) {
			held = true
			break
		}
	}
	if held {
		b.Sessions = append(b.Sessions, session)
	}
	if !held && len(session.Items) > 0 {
		return
	}
	for _, file := range files {
		for _, reason := range file.unread() {
			b.Unread = append(b.Unread, domain.UnreadSessionRecord{Provider: domain.ProviderClaude, Source: file.path, Reason: reason})
		}
	}
}

func (f claudeFile) unread() []string {
	var reasons []string
	if f.openErr != nil {
		reasons = append(reasons, "session file could not be opened")
	}
	if f.readErr != nil {
		reasons = append(reasons, "session file could not be read to its end")
	}
	if f.badLines > 0 {
		reasons = append(reasons, fmt.Sprintf("%d line(s) could not be decoded as session records, first at line %d", f.badLines, f.firstBadLine))
	}
	if f.badEntries > 0 {
		reasons = append(reasons, fmt.Sprintf("%d conversation record(s) have no readable identifier or time", f.badEntries))
	}
	return reasons
}

// list returns the session files and sub-session files, each in name order.
func (r *ClaudeRecords) list() (sessions []string, subs []claudeSubFile, err error) {
	folders, err := os.ReadDir(r.projects)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	for _, folder := range folders {
		if !folder.IsDir() {
			continue
		}
		dir := filepath.Join(r.projects, folder.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			switch {
			case entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".jsonl"):
				sessions = append(sessions, filepath.Join(dir, entry.Name()))
			case entry.IsDir():
				root := filepath.Join(dir, entry.Name(), "subagents")
				subs = appendClaudeSubFiles(subs, root, entry.Name(), "")
				workflows, _ := os.ReadDir(filepath.Join(root, "workflows"))
				for _, workflow := range workflows {
					if workflow.IsDir() {
						subs = appendClaudeSubFiles(subs, filepath.Join(root, "workflows", workflow.Name()), entry.Name(), workflow.Name())
					}
				}
			}
		}
	}
	sort.Strings(sessions)
	sort.Slice(subs, func(i, j int) bool { return subs[i].path < subs[j].path })
	return sessions, subs, nil
}

func appendClaudeSubFiles(subs []claudeSubFile, dir, folderSession, run string) []claudeSubFile {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasPrefix(name, "agent-") && strings.HasSuffix(name, ".jsonl") {
			subs = append(subs, claudeSubFile{path: filepath.Join(dir, name), folderSession: folderSession, agent: strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl"), run: run})
		}
	}
	return subs
}

// readClaudeSpawnCall reads which tool call of the parent spawned a
// sub-session. The tool records it beside the file, and not for every one.
func readClaudeSpawnCall(subPath string) string {
	raw, err := providerfs.ReadRegularFile(strings.TrimSuffix(subPath, ".jsonl") + ".meta.json")
	if err != nil {
		return ""
	}
	var meta struct {
		ToolUseID string `json:"toolUseId"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return meta.ToolUseID
}

func claudeConversation(entry claudeEntry) bool {
	return entry.Type == "user" || entry.Type == "assistant"
}

// peekClaudeSession returns the session identifier of the first conversation
// record that carries one.
func peekClaudeSession(path string) string {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return ""
		}
		var entry claudeEntry
		if json.Unmarshal(line, &entry) == nil && claudeConversation(entry) && entry.SessionID != "" {
			return entry.SessionID
		}
	}
}

// claudePending is a command that has started: its start, its folder and
// what its text says, until its result gives its end and output.
type claudePending = domain.RecordedCommand

// claudeHome is the home folder a Bash command's `~` names: the one of the
// user whose records these are, who runs cxt.
var claudeHome = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// claudeEnd is where a read of a session file ended: what a later read needs
// to go on from there when the file only grew.
type claudeEnd struct {
	// offset counts the bytes of the whole lines that were read, and hash is
	// what those bytes hash to.
	offset int64
	hash   []byte
	lines  int
	turn   string
	// pending holds the commands that had started and not ended.
	pending map[string]claudePending
	// asked holds the calls for the session's title without an answer yet.
	asked map[string]bool
	// asks holds the calls that are to give a report (claude_reports.go), and
	// queue the messages that waited.
	asks  map[string]claudeAsk
	queue claudeQueue
}

// readClaudeFile reads one session file. Only user and assistant records are
// conversation; other record types repeat tool calls and results and would
// count them twice.
//
// calls records the tool calls in wanted, or every tool call when all is set.
func readClaudeFile(path string, wanted map[string]struct{}, all bool) claudeFile {
	return readClaudeFileOf(path, "", wanted, all)
}

// readClaudeFileOf is readClaudeFile for a file of the cloud session remote.
func readClaudeFileOf(path, remote string, wanted map[string]struct{}, all bool) claudeFile {
	out, _ := continueClaudeFile(claudeFile{path: path, remote: remote, calls: map[string]string{}, runs: map[string]claudeRun{}}, wanted, all)
	return out
}

// continueClaudeFile reads a session file on from where an earlier read of
// it ended, and from its beginning when earlier holds no such read. A tool
// only adds records to the end of its file, so what was read before is not
// read again: it is only checked to be what it was. When it is not, nothing
// is read and false is returned, and the caller reads the file from its
// beginning. What comes of going on is what a read of the whole file gives.
func continueClaudeFile(earlier claudeFile, wanted map[string]struct{}, all bool) (claudeFile, bool) {
	out := earlier
	if out.calls == nil {
		// A cache entry keeps no empty map.
		out.calls = map[string]string{}
	}
	// The earlier read keeps its own runs; a cached one may be read again.
	out.runs = make(map[string]claudeRun, len(earlier.runs))
	for run, started := range earlier.runs {
		out.runs[run] = started
	}
	out.tasks = maps.Clone(earlier.tasks)
	file, err := providerfs.OpenRegularFile(out.path)
	if err != nil {
		out.openErr = err
		return out, true
	}
	defer file.Close()
	read := sha256.New()
	if out.end.offset > 0 {
		// Fewer bytes than were read before, or other ones, hash to
		// something else.
		_, _ = io.CopyN(read, file, out.end.offset)
		if !bytes.Equal(read.Sum(nil), out.end.hash) {
			return earlier, false
		}
	}
	reader := bufio.NewReaderSize(file, 1<<16)
	fold := newClaudeFold(out, wanted, all)
	offset, lines := out.end.offset, out.end.lines
	ended := func() claudeFile {
		out = fold.file()
		out.end = claudeEnd{offset: offset, hash: read.Sum(nil), lines: lines, turn: fold.turn, pending: fold.pending, asked: fold.asked, asks: fold.asks, queue: fold.queue}
		return out
	}
	for number := lines + 1; ; number++ {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			// A line without its newline is still being written. It is left
			// for the next read, as live capture does.
			if err != io.EOF {
				fold.out.readErr = err
			}
			return ended(), true
		}
		read.Write(line)
		offset, lines = offset+int64(len(line)), number
		fold.take(number, parseClaudeLine(line))
	}
}

// claudeParsedLine is what one line of a session file says, whatever the lines
// before it say: it can be read beside them.
type claudeParsedLine struct {
	blank, bad bool
	// conversation is false for a line that is no record.
	conversation bool
	entry        claudeEntry
	at           time.Time
	timeErr      error
	usage        *domain.RecordedUsage
	blocks       []claudeBlock
	peek         claudePeek
	// title is what a line that is no record says of the session's title.
	title claudeTitleLine
	// queue is what it says of the messages that wait, and person whether a
	// record holds what a person or a program told the agent, with what its
	// text hashes to (claude_queue.go).
	queue  claudeQueueLine
	person bool
	text   string
	// notices are the reports that what the agent was told holds
	// (claude_reports.go).
	notices []claudeNotice
	// looked is what a search for suspected strings made of the line, when
	// one was asked for (claude_look.go).
	looked claudeLooked
}

func parseClaudeLine(line []byte) claudeParsedLine {
	if len(bytes.TrimSpace(line)) == 0 {
		return claudeParsedLine{blank: true}
	}
	out := claudeParsedLine{}
	if json.Unmarshal(line, &out.entry) != nil {
		return claudeParsedLine{bad: true}
	}
	out.peek = peekClaudeEntry(line, out.entry)
	if !claudeConversation(out.entry) {
		if claudeTitleType(out.entry.Type) {
			return claudeParsedLine{peek: out.peek, title: readClaudeTitleLine(line, out.entry)}
		}
		queue, notices := readClaudeQueueLine(line, out.entry, out.peek.kind == claudePeekQueued)
		return claudeParsedLine{peek: out.peek, queue: queue, notices: notices}
	}
	out.conversation = true
	out.entry.Cwd = platform.FolderKey(out.entry.Cwd)
	// The content reader takes the same lines for records
	// (claudeListedRecord).
	out.at, out.timeErr = time.Parse(time.RFC3339Nano, out.entry.Timestamp)
	if out.entry.UUID == "" || out.timeErr != nil {
		return out
	}
	message := claudeMessageOf(out.entry.Message)
	if out.entry.Type == "assistant" {
		out.usage = message.usage()
	} else {
		out.person, out.text, out.notices = claudePersonText(message)
	}
	out.blocks = message.blocks()
	out.entry.Message = nil
	return out
}

// claudeFold puts the lines of a session file together, in their order.
type claudeFold struct {
	out     claudeFile
	wanted  map[string]struct{}
	all     bool
	seen    map[string]struct{}
	pending map[string]claudePending
	turn    string
	// id is the session the file is named by, and asked the calls for its
	// title without an answer yet (claude_title.go).
	id    string
	asked map[string]bool
	queue claudeQueue
	// began is when each tool call was made, and asks the calls that are to
	// give a report (claude_reports.go).
	began map[string]int64
	asks  map[string]claudeAsk
	// later, when set, is given each commit search of a command's output
	// instead of its being made at once (readClaudeFileAtOnce).
	later func(content json.RawMessage, item, command int)
}

// newClaudeFold goes on from what was read before.
func newClaudeFold(out claudeFile, wanted map[string]struct{}, all bool) *claudeFold {
	f := &claudeFold{out: out, wanted: wanted, all: all, turn: out.end.turn,
		seen: make(map[string]struct{}, len(out.items)), pending: make(map[string]claudePending, len(out.end.pending)),
		id: strings.TrimSuffix(filepath.Base(out.path), ".jsonl"), asked: make(map[string]bool, len(out.end.asked)), queue: out.end.queue.clone(),
		began: make(map[string]int64, len(out.calls)), asks: make(map[string]claudeAsk, len(out.end.asks))}
	written := make(map[string]int64, len(out.items))
	for _, item := range out.items {
		f.seen[item.ID] = struct{}{}
		written[item.ID] = item.AtMs
	}
	for call, record := range out.calls {
		f.began[call] = written[record]
	}
	maps.Copy(f.asks, out.end.asks)
	for id, command := range out.end.pending {
		f.pending[id] = command
	}
	for id := range out.end.asked {
		f.asked[id] = true
	}
	return f
}

func (f *claudeFold) file() claudeFile { return f.out }

func (f *claudeFold) take(number int, line claudeParsedLine) {
	out, entry := &f.out, &line.entry
	switch {
	case line.blank:
		return
	case line.bad:
		if out.badLines == 0 {
			out.firstBadLine = number
		}
		out.badLines++
		return
	case !line.conversation:
		f.takeTitleLine(line.title)
		f.queue.take(line.queue)
		f.queue.Notices = append(f.queue.Notices, line.notices...)
		return
	case entry.UUID == "" || line.timeErr != nil:
		out.badEntries++
		return
	}
	if out.session == "" {
		out.session = entry.SessionID
	}
	// The tool writes its turn identifier on user records only; the
	// assistant records that follow belong to the same turn.
	if entry.PromptID != "" {
		f.turn = entry.PromptID
	}
	if _, dup := f.seen[entry.UUID]; dup {
		return
	}
	f.seen[entry.UUID] = struct{}{}
	item := domain.RecordedItem{ID: entry.UUID, Turn: f.turn, AtMs: line.at.UnixMilli(), Folder: entry.Cwd}
	item.SetOrigin(claudeOrigin(entry.Entrypoint))
	if entry.GitBranch == "HEAD" {
		item.Detached = true
	} else {
		item.Branch = entry.GitBranch
	}
	f.saidAt(&item, line)
	run := entry.ToolUseResult.RunID
	if entry.Type == "assistant" {
		item.Usage = line.usage
	}
	for _, block := range line.blocks {
		switch block.Type {
		case "tool_use":
			if claudeWritingTools[block.Name] && entry.Copied == "" {
				if file := claudeWrittenFile(block.Input.File, entry.Cwd); file != "" {
					item.SetWrote(append(item.Wrote(), file))
				}
			}
			if block.Name == "Bash" && block.ID != "" && entry.Copied == "" {
				// What the command's text says of where it ran is read
				// now, and only that is kept of the text.
				command := claudePending{StartedMs: item.AtMs, Folder: entry.Cwd}
				command.ReadTextFrom(block.Input.Command, claudeHome())
				f.pending[block.ID] = command
			}
			f.askReport(block, item.AtMs)
			f.askTitle(block, entry)
			if _, want := f.wanted[block.ID]; (want || f.all) && block.ID != "" {
				out.calls[block.ID] = entry.UUID
			}
		case "tool_result":
			// What the tool returned is the result's; the record holds
			// one result.
			if _, known := out.runs[run]; run != "" && block.ToolUseID != "" && !known {
				out.runs[run] = claudeRun{Call: block.ToolUseID, Record: string(entry.SourceToolAssistantUUID)}
			}
			run = ""
			f.takeReport(&item, block.ToolUseID, &entry.ToolUseResult)
			f.takeTitleAnswer(block, entry.UUID)
			started, running := f.pending[block.ToolUseID]
			if !running {
				continue
			}
			delete(f.pending, block.ToolUseID)
			started.EndedMs = item.AtMs
			if block.tokensRead {
				started.Tokens = block.tokens
			} else if f.later != nil {
				f.later(block.Content, len(out.items), len(item.Commands))
			} else {
				started.Tokens = claudeResultTokens(block.Content)
			}
			item.Commands = append(item.Commands, started)
		}
	}
	out.items = append(out.items, item)
}

// claudeMessage is what is read of a record's message: its content blocks
// and, for an answer of the model, which answer it is and its token usage.
// Neither the answer nor its usage makes a record unreadable.
type claudeMessage struct {
	Content json.RawMessage     `json:"content"`
	ID      claudeLenientString `json:"id"`
	Model   claudeLenientString `json:"model"`
	Usage   claudeUsage         `json:"usage"`
	// read is false when the message is no object.
	read bool
}

func claudeMessageOf(raw json.RawMessage) claudeMessage {
	var message claudeMessage
	message.read = json.Unmarshal(raw, &message) == nil
	return message
}

func (m claudeMessage) blocks() []claudeBlock {
	if !m.read {
		return nil
	}
	var blocks []claudeBlock
	// A plain-text message has a string here and carries no tool blocks.
	_ = json.Unmarshal(m.Content, &blocks)
	return blocks
}

// claudeSyntheticModel names the answers Claude Code writes itself, such as
// the notice that a request failed. No model wrote them, so they carry no
// usage of one.
const claudeSyntheticModel = "<synthetic>"

// usage is the token usage of the answer the message is a record of. Claude
// Code writes one record for each content block of an answer, and each one
// repeats the answer's identifier and usage; the rules count the answer
// once. A record without the answer's identifier, such as a summary of a
// whole session that cxt itself wrote, is no answer of the model and is not
// counted.
func (m claudeMessage) usage() *domain.RecordedUsage {
	if !m.read || !m.Usage.present || m.ID == "" || m.Model == claudeSyntheticModel {
		return nil
	}
	return &domain.RecordedUsage{MessageID: string(m.ID), Output: m.Usage.output, Input: m.Usage.input, CacheWrite: m.Usage.cacheWrite, CacheRead: m.Usage.cacheRead}
}

// claudeUsage is the usage object of an answer: the four token counts it
// is billed by. Its other fields are not read. A count that is not a
// non-negative whole number reads as zero.
type claudeUsage struct {
	present                              bool
	output, input, cacheWrite, cacheRead int64
}

func (u *claudeUsage) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	var counts struct {
		Output     claudeCount `json:"output_tokens"`
		Input      claudeCount `json:"input_tokens"`
		CacheWrite claudeCount `json:"cache_creation_input_tokens"`
		CacheRead  claudeCount `json:"cache_read_input_tokens"`
	}
	if json.Unmarshal(raw, &counts) != nil {
		return nil
	}
	*u = claudeUsage{present: true, output: int64(counts.Output), input: int64(counts.Input), cacheWrite: int64(counts.CacheWrite), cacheRead: int64(counts.CacheRead)}
	return nil
}

// claudeCount is a number, as of tokens, that reads as zero when it is
// anything but a non-negative whole number.
type claudeCount int64

func (c *claudeCount) UnmarshalJSON(raw []byte) error {
	var count int64
	if json.Unmarshal(raw, &count) == nil && count >= 0 {
		*c = claudeCount(count)
	}
	return nil
}

// claudeResultTokens reads the commit-number candidates of a tool result,
// whose content is either text or a list of blocks that may hold text.
func claudeResultTokens(content json.RawMessage) []string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return domain.CommitNumberTokens(text)
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	var parts []string
	for _, block := range blocks {
		parts = append(parts, block.Text)
	}
	return domain.CommitNumberTokens(strings.Join(parts, "\n"))
}

// scopeMemo remembers which folders are inside the repository: records name
// the same few folders over and over.
type scopeMemo struct {
	scope     domain.SessionRecordScope
	known     map[string]bool
	elsewhere map[string]bool
	others    map[string]bool
	// commons are the Git common directories of the repository's worktrees,
	// and roots the worktree folders, with rootNames their names in the
	// scope, read once; otherSeen says a folder was found in another
	// checkout.
	commons   []os.FileInfo
	roots     []os.FileInfo
	rootNames []string
	commonsOK bool
	otherSeen bool
	// aliases are the folders found to be a worktree reached through a link
	// (linkedWorktree), in the order found.
	aliases []domain.FolderAlias
}

func newScopeMemo(scope domain.SessionRecordScope) *scopeMemo {
	return &scopeMemo{scope: scope, known: map[string]bool{}, elsewhere: map[string]bool{}, others: map[string]bool{}}
}

// inOtherCheckout says whether folder is, now, inside a Git checkout of
// another repository directory than this repository's (a second clone of
// the same origin, say) that is set up with cxt itself, so that it uploads
// its own sessions: such a folder is that checkout's, never a removed
// worktree of this one. Checkouts are told apart by their Git common
// directory, not by how a path is spelled, so a link or a file system that
// ignores case does not make this repository's own folder another's. A
// folder that no longer exists, one in a checkout not set up, and one whose
// checkout cannot be read stay with the remote address fallback.
func (m *scopeMemo) inOtherCheckout(folder string) bool {
	if folder == "" || !filepath.IsAbs(folder) {
		return false
	}
	if other, known := m.elsewhere[folder]; known {
		return other
	}
	other := false
	if dir := checkoutHolding(folder); dir != "" {
		other = m.otherRepository(dir)
	}
	m.elsewhere[folder] = other
	m.otherSeen = m.otherSeen || other
	return other
}

// checkoutHolding is the folder of the Git checkout that holds folder now:
// the nearest folder at or above it with a .git. It is empty when folder is
// not an existing folder or no checkout holds it.
func checkoutHolding(folder string) string {
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return ""
	}
	for dir := filepath.Clean(folder); ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// readRepository reads, once, the Git common directories of the scope's
// worktrees and the worktree folders themselves.
func (m *scopeMemo) readRepository() {
	if m.commonsOK {
		return
	}
	m.commonsOK = true
	for _, root := range m.scope.Folders {
		folder := filepath.FromSlash(root)
		if info, err := os.Stat(folder); err == nil && info.IsDir() {
			m.roots = append(m.roots, info)
			m.rootNames = append(m.rootNames, root)
		}
		if common := gitCommonDir(folder); common != "" {
			if info, err := os.Stat(common); err == nil {
				m.commons = append(m.commons, info)
			}
		}
	}
}

// sharesRepository says whether the checkout at dir has the Git common
// directory of the scope's worktrees, compared as files; known is false when
// dir's cannot be read or the scope's are not known.
func (m *scopeMemo) sharesRepository(dir string) (shares, known bool) {
	m.readRepository()
	if len(m.commons) == 0 {
		return false, false
	}
	common := gitCommonDir(dir)
	info, err := os.Stat(common)
	if common == "" || err != nil {
		return false, false
	}
	return slices.ContainsFunc(m.commons, func(mine os.FileInfo) bool { return os.SameFile(mine, info) }), true
}

// otherRepository says whether the checkout at dir belongs to another Git
// repository directory than the scope's, and is set up with cxt.
func (m *scopeMemo) otherRepository(dir string) bool {
	if shares, known := m.sharesRepository(dir); shares || !known {
		return false
	}
	common := gitCommonDir(dir)
	setUp := func(root string) bool {
		head, err := os.Lstat(filepath.Join(root, ".cxt", "HEAD"))
		return err == nil && head.Mode().IsRegular()
	}
	return setUp(dir) || filepath.Base(common) == ".git" && setUp(filepath.Dir(common))
}

// gitCommonDir is the Git common directory of the checkout at dir, read
// from its .git folder or file as Git writes them; empty when it cannot be
// read.
func gitCommonDir(dir string) string {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	b, err := os.ReadFile(dotGit)
	if err != nil || len(b) > 4096 {
		return ""
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return ""
	}
	gitDir = strings.TrimSpace(gitDir)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	if c, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil && len(c) < 4096 {
		common := strings.TrimSpace(string(c))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
		return filepath.Clean(common)
	}
	return filepath.Clean(gitDir)
}

func (m *scopeMemo) holds(folder string) bool {
	if folder == "" {
		return false
	}
	held, known := m.known[folder]
	if !known {
		held = m.scope.Holds(platform.FolderKey(folder)) || m.linkedWorktree(folder)
		m.known[folder] = held
	}
	return held
}

// linkedWorktree says whether folder is in one of the repository's
// worktrees reached through a link: a symbolic link, or on Windows a
// junction, to the worktree or to a folder above it. Claude Code and Codex
// on Windows record the folder as it was opened, and since Go 1.23
// filepath.EvalSymlinks does not resolve a junction, so the worktrees' own
// aliases do not cover it. The checkout holding folder is found by its .git
// and compared with the worktrees as files, by its Git common directory and
// by its own folder, never by how a path is spelled; its spelling is then
// kept as an alias of that worktree, so that the report places its records
// there. A folder that no longer exists is not found this way, and network
// folders (//server/share) are not looked at: an unreachable one can keep
// each look waiting for long.
func (m *scopeMemo) linkedWorktree(folder string) bool {
	if !filepath.IsAbs(folder) || strings.HasPrefix(filepath.ToSlash(folder), "//") {
		return false
	}
	dir := checkoutHolding(folder)
	if dir == "" {
		return false
	}
	if shares, _ := m.sharesRepository(dir); !shares {
		return false
	}
	here, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for index, root := range m.roots {
		if !os.SameFile(root, here) {
			continue
		}
		alias := domain.FolderAlias{Folder: platform.FolderKey(dir), Root: m.rootNames[index]}
		if !slices.Contains(m.aliases, alias) {
			m.aliases = append(m.aliases, alias)
		}
		return true
	}
	return false
}

// giveAliases adds to batch the aliases found while reading it.
func (m *scopeMemo) giveAliases(batch *domain.SessionRecordBatch) {
	batch.AddFolderAliases(m.aliases...)
}

// claudeOrigin reads where a record was written from the entrypoint Claude
// Code wrote on it. Only values that say so are read: "remote", and
// "remote_" with what started it ("remote_desktop" for a cloud session
// started from the desktop app), is a cloud session; "cli" and the desktop
// and editor apps are Claude Code on a computer of the user's. Any other
// value, or none, says nothing.
func claudeOrigin(entrypoint string) domain.SessionOrigin {
	if strings.HasPrefix(entrypoint, "remote_") {
		return domain.SessionOriginCloud
	}
	switch entrypoint {
	case "remote":
		return domain.SessionOriginCloud
	case "cli", "claude-desktop", "claude-vscode":
		return domain.SessionOriginLocal
	}
	return ""
}
