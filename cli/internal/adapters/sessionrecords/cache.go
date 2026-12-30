package sessionrecords

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A read cache keeps what a reader made of a source that has not changed
// since, so that a run reads again only what changed. It holds what the
// tool-neutral records hold, and where each record was in its source, and
// nothing more: identifiers, times, folders, remote addresses, branch names,
// commit-number candidates, token counts, positions, the titles of the sessions
// and what the text of a message still waiting hashes to. No conversation text
// is in it.
//
// It is only a shortcut. An entry is used when the source it was read from
// still has the same size and modification time, and a missing, unreadable or
// outdated entry means reading the source again.

// recordCacheVersion changes whenever a reader would make something else of
// the same source. On Windows it is apart from the Unix numbers
// (windowsRecordCaches): a Windows preview before folders went through
// platform.FolderKey kept them as Claude Code and Codex wrote them
// (C:\...), and entries it wrote must be read again.
const recordCacheVersion = 3 + windowsRecordCaches

// sourceStamp is what a source looked like when it was read.
type sourceStamp struct {
	Path      string
	Size      int64
	ModTimeNs int64
}

func stampOf(path string) (sourceStamp, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return sourceStamp{Path: path}, false
	}
	return sourceStamp{Path: path, Size: info.Size(), ModTimeNs: info.ModTime().UnixNano()}, true
}

func cacheFile(dir, kind, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, kind+"-"+hex.EncodeToString(sum[:])+".gob")
}

func loadCache(path string, into any) bool {
	file, err := platform.OpenShared(path)
	if err != nil {
		return false
	}
	defer file.Close()
	return gob.NewDecoder(bufio.NewReader(file)).Decode(into) == nil
}

// storeCache writes an entry for this user only, in place of the one at
// path, and reports whether it did. A failure is not an error of the read:
// the next run reads the source again.
func storeCache(path string, value any) bool {
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return false
	}
	temp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return false
	}
	defer os.Remove(temp.Name())
	buffered := bufio.NewWriter(temp)
	encodeErr := gob.NewEncoder(buffered).Encode(value)
	flushErr := buffered.Flush()
	chmodErr := temp.Chmod(0o600)
	if temp.Close() != nil || encodeErr != nil || flushErr != nil || chmodErr != nil {
		return false
	}
	return platform.Rename(temp.Name(), path) == nil
}

// claudeCacheLayout changes whenever the Claude Code reader makes something
// else of the same session file, as when it began reading each answer's
// token usage (layout 1) and where each command's own text took it and what
// it committed (layout 2), where each record was written (layout 3), the
// files each record's file-writing calls name (layout 4), the session's title
// (layout 5), and when a message that waited was written and which records hold
// a report (layout 6). An entry of another layout, such as one an earlier cxt
// wrote, is read again from the file and replaced. It is the Claude reader's
// own, so that the Codex cache, which recordCacheVersion also guards and which
// takes much longer to make again, is kept.
const claudeCacheLayout = 6

// claudeFileCache is a parsed session file with the stamp it was parsed at.
// Calls holds every tool call of the file, so that one entry answers a read
// for any set of wanted calls. Runs holds the workflow runs the file's tool
// results name, with the call that started each.
type claudeFileCache struct {
	Version int
	// Layout is claudeCacheLayout; an entry from before it has none.
	Layout  int
	Stamp   sourceStamp
	Session string
	Items   []domain.RecordedItem
	// Origins is where each of Items was written, in the same order.
	Origins []domain.SessionOrigin
	// Wrote is the files each of Items' calls wrote, in the same order.
	Wrote [][]string
	// Said is when each of Items was said (domain.RecordedItem.Said), in the
	// same order.
	Said  []int64
	Calls map[string]string
	Runs  map[string]claudeRun
	// Tasks and Reports are what the file says of work in the background and
	// of sub-agents (claude_reports.go).
	Tasks        map[string]string
	Reports      []claudeReport
	BadLines     int
	FirstBadLine int
	BadEntries   int
	// Titles is what the file says of the session's title, and Remote the
	// cloud session it was read as a file of.
	Titles claudeTitles
	Remote string
	// Where the read ended, for a later read of the same file to go on from
	// when the file only grew: how many bytes of whole lines were read and
	// what they hash to, how many lines they were, the turn the last record
	// belonged to, and the commands that had started and not ended.
	Offset     int64
	PrefixHash []byte
	Lines      int
	Turn       string
	Pending    map[string]claudeCachedCommand
	// Asked are the calls for the session's title without an answer.
	Asked map[string]bool
	// Asks are the calls that are to give a report.
	Asks map[string]claudeAsk
	// Queue is the messages that waited, each by what its text hashes to.
	Queue claudeQueue
}

// claudeCachedCommand is a command that had started when a read ended, with
// what its text says of where it ran.
type claudeCachedCommand struct {
	StartedMs int64
	Folder    string
	Moved     bool
	Folders   []string
	Commits   []domain.CommandCommit
}

// codexCacheLayout changes whenever a Codex cache entry is laid out another
// way, or holds what an earlier cxt could have made otherwise. An entry of
// another layout, such as one an earlier cxt wrote, is read again from the
// databases and replaced. Layout 3 tells whether the entry is still what
// whole reads made (AsBuilt), and holds no thread whose identifier was
// printed otherwise than it is stored (codexPrinted).
const codexCacheLayout = 3

// codexCache is what the Codex databases held for one clone when they were
// last read: the thread list, and the rows of each thread with what the read
// made of them. It holds every thread, not only the threads of one scope, so
// that a worktree that comes or goes needs no item to be read again.
type codexCache struct {
	Version int
	Layout  int
	State   string
	History string
	// Before is what the database files looked like before the read that
	// made the entry, so that a database that changed during that read is
	// looked at again by the next one. An earlier cxt keeps its own stamps
	// under another name and so never takes this entry for one of its own.
	Before []sourceStamp
	// Schema names the layout of the history database and the migrations
	// Codex applied to it. When it changes, every thread is read again:
	// a migration may rewrite rows without anything else showing it.
	Schema string
	// Migrations is whether the history database records its migrations.
	Migrations bool
	// BuiltNs is when, in nanoseconds since 1970, the run began that last
	// made the entry of a whole read of the databases: the first read, one
	// after a migration, and the one made a day or more after the last once
	// the databases changed (codexRebuildAfter). A read of the reader without
	// a cache is not one. Writing the whole entry again from what it holds
	// reads nothing and leaves it as it is. TriedNs is when the run began
	// that last tried to make the entry of a whole read since one did, or
	// zero.
	BuiltNs, TriedNs int64
	// AsBuilt is whether the entry is still what whole reads made of the
	// database files of Before: no run went on from it since to files that
	// had changed, of which it would have read only what changed. Reading
	// the same files whole again would read the same, so no whole read is
	// made while they stay the same (rebuildDue).
	AsBuilt bool
	Threads []codexThread
	Parents map[string]string
	// Entries holds each thread of Threads that has rows.
	Entries map[string]*codexEntry
}

// codexAnswerKind names the cache file of what the reader without a cache
// said for a clone (codexAnswer), beside the clone's Codex entry.
const codexAnswerKind = "codexanswer"

// codexAnswer is what the reader without a cache said for one scope when the
// cache gave way to it, with the stamps of the database files it read, as
// the cache before this one kept every answer. The same files make that
// reader say the same, so it is said again while they and the scope stay the
// same, and a run the cache answers removes it.
type codexAnswer struct {
	Version int
	Before  []sourceStamp
	Scope   SessionRecordScope
	Batch   domain.SessionRecordBatch
}

// SessionRecordScope is the scope a codexAnswer was said for, in the shape
// the files have always had: gob writes each type's name and fields into the
// file, so domain.SessionRecordScope, which gained CaseInsensitive, would
// change the bytes of every answer written on Unix. Whether the scope
// compares folders without case is part of the answer's name instead
// (codexCacheKey). The name is the domain type's, as gob wrote it before.
type SessionRecordScope struct {
	Folders []string
	Origin  string
}

// loadCodexAnswer reads what the reader without a cache said for scope from
// the database files that before stamps, or reports that it is not kept.
func loadCodexAnswer(path string, scope domain.SessionRecordScope, before []sourceStamp) (domain.SessionRecordBatch, bool) {
	var kept codexAnswer
	if !loadCache(path, &kept) || kept.Version != recordCacheVersion || !sameStamps(kept.Before, before) ||
		kept.Scope.Origin != scope.Origin || !slices.Equal(kept.Scope.Folders, scope.Folders) {
		return domain.SessionRecordBatch{}, false
	}
	return kept.Batch, true
}

// codexSignal is what the indexes of thread_items tell about one thread's
// rows without reading a row: how many there are, the largest rollout and
// update ordinal, the sum of the update ordinals and how many of them are
// zero, and the largest, the sum and the smallest of the row numbers SQLite
// gave the rows. Codex writes a new item, or the newer state of one, with a
// newer update ordinal. A row deleted, or written again in place of one
// deleted, changes the row numbers unless SQLite gave the new row the number
// of the old, which a codexEntry's Above tells it cannot have.
type codexSignal struct {
	Count, MaxRollout, MaxUpdate, SumUpdate, ZeroUpdates, MaxRowID, SumRowID, MinRowID int64
}

// codexEntry is one thread's rows as one statement read them, with the
// signal the same statement read. Rows are in rollout order.
type codexEntry struct {
	Signal codexSignal
	// Items is whether the rows hold their items. A thread outside every
	// scope this clone was read for holds only the folders of its commands;
	// its items are read once it is in a scope, and kept from then on.
	Items   bool
	Rows    []codexRow
	Folders []string
	// Above is another thread that had a row above the first row of this
	// thread in a state of the database that held the rows kept here, or
	// nothing (codexWitness).
	Above string
}

// codexRow is one row of thread_items.
type codexRow struct {
	RowID, Rollout, Update int64
	// Folder is one more than the index in the entry's Folders of the folder
	// a command recorded, and zero for any other row.
	Folder int32
	// Undecoded is a row whose item could not be decoded. Open is one that
	// may still be completed: a command without an end, a call in progress.
	Undecoded bool
	Open      bool
	Item      domain.RecordedItem
	Call      *domain.RecordedAgentCall
	// folder is the folder while the entry is made.
	folder string
}

// A Codex entry is kept as a log in one file: the whole entry, as storeCache
// writes it, then what each later run changed, appended. A run that changed a
// thread writes the rows of it that changed, and a run that saw a thread
// added, changed or gone writes that thread, not the whole history or the
// whole thread list again; one in which no thread changed writes only the
// stamps it read the databases with, so that the next run asks nothing while
// they stay the same. Every load applies every change, and a change of a
// thread's rows is applied by merging them with all the rows of the thread.
// So once the changes add up to a quarter of the whole entry, or applying
// them would merge more rows than the whole entry holds, the next run that
// changes something writes the whole entry anew without them; so does the
// run that makes the entry of a whole read a day after the last. An earlier
// cxt reads the whole entry at the start, finds no stamps of its own in it
// and reads the databases itself.

// codexChange is what one run changed in the entry: the stamps and schema it
// read the databases with, when the entry was last made of a whole read and
// last tried to be, and whether it is still what whole reads made, the thread
// list when it changed (whole, or as the threads and spawn edges that
// changed), the threads that changed, each as its whole entry or as the rows
// of it that changed, and the threads that are gone.
type codexChange struct {
	Before           []sourceStamp
	Schema           string
	Migrations       bool
	BuiltNs, TriedNs int64
	AsBuilt          bool
	NewThreads       bool
	Threads          []codexThread
	Parents          map[string]string
	List             *codexListChange
	Entries          map[string]*codexEntry
	Rows             map[string]*codexRowsChange
	Removed          []string
}

// codexListChange is the thread list as what differs from the list before
// it: the threads added or changed and those gone, and the spawn edges added
// or changed and the threads whose edge is gone.
type codexListChange struct {
	Threads  []codexThread
	Gone     []string
	Parents  map[string]string
	Orphaned []string
}

// codexListChangeOf is the thread list of next as what differs from that of
// kept, or nothing when applying it to kept would not give exactly next's.
func codexListChangeOf(kept, next *codexCache) *codexListChange {
	before := make(map[string]codexThread, len(kept.Threads))
	for _, thread := range kept.Threads {
		before[thread.ID] = thread
	}
	change := &codexListChange{Parents: map[string]string{}}
	listed := make(map[string]bool, len(next.Threads))
	for _, thread := range next.Threads {
		listed[thread.ID] = true
		if was, found := before[thread.ID]; !found || !sameThread(was, thread) {
			change.Threads = append(change.Threads, thread)
		}
	}
	for _, thread := range kept.Threads {
		if !listed[thread.ID] {
			change.Gone = append(change.Gone, thread.ID)
		}
	}
	for child, parent := range next.Parents {
		if was, found := kept.Parents[child]; !found || was != parent {
			change.Parents[child] = parent
		}
	}
	for child := range kept.Parents {
		if _, found := next.Parents[child]; !found {
			change.Orphaned = append(change.Orphaned, child)
		}
	}
	sort.Strings(change.Orphaned)
	threads, parents := change.applyTo(kept.Threads, kept.Parents)
	if !codexSameEncoding(threads, next.Threads) || !sameParents(parents, next.Parents) {
		return nil
	}
	return change
}

// sameThread reports whether a and b are kept as the same thread: a value
// that is not there is kept as its zero value.
func sameThread(a, b codexThread) bool {
	return a.ID == b.ID && a.Cwd == b.Cwd && valueOf(a.OriginURL) == valueOf(b.OriginURL) &&
		valueOf(a.CreatedAtMs) == valueOf(b.CreatedAtMs) && valueOf(a.HistoryMode) == valueOf(b.HistoryMode)
}

func valueOf[T any](value *T) (zero T) {
	if value == nil {
		return zero
	}
	return *value
}

// applyTo makes the thread list after the change of the one before it, in
// the order the thread list is read in.
func (c *codexListChange) applyTo(threads []codexThread, parents map[string]string) ([]codexThread, map[string]string) {
	changed := make(map[string]codexThread, len(c.Threads))
	for _, thread := range c.Threads {
		changed[thread.ID] = thread
	}
	gone := make(map[string]bool, len(c.Gone))
	for _, id := range c.Gone {
		gone[id] = true
	}
	after := make([]codexThread, 0, len(threads)+len(c.Threads))
	for _, thread := range threads {
		if gone[thread.ID] {
			continue
		}
		if now, found := changed[thread.ID]; found {
			thread = now
			delete(changed, thread.ID)
		}
		after = append(after, thread)
	}
	for _, thread := range c.Threads {
		if _, added := changed[thread.ID]; added {
			after = append(after, thread)
		}
	}
	sort.SliceStable(after, func(a, b int) bool { return after[a].ID < after[b].ID })
	edges := make(map[string]string, len(parents)+len(c.Parents))
	for child, parent := range parents {
		edges[child] = parent
	}
	for child, parent := range c.Parents {
		edges[child] = parent
	}
	for _, child := range c.Orphaned {
		delete(edges, child)
	}
	return after, edges
}

// codexRowsChange is a thread's entry as what differs from the entry before
// it: its signal, and its rows that are new or hold something else, with
// their folders, and the thread above it. Applied to the entry before it, it
// makes the entry after it as a run makes one, by mergeCodexRows.
type codexRowsChange struct {
	Items  bool
	Signal codexSignal
	Rows   []codexChangedRow
	Above  string
}

// codexChangedRow is a row with its folder, which a row of an entry names by
// its place in the entry's folders.
type codexChangedRow struct {
	Row    codexRow
	Folder string
}

func (c *codexRowsChange) applyTo(before *codexEntry) (*codexEntry, bool) {
	read := &codexFetched{signal: c.Signal}
	for _, changed := range c.Rows {
		row := changed.Row
		row.folder = changed.Folder
		read.rows = append(read.rows, row)
	}
	after, exact := mergeCodexRows(before, read, c.Items)
	if exact {
		after.Above = c.Above
	}
	return after, exact
}

// apply makes entry what the run that wrote the change left it, or leaves it
// as it is and reports false when the change does not apply to it.
func (c *codexChange) apply(entry *codexCache) bool {
	merged := map[string]*codexEntry{}
	for id, rows := range c.Rows {
		before := entry.Entries[id]
		if before == nil || before.Items != rows.Items {
			return false
		}
		after, exact := rows.applyTo(before)
		if !exact {
			return false
		}
		merged[id] = after
	}
	entry.Before, entry.Schema, entry.Migrations = c.Before, c.Schema, c.Migrations
	entry.BuiltNs, entry.TriedNs, entry.AsBuilt = c.BuiltNs, c.TriedNs, c.AsBuilt
	switch {
	case c.NewThreads:
		entry.Threads, entry.Parents = c.Threads, c.Parents
	case c.List != nil:
		entry.Threads, entry.Parents = c.List.applyTo(entry.Threads, entry.Parents)
	}
	if entry.Entries == nil {
		entry.Entries = map[string]*codexEntry{}
	}
	for id, changed := range c.Entries {
		entry.Entries[id] = changed
	}
	for id, changed := range merged {
		entry.Entries[id] = changed
	}
	for _, id := range c.Removed {
		delete(entry.Entries, id)
	}
	return true
}

// codexRowsChangeOf is after as the rows that differ from before, or nothing
// when it is not worth it or cannot be: a row of before is gone, or the rows
// would not make exactly after.
func codexRowsChangeOf(before, after *codexEntry) *codexRowsChange {
	if before == nil || before.Items != after.Items {
		return nil
	}
	var buffer bytes.Buffer
	encoder := gob.NewEncoder(&buffer)
	if encoder.Encode(codexChangedRow{}) != nil {
		return nil
	}
	encoded := func(entry *codexEntry, row codexRow) (codexChangedRow, []byte) {
		changed := codexChangedRow{Row: row}
		if row.Folder > 0 && int(row.Folder) <= len(entry.Folders) {
			changed.Folder = entry.Folders[row.Folder-1]
		}
		changed.Row.Folder = 0
		buffer.Reset()
		if encoder.Encode(changed) != nil {
			return changed, nil
		}
		return changed, append([]byte(nil), buffer.Bytes()...)
	}
	kept := make(map[int64][]byte, len(before.Rows))
	for _, row := range before.Rows {
		_, raw := encoded(before, row)
		if raw == nil {
			return nil
		}
		kept[row.RowID] = raw
	}
	change := &codexRowsChange{Items: after.Items, Signal: after.Signal, Above: after.Above}
	found := 0
	for _, row := range after.Rows {
		changed, raw := encoded(after, row)
		if raw == nil {
			return nil
		}
		if was, present := kept[row.RowID]; present {
			found++
			if bytes.Equal(was, raw) {
				continue
			}
		}
		change.Rows = append(change.Rows, changed)
	}
	if found != len(before.Rows) || 2*len(change.Rows) > len(after.Rows) {
		return nil
	}
	if made, exact := change.applyTo(before); !exact || !codexSameEncoding(made, after) {
		return nil
	}
	return change
}

// codexStored is a Codex entry as its file holds it: the whole entry with
// every change applied, how many bytes the whole entry and the changes take,
// how many rows applying the changes merged, and whether a change could not
// be read (a run that stopped while it wrote one), after which the next run
// writes the whole entry anew.
type codexStored struct {
	entry          *codexCache
	whole, changes int64
	merged         int64
	broken         bool
}

// mergedBy is how many rows applying the change to entry merges: every row
// kept of each thread whose rows it changes, and the rows it changes.
func (c *codexChange) mergedBy(entry *codexCache) int64 {
	var rows int64
	for id, changed := range c.Rows {
		if before := entry.Entries[id]; before != nil {
			rows += int64(len(before.Rows))
		}
		rows += int64(len(changed.Rows))
	}
	return rows
}

// codexRows is how many rows the entry holds.
func codexRows(entry *codexCache) int64 {
	var rows int64
	for _, thread := range entry.Entries {
		rows += int64(len(thread.Rows))
	}
	return rows
}

// countingReader counts the bytes read from a file.
type countingReader struct {
	reader io.Reader
	read   int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.read += int64(n)
	return n, err
}

// loadCodexCache reads the Codex entry at path, or nothing when there is none
// that can be read.
func loadCodexCache(path string) *codexStored {
	file, err := platform.OpenShared(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	counted := &countingReader{reader: file}
	reader := bufio.NewReader(counted)
	var entry codexCache
	if gob.NewDecoder(reader).Decode(&entry) != nil {
		return nil
	}
	stored := &codexStored{entry: &entry, whole: counted.read - int64(reader.Buffered())}
	for {
		var size [8]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			stored.broken = err != io.EOF
			return stored
		}
		length := binary.BigEndian.Uint64(size[:])
		if length > uint64(info.Size()) {
			stored.broken = true
			return stored
		}
		raw := make([]byte, length)
		var change codexChange
		if _, err := io.ReadFull(reader, raw); err != nil || gob.NewDecoder(bytes.NewReader(raw)).Decode(&change) != nil {
			stored.broken = true
			return stored
		}
		merged := change.mergedBy(&entry)
		if !change.apply(&entry) {
			stored.broken = true
			return stored
		}
		stored.changes += int64(len(size) + len(raw))
		stored.merged += merged
	}
}

// storeCodexCache keeps next, which a run made from kept, the entry stored
// held, and reports whether the file holds next now. When kept is what the
// file holds, what next changes is appended; when nothing changed, not even
// the stamps, nothing is written.
func storeCodexCache(path string, stored *codexStored, kept, next *codexCache, threadsChanged bool) bool {
	if kept == nil || stored == nil || stored.entry != kept || stored.broken {
		return storeCache(path, next)
	}
	change := codexChangeOf(kept, next, threadsChanged)
	if change == nil {
		return true
	}
	var record bytes.Buffer
	record.Write(make([]byte, 8))
	if gob.NewEncoder(&record).Encode(change) != nil {
		return false
	}
	raw := record.Bytes()
	binary.BigEndian.PutUint64(raw[:8], uint64(len(raw)-8))
	// Every load applies every change: the changes are written into the
	// whole entry before reading them costs much more than reading it. That
	// is not a whole read: the entry keeps the time of its last one.
	if stored.changes+int64(len(raw)) > stored.whole/4 || stored.merged+change.mergedBy(kept) > codexRows(next) {
		return storeCache(path, next)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	// One write: a run that stops during it leaves a change that cannot be
	// read, which the next load notices.
	_, writeErr := file.Write(raw)
	return file.Close() == nil && writeErr == nil
}

// codexChangeOf is what next holds that kept does not, or nothing. An entry
// is changed when it is not the one kept: refresh keeps the entry kept for a
// thread whose rows are the same.
func codexChangeOf(kept, next *codexCache, threadsChanged bool) *codexChange {
	change := &codexChange{Before: next.Before, Schema: next.Schema, Migrations: next.Migrations, BuiltNs: next.BuiltNs, TriedNs: next.TriedNs,
		AsBuilt: next.AsBuilt, Entries: map[string]*codexEntry{}, Rows: map[string]*codexRowsChange{}}
	changed := threadsChanged || next.Schema != kept.Schema || next.Migrations != kept.Migrations || !sameStamps(next.Before, kept.Before) ||
		next.BuiltNs != kept.BuiltNs || next.TriedNs != kept.TriedNs || next.AsBuilt != kept.AsBuilt
	if threadsChanged {
		// The threads and edges that changed, or the whole list when they
		// would not make it exactly.
		if change.List = codexListChangeOf(kept, next); change.List == nil {
			change.NewThreads, change.Threads, change.Parents = true, next.Threads, next.Parents
		}
	}
	for id, entry := range next.Entries {
		if before := kept.Entries[id]; before != entry {
			if rows := codexRowsChangeOf(before, entry); rows != nil {
				change.Rows[id] = rows
			} else {
				change.Entries[id] = entry
			}
			changed = true
		}
	}
	for id := range kept.Entries {
		if next.Entries[id] == nil {
			change.Removed = append(change.Removed, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	sort.Strings(change.Removed)
	return change
}
