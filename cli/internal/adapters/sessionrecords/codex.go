package sessionrecords

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SQLiteRows runs one reading query against a database file and passes each
// result row, a JSON object keyed by column name, to row.
type SQLiteRows func(ctx context.Context, database, query string, row func(json.RawMessage) error) error

// errSQLiteMissing reports that the sqlite3 program is not installed.
var errSQLiteMissing = errors.New("sqlite3 program not found")

// CodexRecords reads the thread databases Codex keeps in its home directory:
//
//	state_<n>.sqlite            threads, and which thread spawned which
//	thread_history_<n>.sqlite   the items of each thread
//	session_index.jsonl         when each thread was named
//
// The number in a file name is the tool's format version. The newest of each
// is read; a query that no longer fits it is reported as an unread record.
type CodexRecords struct {
	home      string
	rows      SQLiteRows
	normalize func(string) string
	// cache is the directory of the read cache; empty reads the databases anew.
	cache string
	// split reads the folders of the threads' commands in several ranges at
	// the same time (InRanges).
	split bool
	// now is the clock the cache tells the age of its entry by; nil is the
	// computer's.
	now func() time.Time
}

// NewCodexRecords reads the databases under the Codex home directory with the
// sqlite3 program, as the other Codex readers do, so no database driver is
// built in. normalize turns a remote address into the form the scope's origin
// is in.
func NewCodexRecords(home string, normalize func(string) string) *CodexRecords {
	return &CodexRecords{home: home, rows: sqliteProgramRows, normalize: normalize, now: time.Now}
}

// WithCache keeps what the databases gave for a repository under dir and
// reads them again only when one of the database files, or its write-ahead
// log, changed in size or modification time, and whole again once a day
// while they change. Without it nothing is written anywhere.
func (r *CodexRecords) WithCache(dir string) *CodexRecords {
	r.cache = dir
	return r
}

// InRanges reads the folders the threads' commands ran in, which takes a
// read of the whole history, from several ranges of its rows at the same
// time. It gives what one statement gives, and gives way to that one when a
// range cannot be read.
func (r *CodexRecords) InRanges() *CodexRecords {
	r.split = true
	return r
}

// databaseStamps is what the database files and their write-ahead logs look
// like now. A log that does not exist is part of the answer.
func databaseStamps(paths ...string) []sourceStamp {
	var stamps []sourceStamp
	for _, path := range paths {
		if path == "" {
			continue
		}
		for _, file := range []string{path, path + "-wal"} {
			stamp, _ := stampOf(file)
			stamps = append(stamps, stamp)
		}
	}
	return stamps
}

// sqliteProgramRows opens the database read-only and reads content that is
// still in its write-ahead log. cxt writes nothing.
//
// SQLite itself creates lock files beside a write-ahead-logged database when it
// opens one that has none, even read-only. A database with nothing in its log
// is therefore opened as immutable, which reads the same content and creates no
// file. A log with content means a writer already keeps those files.
//
// A writer that closes its last connection, or recovers the log after it was
// killed, locks the database for a moment. The program waits for that lock,
// up to sqliteBusyWait, instead of failing at once.
//
// The statement is given to the program on its standard input, not as an
// argument: an argument is limited in length (128 KiB on Linux), and a
// statement that names many threads is longer.
func sqliteProgramRows(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
	program, err := exec.LookPath("sqlite3")
	if err != nil {
		return errSQLiteMissing
	}
	target := database
	if sqliteOpensImmutable(database) {
		target = sqliteImmutableURI(database, runtime.GOOS == "windows")
		if opened, ok := ctx.Value(sqliteImmutableKey{}).(func()); ok {
			opened()
		}
	}
	cmd := exec.CommandContext(ctx, program, "-readonly", "-json", "-cmd", ".timeout "+strconv.Itoa(sqliteBusyWait), target)
	cmd.Stdin = strings.NewReader(query)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	decodeErr := decodeJSONRows(stdout, row)
	// Drain what is left so the program can exit even when decoding stopped.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 200 {
			message = message[:200]
		}
		return fmt.Errorf("sqlite3: %s", message)
	}
	return decodeErr
}

// sqliteBusyWait is how many milliseconds a statement waits for a database
// another program has locked.
const sqliteBusyWait = 3000

// sqliteImmutableURI is the SQLite URI that opens database as immutable.
// SQLite reads what follows file:// up to the next '/' as an authority and
// accepts only "" or "localhost" there, so a Windows path must be written
// file:///C:/Users/...: the URI url.URL makes of the path C:\Users\... is
// file://C:%5CUsers%5C..., which sqlite3 refuses with "invalid uri
// authority". windows is whether database is a Windows path; on Unix the URI
// is exactly what url.URL makes of the path.
func sqliteImmutableURI(database string, windows bool) string {
	path := database
	if windows {
		path = strings.ReplaceAll(path, `\`, "/")
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
	}
	return (&url.URL{Scheme: "file", Path: path}).String() + "?immutable=1"
}

// sqliteOpensImmutable reports whether sqliteProgramRows opens the database as
// immutable now: when its write-ahead log is empty or there is none. Such a
// read takes no lock, so a writer that starts during it can give it a torn
// view.
func sqliteOpensImmutable(database string) bool {
	info, err := os.Stat(database + "-wal")
	return err != nil || info.Size() == 0
}

// sqliteImmutableKey is the context key of a function that sqliteProgramRows
// calls when it opens the database as immutable, so that the caller knows how
// the statement read the file from the one decision that opened it.
type sqliteImmutableKey struct{}

// reportImmutable returns a context in which sqliteProgramRows calls opened
// whenever it opens a database as immutable.
func reportImmutable(ctx context.Context, opened func()) context.Context {
	return context.WithValue(ctx, sqliteImmutableKey{}, opened)
}

// sqliteBusy reports whether err is a database another program kept locked
// for longer than a statement waits.
func sqliteBusy(err error) bool {
	message := err.Error()
	return strings.Contains(message, "database is locked") || strings.Contains(message, "database is busy") ||
		strings.Contains(message, "database table is locked") || strings.Contains(message, "locking protocol")
}

// decodeJSONRows reads a JSON array of objects one row at a time. A query with
// no result prints nothing at all.
func decodeJSONRows(r io.Reader, row func(json.RawMessage) error) error {
	decoder := json.NewDecoder(r)
	if _, err := decoder.Token(); err != nil {
		if err == io.EOF {
			return nil
		}
		return err
	}
	for decoder.More() {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return err
		}
		if err := row(raw); err != nil {
			return err
		}
	}
	return nil
}

var codexThreadID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,128}$`)

type codexThread struct {
	ID          string  `json:"id"`
	Cwd         string  `json:"cwd"`
	OriginURL   *string `json:"git_origin_url"`
	CreatedAtMs *int64  `json:"created_at_ms"`
	HistoryMode *string `json:"history_mode"`
}

type codexItemRow struct {
	ThreadID      string   `json:"thread_id"`
	TurnID        string   `json:"turn_id"`
	ItemID        string   `json:"item_id"`
	ItemType      string   `json:"item_type"`
	CreatedAtMs   int64    `json:"created_at_ms"`
	StartedAtMs   *int64   `json:"started_at_ms"`
	CompletedAtMs *int64   `json:"completed_at_ms"`
	Cwd           *string  `json:"cwd"`
	DurationMs    *float64 `json:"duration_ms"`
	Output        *string  `json:"output"`
	Tool          *string  `json:"tool"`
	Sender        *string  `json:"sender"`
	Receivers     *string  `json:"receivers"`
	Status        *string  `json:"status"`
}

const codexItemColumns = `thread_id, turn_id, item_id, item_type, created_at_ms, started_at_ms, completed_at_ms,
 CASE WHEN item_type='commandExecution' THEN json_extract(item_json,'$.cwd') END AS cwd,
 CASE WHEN item_type='commandExecution' THEN json_extract(item_json,'$.durationMs') END AS duration_ms,
 CASE WHEN item_type='commandExecution' THEN json_extract(item_json,'$.aggregatedOutput') END AS output,
 CASE WHEN item_type='collabAgentToolCall' THEN json_extract(item_json,'$.tool') END AS tool,
 CASE WHEN item_type='collabAgentToolCall' THEN json_extract(item_json,'$.senderThreadId') END AS sender,
 CASE WHEN item_type='collabAgentToolCall' THEN json_extract(item_json,'$.receiverThreadIds') END AS receivers,
 CASE WHEN item_type='collabAgentToolCall' THEN json_extract(item_json,'$.status') END AS status`

// codexItemBatch bounds how many threads one items query names.
const codexItemBatch = 100

// ReadSessionRecords returns the threads that worked inside the repository. A
// thread belongs to it when its starting folder or the folder of one of its
// commands is inside a worktree. The one fallback is the remote address the
// tool recorded for the thread, for a thread whose folder is no longer one.
func (r *CodexRecords) ReadSessionRecords(ctx context.Context, scope domain.SessionRecordScope) (domain.SessionRecordBatch, error) {
	state := latestVersionedFile(r.home, "state_", ".sqlite")
	if r.cache == "" || state == "" {
		inScope := newScopeMemo(scope)
		batch, _, err := r.read(ctx, scope, inScope)
		inScope.giveAliases(&batch)
		r.addRollouts(&batch)
		r.addNames(ctx, &batch)
		inScope.markCodexSaid(&batch)
		return batch, err
	}
	batch, err := r.readWithCache(ctx, scope, state, latestVersionedFile(r.home, "thread_history_", ".sqlite"))
	r.addRollouts(&batch)
	r.addNames(ctx, &batch)
	newScopeMemo(scope).markCodexSaid(&batch)
	return batch, err
}

// codexCacheKey names the one cache entry of a repository's clone on this
// computer: the Codex home, the clone's main worktree (Git lists it first)
// and its origin. It leaves out the other worktrees on purpose. They come and
// go, often once per agent session, and an entry named after all of them
// would leave a new file of the whole history behind at every change. The
// entry holds every thread with the folders its commands ran in, so a scope
// that changed is answered from the same entry.
func codexCacheKey(home string, scope domain.SessionRecordScope) string {
	clone := ""
	if len(scope.Folders) > 0 {
		clone = scope.Folders[0]
	}
	key := home + "\x00" + clone + "\x00" + scope.Origin
	if scope.CaseInsensitive {
		// An answer kept for a scope compared with case is not one for the
		// same folders compared without (codexAnswer keeps no flag).
		key += "\x00case-insensitive"
	}
	return key
}

// What the readers say of what they could not read.
const (
	codexUnsafeIDReason = "a thread identifier cannot be used in a query, so its items were not read"
	codexMissingSQLite  = "the sqlite3 program is not installed, so the thread database was not read"
	codexLockedReason   = "another program kept the thread database locked for longer than cxt waits, so it was not read: "
)

func codexUndecodedReason(count int) string {
	return strconv.Itoa(count) + " thread item(s) could not be decoded"
}

func codexLegacyReason(id string) string {
	return "thread " + id + " keeps its history in an older rollout file, which this command does not read"
}

// The queries of the thread list. Both readers use them as they are.
const (
	codexThreadsQuery = "SELECT id, cwd, git_origin_url, created_at_ms, history_mode FROM threads ORDER BY id"
	codexEdgesQuery   = "SELECT parent_thread_id, child_thread_id FROM thread_spawn_edges ORDER BY child_thread_id"
	// codexWithRowsQuery lists the threads that have rows, from an index.
	codexWithRowsQuery = "SELECT DISTINCT thread_id FROM thread_items"
)

// codexUnlisted are the threads of withRows that are not in the thread list:
// their items were written before their thread, or their thread was removed
// and its rows were not. Neither reader reads their rows, which belong to no
// session, so a row of theirs that cannot be read does not fail a read.
func codexUnlisted(threads []codexThread, withRows []string) []string {
	listed := make(map[string]bool, len(threads))
	for _, thread := range threads {
		listed[thread.ID] = true
	}
	var unlisted []string
	for _, id := range withRows {
		if !listed[id] {
			unlisted = append(unlisted, id)
		}
	}
	sort.Strings(unlisted)
	return unlisted
}

// codexLeavingOut is the clause that leaves out the rows of the threads
// named, joined to a statement by join, or nothing when none is named.
func codexLeavingOut(join, column string, ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	values := make([]string, len(ids))
	for index, id := range ids {
		values[index] = codexSQLText(id)
	}
	return " " + join + " " + column + " NOT IN (" + strings.Join(values, ", ") + ")"
}

// codexFailure is what both readers say of a statement that failed against
// source.
func codexFailure(ctx context.Context, home string, rows SQLiteRows, source string, err error) domain.UnreadSessionRecord {
	reason := codexMissingSQLite
	if !errors.Is(err, errSQLiteMissing) {
		reason = codexReadFailure(ctx, home, rows, err)
	}
	return domain.UnreadSessionRecord{Provider: domain.ProviderCodex, Source: source, Reason: reason}
}

// readThreads reads the thread list and which thread spawned which.
func readThreads(ctx context.Context, rows SQLiteRows, state string) ([]codexThread, map[string]string, error) {
	var threads []codexThread
	err := rows(ctx, state, codexThreadsQuery, func(raw json.RawMessage) error {
		var thread codexThread
		if err := json.Unmarshal(raw, &thread); err != nil {
			return err
		}
		thread.Cwd = platform.FolderKey(thread.Cwd)
		threads = append(threads, thread)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	parents := map[string]string{}
	err = rows(ctx, state, codexEdgesQuery, func(raw json.RawMessage) error {
		var edge struct {
			Parent string `json:"parent_thread_id"`
			Child  string `json:"child_thread_id"`
		}
		if err := json.Unmarshal(raw, &edge); err != nil {
			return err
		}
		parents[edge.Child] = edge.Parent
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return threads, parents, nil
}

// read reads every thread of the scope from the databases. It is what a
// reader without a cache does, and what the cache gives way to whenever it
// cannot be sure of its answer. retry is whether a statement failed, so that
// the answer depends on more than what the database files hold.
func (r *CodexRecords) read(ctx context.Context, scope domain.SessionRecordScope, inScope *scopeMemo) (batch domain.SessionRecordBatch, retry bool, err error) {
	unread := func(source, reason string) {
		batch.Unread = append(batch.Unread, domain.UnreadSessionRecord{Provider: domain.ProviderCodex, Source: source, Reason: reason})
	}
	failed := func(source string, err error) (domain.SessionRecordBatch, bool, error) {
		if ctx.Err() != nil {
			return domain.SessionRecordBatch{}, true, ctx.Err()
		}
		batch.Unread = append(batch.Unread, codexFailure(ctx, r.home, r.rows, source, err))
		return batch, true, nil
	}

	state := latestVersionedFile(r.home, "state_", ".sqlite")
	history := latestVersionedFile(r.home, "thread_history_", ".sqlite")
	if state == "" {
		// Without the thread database there is no list of threads to place in a
		// repository. Older rollout files are a different format.
		if rollouts := filepath.Join(r.home, "sessions"); hasEntries(rollouts) {
			unread(rollouts, "Codex rollout files are not read by this command")
		}
		return batch, false, nil
	}

	threads, parents, err := readThreads(ctx, r.rows, state)
	if err != nil {
		return failed(state, err)
	}

	byFolder := map[string]bool{}
	if history != "" {
		var withRows []string
		err = r.rows(ctx, history, codexWithRowsQuery, func(raw json.RawMessage) error {
			var thread struct {
				ID string `json:"thread_id"`
			}
			if err := json.Unmarshal(raw, &thread); err != nil {
				return err
			}
			withRows = append(withRows, thread.ID)
			return nil
		})
		if err != nil {
			return failed(history, err)
		}
		used, err := r.commandFolders(ctx, history, codexLeavingOut("AND", "thread_id", codexUnlisted(threads, withRows)))
		if err != nil {
			return failed(history, err)
		}
		for _, each := range used {
			if each.Cwd != nil && inScope.holds(*each.Cwd) {
				byFolder[each.ThreadID] = true
			}
		}
	}

	sessions := map[string]*domain.RecordedSession{}
	legacy := map[string]bool{}
	var ids []string
	for _, thread := range threads {
		rule := domain.SessionScopeRule("")
		switch {
		case inScope.holds(thread.Cwd) || byFolder[thread.ID]:
			rule = domain.SessionScopeFolder
		case scope.Origin != "" && thread.OriginURL != nil && *thread.OriginURL != "" && r.normalize(*thread.OriginURL) == scope.Origin && !inScope.inOtherCheckout(thread.Cwd):
			rule = domain.SessionScopeOriginURL
		default:
			continue
		}
		if !codexThreadID.MatchString(thread.ID) {
			unread(state, codexUnsafeIDReason)
			continue
		}
		session := &domain.RecordedSession{Provider: domain.ProviderCodex, ID: thread.ID, StartFolder: thread.Cwd, Scope: rule}
		if thread.CreatedAtMs != nil {
			session.StartedMs = *thread.CreatedAtMs
		}
		if parent, spawned := parents[thread.ID]; spawned {
			session.Sub, session.Parent = true, parent
		}
		sessions[thread.ID] = session
		legacy[thread.ID] = thread.HistoryMode != nil && *thread.HistoryMode == "legacy"
		ids = append(ids, thread.ID)
	}
	sort.Strings(ids)

	undecoded := 0
	for first := 0; history != "" && first < len(ids); first += codexItemBatch {
		last := min(first+codexItemBatch, len(ids))
		query := "SELECT " + codexItemColumns + " FROM thread_items WHERE thread_id IN ('" + strings.Join(ids[first:last], "','") + "') ORDER BY thread_id, rollout_ordinal"
		err := r.rows(ctx, history, query, func(raw json.RawMessage) error {
			var row codexItemRow
			if json.Unmarshal(raw, &row) != nil || row.ItemID == "" || sessions[row.ThreadID] == nil {
				undecoded++
				return nil
			}
			item, call := codexItem(row)
			session := sessions[row.ThreadID]
			session.Items = append(session.Items, item)
			if call != nil {
				batch.Calls = append(batch.Calls, *call)
				if call.Tool == "spawnAgent" {
					for _, child := range call.To {
						// The item that made the recorded spawning call marks
						// where in the parent the spawned thread begins.
						if spawned := sessions[child]; spawned != nil && spawned.Parent == row.ThreadID && spawned.SpawnItem == "" {
							spawned.SpawnItem = item.ID
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			return failed(history, err)
		}
	}
	if undecoded > 0 {
		unread(history, codexUndecodedReason(undecoded))
	}
	for _, id := range ids {
		session := sessions[id]
		if len(session.Items) == 0 && legacy[id] {
			unread(state, codexLegacyReason(id))
		}
		batch.Sessions = append(batch.Sessions, *session)
	}
	return batch, false, nil
}

// codexUsedFolder is a folder a command of a thread ran in.
type codexUsedFolder struct {
	ThreadID string  `json:"thread_id"`
	Cwd      *string `json:"cwd"`
}

// commandFolders reads the folders the commands of every thread ran in.
// leavingOut is a clause that leaves threads out.
func (r *CodexRecords) commandFolders(ctx context.Context, history, leavingOut string) ([]codexUsedFolder, error) {
	read := func(where string) ([]codexUsedFolder, error) {
		var folders []codexUsedFolder
		query := "SELECT DISTINCT thread_id, json_extract(item_json,'$.cwd') AS cwd FROM thread_items WHERE item_type='commandExecution'" + leavingOut + where
		err := r.rows(ctx, history, query, func(raw json.RawMessage) error {
			var used codexUsedFolder
			if err := json.Unmarshal(raw, &used); err != nil {
				return err
			}
			folders = append(folders, used)
			return nil
		})
		return folders, err
	}
	if !r.split {
		return read("")
	}
	ranges := r.rowRanges(ctx, history, min(8, runtime.GOMAXPROCS(0)))
	if len(ranges) < 2 {
		return read("")
	}
	parts, errs := make([][]codexUsedFolder, len(ranges)), make([]error, len(ranges))
	claudeEach(len(ranges), func(index int) { parts[index], errs[index] = read(ranges[index]) })
	var folders []codexUsedFolder
	for index, part := range parts {
		if errs[index] != nil {
			return read("")
		}
		folders = append(folders, part...)
	}
	return folders, nil
}

// rowRanges are clauses that cut the history's rows into n ranges, which
// together hold every row there is and every row written meanwhile. There are
// none when the rows cannot be cut.
func (r *CodexRecords) rowRanges(ctx context.Context, history string, n int) []string {
	var ends struct {
		First *int64 `json:"first"`
		Last  *int64 `json:"last"`
	}
	err := r.rows(ctx, history, "SELECT (SELECT min(rowid) FROM thread_items) AS first, (SELECT max(rowid) FROM thread_items) AS last", func(raw json.RawMessage) error {
		return json.Unmarshal(raw, &ends)
	})
	if err != nil || ends.First == nil || ends.Last == nil || n < 2 {
		return nil
	}
	step := (*ends.Last - *ends.First) / int64(n)
	if step < 1 {
		return nil
	}
	ranges := make([]string, n)
	for index := range ranges {
		from, to := *ends.First+step*int64(index), *ends.First+step*int64(index+1)
		if index > 0 {
			ranges[index] += " AND rowid >= " + strconv.FormatInt(from, 10)
		}
		if index < n-1 {
			ranges[index] += " AND rowid < " + strconv.FormatInt(to, 10)
		}
	}
	return ranges
}

// codexItem turns one thread item into a record. Its identifier joins the turn
// and item identifiers, which together identify an item within a thread.
func codexItem(row codexItemRow) (domain.RecordedItem, *domain.RecordedAgentCall) {
	item := domain.RecordedItem{ID: row.TurnID + "/" + row.ItemID, Turn: row.TurnID, AtMs: row.CreatedAtMs}
	switch row.ItemType {
	case "commandExecution":
		command := domain.RecordedCommand{StartedMs: row.CreatedAtMs}
		if row.StartedAtMs != nil {
			command.StartedMs = *row.StartedAtMs
		}
		command.EndedMs = command.StartedMs
		switch {
		case row.CompletedAtMs != nil:
			command.EndedMs = *row.CompletedAtMs
		case row.DurationMs != nil:
			command.EndedMs += int64(*row.DurationMs)
		}
		if row.Cwd != nil {
			folder := platform.FolderKey(*row.Cwd)
			command.Folder, item.Folder = folder, folder
		}
		if row.Output != nil {
			command.Tokens = domain.CommitNumberTokens(*row.Output)
		}
		item.Commands = []domain.RecordedCommand{command}
	case "collabAgentToolCall":
		call := &domain.RecordedAgentCall{Provider: domain.ProviderCodex, From: row.ThreadID, AtMs: row.CreatedAtMs, Item: item.ID}
		if row.Tool != nil {
			call.Tool = *row.Tool
		}
		if row.Sender != nil && *row.Sender != "" {
			call.From = *row.Sender
		}
		if row.Status != nil {
			call.Status = *row.Status
		}
		if row.Receivers != nil {
			_ = json.Unmarshal([]byte(*row.Receivers), &call.To)
		}
		return item, call
	}
	return item, nil
}

// latestVersionedFile returns the file <prefix><n><suffix> with the largest n.
func latestVersionedFile(dir, prefix, suffix string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestVersion := "", -1
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		version, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix))
		if err == nil && version > bestVersion {
			best, bestVersion = filepath.Join(dir, name), version
		}
	}
	return best
}

func hasEntries(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}
