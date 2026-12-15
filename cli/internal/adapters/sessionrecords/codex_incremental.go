package sessionrecords

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The Codex read cache keeps every thread's rows with what the reader made of
// them, so that a run reads from the databases only what changed since:
//
//   - Nothing at all while no database file changed, whatever the scope.
//   - Otherwise one statement over the indexes of thread_items (no row is
//     read) tells each thread's signal. A thread whose signal is the one kept
//     with its rows is not read, unless nothing tells that its rows were not
//     written back under the same row numbers (codexWitness).
//   - A thread whose signal changed has its rows read from the ordinals kept
//     with it on: Codex gives a new item, and the newer state of an item, a
//     rollout or update ordinal larger than any it gave before. The same
//     statement reads the signal again, and the rows kept with the rows read
//     must give exactly that signal, or the whole thread is read again.
//   - A thread outside every scope this clone was read for keeps only the
//     folders its commands ran in. Once one of them, or its starting folder,
//     or its remote address is in the scope, its items are read.
//   - Rows of a thread that is not in the thread list are never read, by
//     either reader: they belong to no session.
//
// Whenever the cache cannot be sure of its answer (a row is not what it
// expects, a thread read whole does not match the signal read with it, an
// identifier is not printed as it is stored (codexPrinted), a statement
// fails for a reason other than a database another program keeps locked) it
// gives way to the reader without a cache, which says what it says. The
// entry kept stays as it was. What that reader said is kept beside it, with
// the stamps of the files it read (codexAnswer), and said again while they
// and the scope stay the same: a history the statements of the cache cannot
// run on, such as one without row numbers, is then read whole only when it
// changed, as before the cache read only what changed.
//
// And whatever these rules miss, the entry is made again of a whole read, as
// at the first read, at the first run a day or more after it was last
// (codexRebuildAfter), unless no run went on from it since to database files
// that had changed (codexCache.AsBuilt): what a run that read only what
// changed got wrong is put right within a day of that run. While no file
// changes, a whole read would read what the last one read, and none is made.

// errCodexCacheUnsure is a read whose answer the cache cannot vouch for.
var errCodexCacheUnsure = errors.New("the Codex read cache cannot vouch for what it read")

// codexStatementError is a statement of the cache that failed against
// database.
type codexStatementError struct {
	database string
	err      error
}

func (e *codexStatementError) Error() string { return e.err.Error() }
func (e *codexStatementError) Unwrap() error { return e.err }

// codexRun is one read with the cache.
type codexRun struct {
	reader  *CodexRecords
	ctx     context.Context
	scope   domain.SessionRecordScope
	inScope *scopeMemo
	state   string
	history string
	before  []sourceStamp
	// statements counts the statements run. torn is whether a statement that
	// read a database as immutable saw the database file change while it
	// ran: such a statement takes no lock and may have read the file half
	// written, so what the run read is used once and not kept.
	statements int
	torn       bool
	// threadsChanged is whether the thread list read differs from the one
	// kept.
	threadsChanged bool
	// signals is the signal of every thread with rows, as the history
	// database gave it at this run; nil when the run did not ask it. ranked
	// is the threads of signals by their largest row number, made when first
	// needed.
	signals map[string]codexSignal
	ranked  []codexRank
	// now is when the run began.
	now time.Time
}

// readWithCache answers from the cache entry of the clone and reads only what
// changed since it was made, or everything once a day while the databases
// change.
func (r *CodexRecords) readWithCache(ctx context.Context, scope domain.SessionRecordScope, state, history string) (domain.SessionRecordBatch, error) {
	clock := r.now
	if clock == nil {
		clock = time.Now
	}
	run := &codexRun{reader: r, ctx: ctx, scope: scope, inScope: newScopeMemo(scope), state: state, history: history, before: databaseStamps(state, history), now: clock()}
	answer := cacheFile(r.cache, codexAnswerKind, codexCacheKey(r.home, scope))
	if batch, kept := loadCodexAnswer(answer, scope, run.before); kept {
		return batch, nil
	}
	path := cacheFile(r.cache, "codex", codexCacheKey(r.home, scope))
	stored := loadCodexCache(path)
	var kept *codexCache
	if stored != nil && stored.entry.usable(state, history, run.before) {
		kept = stored.entry
	}
	// An entry last made of a whole read a day or more ago, that a run went
	// on from to files that changed or that this run would, is made of one
	// again, from nothing, as at the first read. The attempt is kept first:
	// a whole read that fails, that a database changed under, or that never
	// ends is then tried again an hour later at the earliest, and the runs in
	// between go on from the entry kept, as before. When even the attempt
	// cannot be kept, neither could the entry, and the run goes on from the
	// entry kept.
	from := kept
	if kept != nil && kept.rebuildDue(run.now, run.before) {
		tried := *kept
		tried.TriedNs = run.now.UnixNano()
		if storeCodexCache(path, stored, kept, &tried, false) {
			from = nil
		}
	}
	next, err := run.refresh(from)
	var failed *codexStatementError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return domain.SessionRecordBatch{}, ctx.Err()
	case errors.As(err, &failed) && sqliteBusy(failed.err):
		// Another program kept a database locked for longer than a statement
		// waits, even once more. That is said as the reader without a cache
		// says a statement that failed, rather than read everything again
		// while the database is busy; the entry kept stays, and the next run
		// continues from it.
		return domain.SessionRecordBatch{Unread: []domain.UnreadSessionRecord{codexFailure(ctx, r.home, r.rows, failed.database, failed.err)}}, nil
	default:
		return r.giveWay(ctx, scope, answer, run.before, run.inScope)
	}
	batch := next.batch(scope, r.normalize, run.inScope)
	run.inScope.giveAliases(&batch)
	if !run.torn {
		storeCodexCache(path, stored, from, next, run.threadsChanged)
	}
	// The cache answers: what the reader without a cache said is not used
	// again.
	_ = os.Remove(answer)
	return batch, nil
}

// giveWay answers with the reader without a cache. What it said is kept at
// answer when none of its statements failed and the newest database files
// are still those before stamps, so that it read them: the same files make it
// say the same.
func (r *CodexRecords) giveWay(ctx context.Context, scope domain.SessionRecordScope, answer string, before []sourceStamp, inScope *scopeMemo) (domain.SessionRecordBatch, error) {
	batch, retry, err := r.read(ctx, scope, inScope)
	inScope.giveAliases(&batch)
	if err != nil || retry {
		return batch, err
	}
	// An answer that left a thread to another checkout, or found a worktree
	// through a link, depends on the folders as they are now, which the
	// database stamps do not cover: it is not kept.
	if !inScope.otherSeen && len(inScope.aliases) == 0 && sameStamps(databaseStamps(latestVersionedFile(r.home, "state_", ".sqlite"), latestVersionedFile(r.home, "thread_history_", ".sqlite")), before) {
		storeCache(answer, codexAnswer{Version: recordCacheVersion, Before: before, Scope: SessionRecordScope{Folders: scope.Folders, Origin: scope.Origin}, Batch: batch})
	}
	return batch, nil
}

// How often an entry is made again of a whole read.
const (
	// codexRebuildAfter is how long after the run that last made an entry of
	// a whole read the next run makes it of one again.
	codexRebuildAfter = 24 * time.Hour
	// codexRebuildRetry is how long after a run that was to make the entry
	// of a whole read and did not the next run tries again.
	codexRebuildRetry = time.Hour
	// codexClockSlack is how far after now a time kept may be: one further
	// ahead was kept by a clock that has moved back since, and is taken for
	// one long past.
	codexClockSlack = time.Minute
)

// rebuildDue reports whether a run that begins at now, with the database
// files as before stamps them, makes the entry again of a whole read: a day
// after the last whole read, unless the entry is still what whole reads made
// of these same files, which another would read again as they were.
func (c *codexCache) rebuildDue(now time.Time, before []sourceStamp) bool {
	if c.AsBuilt && sameStamps(c.Before, before) {
		return false
	}
	return codexElapsed(c.BuiltNs, now, codexRebuildAfter) && (c.TriedNs == 0 || codexElapsed(c.TriedNs, now, codexRebuildRetry))
}

// codexElapsed reports whether the time at, in nanoseconds since 1970, is
// every or more before now, or more than codexClockSlack after it.
func codexElapsed(at int64, now time.Time, every time.Duration) bool {
	since := now.Sub(time.Unix(0, at))
	return since >= every || since < -codexClockSlack
}

// usable reports whether the entry was made by this layout from the same
// database files.
func (c *codexCache) usable(state, history string, before []sourceStamp) bool {
	return c.Version == recordCacheVersion && c.Layout == codexCacheLayout && c.State == state && c.History == history && len(c.Before) == len(before)
}

func sameStamps(a, b []sourceStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// query runs one statement against a database. A statement that found the
// database locked past the wait before it gave a row is run once more. Every
// statement that is not immutable read one consistent state of the database,
// and what the run read is kept with the stamps taken before the run, so the
// next run looks at whatever changed since.
func (run *codexRun) query(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
	for attempt := 0; ; attempt++ {
		// Whether the statement opens the database as immutable is decided
		// once, by the program that opens it, which says so here.
		before, _ := stampOf(database)
		immutable, delivered, refused := false, false, false
		run.statements++
		err := run.reader.rows(reportImmutable(ctx, func() { immutable = true }), database, query, func(raw json.RawMessage) error {
			delivered = true
			if err := row(raw); err != nil {
				refused = true
				return err
			}
			return nil
		})
		// An immutable read sees the database file only, never its log: it
		// read one state of it when the file did not change while it ran.
		if after, _ := stampOf(database); immutable && after != before {
			run.torn = true
		}
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case refused:
			return err
		case !delivered && attempt == 0 && sqliteBusy(err):
			continue
		}
		return &codexStatementError{database: database, err: err}
	}
}

// refresh makes the entry that answers this run from the one kept, reading
// what changed.
func (run *codexRun) refresh(kept *codexCache) (*codexCache, error) {
	next := &codexCache{Version: recordCacheVersion, Layout: codexCacheLayout, State: run.state, History: run.history, Before: run.before, Entries: map[string]*codexEntry{}}
	if kept == nil {
		next.BuiltNs, next.AsBuilt = run.now.UnixNano(), true
	} else {
		// A run that goes on from the entry to files that changed reads
		// only what changed of them.
		next.BuiltNs, next.TriedNs = kept.BuiltNs, kept.TriedNs
		next.AsBuilt = kept.AsBuilt && sameStamps(kept.Before, run.before)
	}
	stateSame := kept != nil && sameStamps(kept.Before[:2], run.before[:2])
	historySame := kept != nil && sameStamps(kept.Before[2:], run.before[2:])
	if stateSame {
		next.Threads, next.Parents = kept.Threads, kept.Parents
	} else {
		threads, parents, err := readThreads(run.ctx, run.query, run.state)
		if err != nil {
			return nil, err
		}
		if codexListedTwice(threads) {
			return nil, errCodexCacheUnsure
		}
		if kept != nil && codexSameEncoding(threads, kept.Threads) && sameParents(parents, kept.Parents) {
			threads, parents = kept.Threads, kept.Parents
		} else {
			run.threadsChanged = true
		}
		next.Threads, next.Parents = threads, parents
	}
	if run.history == "" {
		return next, nil
	}

	entries := map[string]*codexEntry{}
	rebuild := kept == nil
	// moved is whether the history database may have changed since the
	// entry kept was made: its stamps were not those the entry was made
	// with when the run began, or had changed once the run read the
	// signals. While it did not, every row kept is still there.
	moved := false
	if !rebuild {
		next.Schema, next.Migrations = kept.Schema, kept.Migrations
		for id, entry := range kept.Entries {
			entries[id] = entry
		}
		if !stateSame || !historySame {
			signals, schema, err := run.readSignals(kept.Migrations)
			if err != nil {
				return nil, err
			}
			rebuild = schema != kept.Schema
			run.signals, run.ranked = signals, nil
			moved = !historySame || !sameStamps(databaseStamps(run.history), run.before[2:])
		}
	}
	if rebuild {
		// Every thread is read anew: its signal and the folders of its
		// commands now, and its items below when it is in the scope.
		migrations, withRows, err := run.layoutOf()
		if err != nil {
			return nil, err
		}
		unlisted := codexUnlisted(next.Threads, withRows)
		fetched, schema, err := run.collect(codexEverythingQuery(migrations, unlisted), false, nil)
		if err != nil {
			return nil, err
		}
		next.Schema, next.Migrations = schema, migrations
		next.BuiltNs, next.TriedNs, next.AsBuilt = run.now.UnixNano(), 0, true
		skip := map[string]bool{}
		for _, id := range unlisted {
			skip[id] = true
		}
		run.signals, run.ranked = map[string]codexSignal{}, nil
		for id, read := range fetched {
			run.signals[id] = read.signal
		}
		entries = map[string]*codexEntry{}
		for id, read := range fetched {
			if skip[id] {
				continue
			}
			entry, exact := mergeCodexRows(nil, read, false)
			if !exact {
				return nil, errCodexCacheUnsure
			}
			entry.Above = run.witness(id, entry, nil)
			entries[id] = entry
		}
	}
	signalOf := func(id string) codexSignal {
		if run.signals != nil {
			return run.signals[id]
		}
		if entry := entries[id]; entry != nil {
			return entry.Signal
		}
		return codexSignal{}
	}
	// A thread an older Codex writes to (rows with no update ordinal) may
	// see an item completed without a newer ordinal: its unfinished rows are
	// read again whenever the history database changed.
	reopen := !rebuild && moved

	var folders, items []codexWant
	for _, thread := range next.Threads {
		entry, now := entries[thread.ID], signalOf(thread.ID)
		switch {
		case entry == nil && now.Count == 0:
			// No rows, now as before.
		case entry != nil && moved && !run.stillAbove(entry):
			// Its rows may have been written back under their old numbers,
			// which no signal tells: they are all read again.
			if entry.Items {
				items = append(items, codexWant{id: thread.ID, whole: true})
			} else {
				folders = append(folders, codexWant{id: thread.ID, whole: true})
			}
		case entry != nil && entry.Signal == now && !(reopen && entry.Items && now.ZeroUpdates > 0 && entry.hasOpen()):
			// Unchanged.
		case entry != nil && entry.Items:
			items = append(items, entry.after(thread.ID, reopen && now.ZeroUpdates > 0))
		case entry != nil:
			folders = append(folders, entry.after(thread.ID, false))
		case codexThreadID.MatchString(thread.ID) && codexScopeRule(thread, nil, run.inScope, run.scope, run.reader.normalize) != "":
			items = append(items, codexWant{id: thread.ID, whole: true})
		default:
			folders = append(folders, codexWant{id: thread.ID, whole: true})
		}
	}
	if err := run.apply(entries, folders, false); err != nil {
		return nil, err
	}
	// The folders known now place every thread. One in the scope that holds
	// only folders has its items read.
	for _, thread := range next.Threads {
		entry := entries[thread.ID]
		if entry == nil || entry.Items || !codexThreadID.MatchString(thread.ID) {
			continue
		}
		if codexScopeRule(thread, entry, run.inScope, run.scope, run.reader.normalize) != "" {
			items = append(items, codexWant{id: thread.ID, whole: true})
		}
	}
	if err := run.apply(entries, items, true); err != nil {
		return nil, err
	}

	for _, thread := range next.Threads {
		entry := entries[thread.ID]
		if entry == nil || entry.Signal.Count == 0 {
			continue
		}
		if !entry.Items && codexThreadID.MatchString(thread.ID) && codexScopeRule(thread, entry, run.inScope, run.scope, run.reader.normalize) != "" {
			return nil, errCodexCacheUnsure
		}
		// A thread read again into the same rows keeps the entry kept, so
		// that a run that changed nothing writes nothing.
		if kept != nil {
			if same := kept.Entries[thread.ID]; same != nil && same != entry && codexSameEncoding(same, entry) {
				entry = same
			}
		}
		next.Entries[thread.ID] = entry
	}
	return next, nil
}

// codexListedTwice reports whether two threads of the list are printed as one
// identifier (codexPrinted).
func codexListedTwice(threads []codexThread) bool {
	listed := make(map[string]bool, len(threads))
	for _, thread := range threads {
		if listed[thread.ID] {
			return true
		}
		listed[thread.ID] = true
	}
	return false
}

// codexWitness: a thread whose rows Codex deleted and wrote back under the
// row numbers they had gives the signal it gave, the same count, ordinals
// and row numbers, whatever the rows hold now. Every entry therefore names
// the thread above it (codexEntry.Above), which tells that this did not
// happen since the entry was read.
//
// SQLite gives a new row the number one above the largest in the table, so a
// row number comes back only once every row above it is gone. Codex deletes
// the rows of thread_items only a whole thread at a time (DELETE FROM
// thread_items WHERE thread_id = ?, with which it resets a thread's
// projection to write it again from its rollout). The thread above an entry
// is another thread that had a row above the entry's first row in a state of
// the database that held the entry's rows. Its rows can go only with the
// whole thread, and a thread written back while the entry's rows are there
// is written above them. So while the thread above still has a row above the
// entry's first row, the entry's rows were not written back under their
// numbers. That is checked in the same state of the database as what the
// entry is used with: in the signals read at the start of the run for an
// entry kept as it is, and in the statement that reads the rows that changed
// for an entry read from the rows it had on.
//
// An entry with no thread above it, or whose thread above has no row above
// its first row any more, is read whole whenever the history database may
// have changed. The thread above it is then taken from the signals read at
// the start of the run, which held the same first row. Such an entry is
// usually the thread Codex writes to now, when no other thread wrote since
// it began; once another thread writes, it is not read whole again.
//
// This holds while Codex writes a thread back before it deletes the rows of
// another, as one transaction or one after the other. A thread deleted, then
// another reset while the first is gone, then the first written back, could
// leave the second unnoticed until the next whole read, a day later at most
// (codexRebuildAfter); Codex 0.172 has no such sequence that is known.

// stillAbove reports whether the thread above the entry still has a row above
// the entry's first row in the signals this run read.
func (run *codexRun) stillAbove(entry *codexEntry) bool {
	return entry.Above != "" && run.signals[entry.Above].MaxRowID > entry.Signal.MinRowID
}

// witness names the thread above an entry read whole from the thread id, or
// nothing: a thread with a row above the entry's first row in the signals
// this run read, when the entry's first row was the same in them; otherwise
// the thread above the entry kept before, when its first row was the same.
func (run *codexRun) witness(id string, entry, previous *codexEntry) string {
	first := entry.Signal.MinRowID
	if entry.Signal.Count == 0 {
		return ""
	}
	if signal, found := run.signals[id]; found && signal.Count > 0 && signal.MinRowID == first {
		return run.above(id, first)
	}
	if previous != nil && previous.Signal.Count > 0 && previous.Signal.MinRowID == first {
		return previous.Above
	}
	return ""
}

// codexRank is a thread and its largest row number.
type codexRank struct {
	id  string
	top int64
}

// above names, in the signals this run read, the thread other than id whose
// largest row number is the smallest above first, or nothing. Of all the
// threads above, that one is the least likely to be the one Codex writes to
// now.
func (run *codexRun) above(id string, first int64) string {
	if run.ranked == nil {
		run.ranked = make([]codexRank, 0, len(run.signals))
		for other, signal := range run.signals {
			if signal.Count > 0 {
				run.ranked = append(run.ranked, codexRank{id: other, top: signal.MaxRowID})
			}
		}
		sort.Slice(run.ranked, func(a, b int) bool { return run.ranked[a].top < run.ranked[b].top })
	}
	for at := sort.Search(len(run.ranked), func(at int) bool { return run.ranked[at].top > first }); at < len(run.ranked); at++ {
		if run.ranked[at].id != id {
			return run.ranked[at].id
		}
	}
	return ""
}

func sameParents(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for child, parent := range a {
		if other, found := b[child]; !found || other != parent {
			return false
		}
	}
	return true
}

// codexSameEncoding reports whether a and b, which hold no map, are kept as
// the same bytes.
func codexSameEncoding(a, b any) bool {
	var first, second bytes.Buffer
	if gob.NewEncoder(&first).Encode(a) != nil || gob.NewEncoder(&second).Encode(b) != nil {
		return false
	}
	return bytes.Equal(first.Bytes(), second.Bytes())
}

// codexWant is one thread a statement reads: every row, or the rows after the
// ordinals of a signal, and some rows again by their rollout ordinal. above
// is the thread above the entry the rows read are merged with, whose signal
// the statement reads too.
type codexWant struct {
	id    string
	whole bool
	after codexSignal
	again []int64
	above string
}

// after is what reads the rows of the thread that changed since the entry.
func (e *codexEntry) after(id string, reopen bool) codexWant {
	want := codexWant{id: id, after: e.Signal, above: e.Above}
	if reopen {
		for _, row := range e.Rows {
			if row.Open {
				want.again = append(want.again, row.Rollout)
			}
		}
	}
	return want
}

func (e *codexEntry) hasOpen() bool {
	for _, row := range e.Rows {
		if row.Open {
			return true
		}
	}
	return false
}

// apply reads wants and makes each thread's entry of what was kept and what
// was read. A thread whose rows do not then give the signal read with them,
// or whose thread above has no row above its first row in the statement that
// read them, is read whole once more; a thread read whole must give it.
func (run *codexRun) apply(entries map[string]*codexEntry, wants []codexWant, items bool) error {
	if len(wants) == 0 {
		return nil
	}
	fetched, err := run.fetch(wants, items)
	if err != nil {
		return err
	}
	var whole []codexWant
	for _, want := range wants {
		previous, read := entries[want.id], fetched[want.id]
		var base *codexEntry
		if !want.whole {
			base = previous
			if base == nil || read.above.MaxRowID <= base.Signal.MinRowID {
				whole = append(whole, codexWant{id: want.id, whole: true})
				continue
			}
		}
		entry, exact := mergeCodexRows(base, read, items)
		switch {
		case exact && base != nil:
			entry.Above = base.Above
			entries[want.id] = entry
		case exact:
			entry.Above = run.witness(want.id, entry, previous)
			entries[want.id] = entry
		case want.whole:
			return errCodexCacheUnsure
		default:
			whole = append(whole, codexWant{id: want.id, whole: true})
		}
	}
	if len(whole) == 0 {
		return nil
	}
	fetched, err = run.fetch(whole, items)
	if err != nil {
		return err
	}
	for _, want := range whole {
		entry, exact := mergeCodexRows(nil, fetched[want.id], items)
		if !exact {
			return errCodexCacheUnsure
		}
		entry.Above = run.witness(want.id, entry, entries[want.id])
		entries[want.id] = entry
	}
	return nil
}

// codexFetched is what one statement read of one thread: rows and the
// signal, and the signal of the thread above the entry the rows are merged
// with.
type codexFetched struct {
	rows   []codexRow
	signal codexSignal
	above  codexSignal
}

// fetch reads wants, at most codexItemBatch threads per statement.
func (run *codexRun) fetch(wants []codexWant, items bool) (map[string]*codexFetched, error) {
	out := map[string]*codexFetched{}
	for first := 0; first < len(wants); first += codexItemBatch {
		part := wants[first:min(first+codexItemBatch, len(wants))]
		named := map[string]bool{}
		for _, want := range part {
			if items && !codexThreadID.MatchString(want.id) {
				return nil, errCodexCacheUnsure
			}
			named[want.id] = true
			if want.above != "" {
				named[want.above] = true
			}
		}
		read, _, err := run.collect(codexWantsQuery(part, items), items, named)
		if err != nil {
			return nil, err
		}
		for _, want := range part {
			got := &codexFetched{}
			if found := read[want.id]; found != nil {
				got.rows, got.signal = found.rows, found.signal
			}
			// A thread named by the bytes of its identifier that the history
			// database says has rows must be found by them.
			if !codexThreadID.MatchString(want.id) && got.signal.Count == 0 && run.signals[want.id].Count > 0 {
				return nil, errCodexCacheUnsure
			}
			if above := read[want.above]; want.above != "" && above != nil {
				got.above = above.signal
			}
			out[want.id] = got
		}
	}
	return out, nil
}

// codexStatementRow is one row of a statement of the cache: an item row, a
// thread's signal, or the schema. Items are decoded as the reader without a
// cache decodes them; the thread and the folder are those of codexItemRow.
type codexStatementRow struct {
	codexOrdinals
	codexItemRow
}

// codexOrdinals are the columns of a statement of the cache before the
// thread.
type codexOrdinals struct {
	Kind        string `json:"kind"`
	RowID       int64  `json:"row_id"`
	Rollout     int64  `json:"r"`
	Update      int64  `json:"u"`
	Count       int64  `json:"n"`
	SumUpdate   int64  `json:"s"`
	ZeroUpdates int64  `json:"z"`
	SumRowID    int64  `json:"q"`
	MinRowID    int64  `json:"lo"`
	// Stored is the bytes of the identifier of a thread's signal, in hex.
	Stored string `json:"h"`
}

// codexFrame is what any row of a statement of the cache must decode to,
// whether or not its item does. A row that does not is not one the cache can
// vouch for, and the cache gives way to the reader without one, which says
// what it makes of it: a folder that is not text fails that reader too.
type codexFrame struct {
	codexOrdinals
	ThreadID string  `json:"thread_id"`
	Cwd      *string `json:"cwd"`
}

// collect runs one statement and sorts its rows by thread. named, when
// given, is every thread the statement may return.
func (run *codexRun) collect(query string, items bool, named map[string]bool) (map[string]*codexFetched, string, error) {
	out := map[string]*codexFetched{}
	schema, sawSchema := "", false
	thread := func(id string) (*codexFetched, error) {
		if named != nil && !named[id] {
			return nil, errCodexCacheUnsure
		}
		if out[id] == nil {
			out[id] = &codexFetched{}
		}
		return out[id], nil
	}
	err := run.query(run.ctx, run.history, query, func(raw json.RawMessage) error {
		var row codexStatementRow
		decodeErr := json.Unmarshal(raw, &row)
		if decodeErr != nil {
			var frame codexFrame
			if json.Unmarshal(raw, &frame) != nil {
				return errCodexCacheUnsure
			}
			row = codexStatementRow{codexOrdinals: frame.codexOrdinals}
			row.ThreadID, row.Cwd = frame.ThreadID, frame.Cwd
		}
		switch row.Kind {
		case "row":
			read, err := thread(row.ThreadID)
			if err != nil {
				return err
			}
			read.rows = append(read.rows, codexRowOf(row, items, decodeErr == nil))
		case "signal":
			read, err := thread(row.ThreadID)
			if err != nil {
				return err
			}
			// An identifier printed otherwise than it is stored, as the
			// stored one's bytes tell (codexPrinted).
			if stored, err := hex.DecodeString(row.Stored); err != nil || string(stored) != row.ThreadID {
				return errCodexCacheUnsure
			}
			read.signal = codexSignal{Count: row.Count, MaxRollout: row.Rollout, MaxUpdate: row.Update, SumUpdate: row.SumUpdate,
				ZeroUpdates: row.ZeroUpdates, MaxRowID: row.RowID, SumRowID: row.SumRowID, MinRowID: row.MinRowID}
		case "schema":
			schema, sawSchema = row.ThreadID, true
		default:
			return errCodexCacheUnsure
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if named == nil && !sawSchema {
		return nil, "", errCodexCacheUnsure
	}
	return out, schema, nil
}

// codexRowOf makes a kept row of a row read. decoded is whether the row
// decoded as a whole.
func codexRowOf(read codexStatementRow, items, decoded bool) codexRow {
	row := codexRow{RowID: read.RowID, Rollout: read.Rollout, Update: read.Update}
	if read.Cwd != nil {
		row.folder = platform.FolderKey(*read.Cwd)
	}
	if !items {
		return row
	}
	if !decoded || read.ItemID == "" {
		row.Undecoded, row.Open = true, true
		return row
	}
	item := read.codexItemRow
	row.Item, row.Call = codexItem(item)
	switch item.ItemType {
	case "commandExecution":
		row.Open = item.CompletedAtMs == nil && item.DurationMs == nil
	case "collabAgentToolCall":
		row.Open = item.Status == nil || *item.Status == "" || *item.Status == "inProgress"
	}
	return row
}

// mergeCodexRows makes an entry of the rows kept in base, when there is one,
// and the rows read. A row read replaces the kept row of the same row number,
// which must be at the same rollout ordinal and, both decoded, be the same
// item. exact is whether the rows then give the signal read with them: none
// missing, none deleted, none changed unseen.
func mergeCodexRows(base *codexEntry, read *codexFetched, items bool) (*codexEntry, bool) {
	if read == nil {
		read = &codexFetched{}
	}
	var rows []codexRow
	at := map[int64]int{}
	if base != nil {
		rows = make([]codexRow, len(base.Rows))
		for index, row := range base.Rows {
			if row.Folder > 0 && int(row.Folder) <= len(base.Folders) {
				row.folder = base.Folders[row.Folder-1]
			}
			rows[index] = row
			at[row.RowID] = index
		}
	}
	for _, row := range read.rows {
		index, kept := at[row.RowID]
		if !kept {
			at[row.RowID] = len(rows)
			rows = append(rows, row)
			continue
		}
		previous := rows[index]
		if previous.Rollout != row.Rollout || items && !previous.Undecoded && !row.Undecoded && (previous.Item.ID != row.Item.ID || previous.Item.Turn != row.Item.Turn) {
			return nil, false
		}
		rows[index] = row
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a].Rollout < rows[b].Rollout })

	entry := &codexEntry{Signal: read.signal, Items: items, Rows: rows}
	var got codexSignal
	keys := map[[2]string]bool{}
	folders := map[string]int32{}
	for index := range rows {
		row := &rows[index]
		if index > 0 && rows[index-1].Rollout == row.Rollout {
			return nil, false
		}
		if items && !row.Undecoded {
			key := [2]string{row.Item.Turn, row.Item.ID}
			if keys[key] {
				return nil, false
			}
			keys[key] = true
		}
		if got.Count == 0 {
			got.MaxRollout, got.MaxUpdate, got.MaxRowID, got.MinRowID = row.Rollout, row.Update, row.RowID, row.RowID
		}
		got.Count++
		got.MaxRollout, got.MaxUpdate, got.MaxRowID = max(got.MaxRollout, row.Rollout), max(got.MaxUpdate, row.Update), max(got.MaxRowID, row.RowID)
		got.MinRowID = min(got.MinRowID, row.RowID)
		got.SumUpdate += row.Update
		got.SumRowID += row.RowID
		if row.Update == 0 {
			got.ZeroUpdates++
		}
		row.Folder = 0
		if row.folder != "" {
			if folders[row.folder] == 0 {
				entry.Folders = append(entry.Folders, row.folder)
				folders[row.folder] = int32(len(entry.Folders))
			}
			row.Folder = folders[row.folder]
		}
	}
	if got != read.signal {
		return nil, false
	}
	return entry, true
}

// codexScopeRule says why a thread belongs to the scope, as the reader
// without a cache decides it, or nothing. The folders of entry, when there is
// one, are those of the thread's commands.
func codexScopeRule(thread codexThread, entry *codexEntry, inScope *scopeMemo, scope domain.SessionRecordScope, normalize func(string) string) domain.SessionScopeRule {
	switch {
	case inScope.holds(thread.Cwd) || entry.holdsFolder(inScope):
		return domain.SessionScopeFolder
	case scope.Origin != "" && thread.OriginURL != nil && *thread.OriginURL != "" && normalize(*thread.OriginURL) == scope.Origin && !inScope.inOtherCheckout(thread.Cwd):
		return domain.SessionScopeOriginURL
	}
	return ""
}

func (e *codexEntry) holdsFolder(inScope *scopeMemo) bool {
	if e == nil {
		return false
	}
	for _, folder := range e.Folders {
		if inScope.holds(folder) {
			return true
		}
	}
	return false
}

// batch is what the reader without a cache returns for the scope from the
// databases the entry was made of, in the same order.
func (c *codexCache) batch(scope domain.SessionRecordScope, normalize func(string) string, inScope *scopeMemo) domain.SessionRecordBatch {
	var batch domain.SessionRecordBatch
	unread := func(source, reason string) {
		batch.Unread = append(batch.Unread, domain.UnreadSessionRecord{Provider: domain.ProviderCodex, Source: source, Reason: reason})
	}
	sessions := map[string]*domain.RecordedSession{}
	legacy := map[string]bool{}
	var ids []string
	for _, thread := range c.Threads {
		rule := codexScopeRule(thread, c.Entries[thread.ID], inScope, scope, normalize)
		if rule == "" {
			continue
		}
		if !codexThreadID.MatchString(thread.ID) {
			unread(c.State, codexUnsafeIDReason)
			continue
		}
		session := &domain.RecordedSession{Provider: domain.ProviderCodex, ID: thread.ID, StartFolder: thread.Cwd, Scope: rule}
		if thread.CreatedAtMs != nil {
			session.StartedMs = *thread.CreatedAtMs
		}
		if parent, spawned := c.Parents[thread.ID]; spawned {
			session.Sub, session.Parent = true, parent
		}
		sessions[thread.ID] = session
		legacy[thread.ID] = thread.HistoryMode != nil && *thread.HistoryMode == "legacy"
		ids = append(ids, thread.ID)
	}
	sort.Strings(ids)

	undecoded := 0
	for _, id := range ids {
		entry, session := c.Entries[id], sessions[id]
		if entry == nil {
			continue
		}
		for _, row := range entry.Rows {
			if row.Undecoded {
				undecoded++
				continue
			}
			session.Items = append(session.Items, row.Item)
			if row.Call == nil {
				continue
			}
			batch.Calls = append(batch.Calls, *row.Call)
			if row.Call.Tool == "spawnAgent" {
				for _, child := range row.Call.To {
					if spawned := sessions[child]; spawned != nil && spawned.Parent == id && spawned.SpawnItem == "" {
						spawned.SpawnItem = row.Item.ID
					}
				}
			}
		}
	}
	if undecoded > 0 {
		unread(c.History, codexUndecodedReason(undecoded))
	}
	for _, id := range ids {
		session := sessions[id]
		if len(session.Items) == 0 && legacy[id] {
			unread(c.State, codexLegacyReason(id))
		}
		batch.Sessions = append(batch.Sessions, *session)
	}
	return batch
}

// The statements of the cache. Every row they return has the same columns:
// what kind of row it is, then the row number and the rollout and update
// ordinals of an item row, or a thread's signal (the row number, rollout and
// update ordinal are then the largest, lo the smallest row number, and h the
// bytes of the thread's identifier), then the thread and what the row holds. Only identifiers and integers the cache
// made are put into them.
const (
	codexRowFrame    = `'row' AS kind, i.rowid AS row_id, i.rollout_ordinal AS r, i.updated_at_ordinal AS u, NULL AS n, NULL AS s, NULL AS z, NULL AS q, NULL AS lo, NULL AS h`
	codexSignalFrame = `'signal' AS kind, max(t.rowid) AS row_id, (SELECT max(l.rollout_ordinal) FROM thread_items AS l WHERE l.thread_id = t.thread_id) AS r,
 max(t.updated_at_ordinal) AS u, count(*) AS n, sum(t.updated_at_ordinal) AS s, sum(t.updated_at_ordinal = 0) AS z, sum(t.rowid) AS q, min(t.rowid) AS lo,
 hex(t.thread_id) AS h, t.thread_id AS thread_id`
	codexSchemaFrame = `'schema' AS kind, NULL AS row_id, NULL AS r, NULL AS u, NULL AS n, NULL AS s, NULL AS z, NULL AS q, NULL AS lo, NULL AS h`
	// codexFolderColumns is what a row of a thread outside the scope gives:
	// the folder of a command, read as the reader without a cache reads it.
	codexFolderColumns = `i.thread_id AS thread_id, CASE WHEN i.item_type='commandExecution' THEN json_extract(i.item_json,'$.cwd') END AS cwd`
	codexFolderFill    = `NULL AS cwd`
	// codexItemFill fills the columns of codexItemColumns after thread_id.
	codexItemFill = `NULL AS turn_id, NULL AS item_id, NULL AS item_type, NULL AS created_at_ms, NULL AS started_at_ms, NULL AS completed_at_ms,
 NULL AS cwd, NULL AS duration_ms, NULL AS output, NULL AS tool, NULL AS sender, NULL AS receivers, NULL AS status`
)

// codexSchemaQuery names the layout of the history database: its schema
// version, which every change of a table or an index raises, and the
// migrations Codex recorded, which also tell a migration that only rewrote
// rows.
func codexSchemaQuery(migrations bool) string {
	value := "CAST((SELECT schema_version FROM pragma_schema_version) AS TEXT)"
	if migrations {
		value += " || '/' || (SELECT count(*) || '/' || ifnull(max(version), '') FROM _sqlx_migrations)"
	}
	return "SELECT " + codexSchemaFrame + ", " + value + " AS thread_id, " + codexFolderFill
}

// layoutOf reports whether the history database records the migrations
// applied to it, and lists the threads that have rows, in one statement.
func (run *codexRun) layoutOf() (bool, []string, error) {
	migrations, withRows := false, []string(nil)
	query := "SELECT 'migrations' AS kind, count(*) AS n, NULL AS thread_id FROM sqlite_master WHERE type = 'table' AND name = '_sqlx_migrations'" +
		"\nUNION ALL SELECT 'thread' AS kind, NULL AS n, thread_id FROM (" + codexWithRowsQuery + ")"
	err := run.query(run.ctx, run.history, query, func(raw json.RawMessage) error {
		var row struct {
			Kind     string `json:"kind"`
			Count    int64  `json:"n"`
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal(raw, &row) != nil {
			return errCodexCacheUnsure
		}
		switch row.Kind {
		case "migrations":
			migrations = row.Count > 0
		case "thread":
			withRows = append(withRows, row.ThreadID)
		default:
			return errCodexCacheUnsure
		}
		return nil
	})
	return migrations, withRows, err
}

// readSignals reads the signal of every thread from the indexes, and the
// schema, in one statement.
func (run *codexRun) readSignals(migrations bool) (map[string]codexSignal, string, error) {
	query := "SELECT " + codexSignalFrame + ", " + codexFolderFill + " FROM thread_items AS t GROUP BY t.thread_id\nUNION ALL " + codexSchemaQuery(migrations)
	fetched, schema, err := run.collect(query, false, nil)
	if err != nil {
		return nil, "", err
	}
	signals := map[string]codexSignal{}
	for id, read := range fetched {
		if len(read.rows) > 0 {
			return nil, "", errCodexCacheUnsure
		}
		signals[id] = read.signal
	}
	return signals, schema, nil
}

// codexEverythingQuery reads the folder of every row of a thread in the
// thread list (unlisted names those that are not), every thread's signal and
// the schema in one statement: what a cache entry is made of first.
func codexEverythingQuery(migrations bool, unlisted []string) string {
	return "SELECT " + codexRowFrame + ", " + codexFolderColumns + " FROM thread_items AS i" + codexLeavingOut("WHERE", "i.thread_id", unlisted) +
		"\nUNION ALL SELECT " + codexSignalFrame + ", " + codexFolderFill + " FROM thread_items AS t GROUP BY t.thread_id" +
		"\nUNION ALL " + codexSchemaQuery(migrations)
}

// codexWantsQuery reads what wants name, their signals and the signals of the
// threads above them, in one statement: one state of the database.
func codexWantsQuery(wants []codexWant, items bool) string {
	columns, fill := codexFolderColumns, codexFolderFill
	if items {
		columns, fill = codexItemColumns, codexItemFill
	}
	var since, whole, again, named []string
	seen := map[string]bool{}
	name := func(id string) {
		if !seen[id] {
			seen[id] = true
			named = append(named, "("+codexSQLText(id)+")")
		}
	}
	for _, want := range wants {
		id := codexSQLText(want.id)
		name(want.id)
		if want.above != "" {
			name(want.above)
		}
		if want.whole {
			whole = append(whole, "("+id+")")
			continue
		}
		since = append(since, fmt.Sprintf("(%s, %d, %d)", id, want.after.MaxRollout, want.after.MaxUpdate))
		for _, rollout := range want.again {
			again = append(again, fmt.Sprintf("(%s, %d)", id, rollout))
		}
	}
	var with, selects []string
	if len(since) > 0 {
		with = append(with, "since(id, r, u) AS (VALUES "+strings.Join(since, ", ")+")")
		selects = append(selects, "SELECT "+codexRowFrame+", "+columns+" FROM since JOIN thread_items AS i ON i.thread_id = since.id AND (i.rollout_ordinal > since.r OR i.updated_at_ordinal > since.u)")
	}
	if len(whole) > 0 {
		with = append(with, "whole(id) AS (VALUES "+strings.Join(whole, ", ")+")")
		selects = append(selects, "SELECT "+codexRowFrame+", "+columns+" FROM thread_items AS i WHERE i.thread_id IN (SELECT id FROM whole)")
	}
	if len(again) > 0 {
		with = append(with, "again(id, r) AS (VALUES "+strings.Join(again, ", ")+")")
		selects = append(selects, "SELECT "+codexRowFrame+", "+columns+" FROM again JOIN thread_items AS i ON i.thread_id = again.id AND i.rollout_ordinal = again.r")
	}
	with = append(with, "named(id) AS (VALUES "+strings.Join(named, ", ")+")")
	selects = append(selects, "SELECT "+codexSignalFrame+", "+fill+" FROM thread_items AS t WHERE t.thread_id IN (SELECT id FROM named) GROUP BY t.thread_id")
	return "WITH " + strings.Join(with, ",\n") + "\n" + strings.Join(selects, "\nUNION ALL ")
}

// codexPrinted: a thread's identifier is the one the sqlite3 program printed,
// which is not always the one stored. The program stops at a NUL, leaves out
// the backslash of a control character, and prints a byte that is not UTF-8
// as other characters. Both readers know such a thread by the identifier
// printed, which may look like one that can be queried, and find no row, or
// be that of another thread too. The reader without a cache then says what
// it says of it, such as a thread with no items. The cache could say
// otherwise, and gives way to it: when a thread's signal comes with bytes of
// its identifier that are not the identifier printed, and when two threads
// of the list are printed as one. A thread whose rows a statement does not
// find is not taken for one: Codex may have deleted them since the signals.

// codexSQLText is a thread identifier as an SQL value: quoted when it is one
// the reader without a cache queries, and by its bytes otherwise, so that no
// identifier can be read as SQL.
func codexSQLText(id string) string {
	if codexThreadID.MatchString(id) {
		return "'" + id + "'"
	}
	return "CAST(X'" + hex.EncodeToString([]byte(id)) + "' AS TEXT)"
}
