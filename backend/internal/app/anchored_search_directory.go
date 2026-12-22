package app

import (
	"container/list"
	"context"
	"log"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredSearchReport is one report as a search reads it: the session as its
// uploader may read it, and as every other account may (nil when nothing of
// it is open). Both are the same whoever else asks. It is never changed once
// it is made.
type anchoredSearchReport struct {
	mark    domain.AnchoredSessionMark
	session domain.AnchoredSession
	stored  []domain.AnchoredPublishedRange
	open    *domain.AnchoredSession
	// commits holds the numbers and subjects of all its commits, in lower
	// case.
	commits string
	// missing is a stored report this server does not accept as it is.
	missing bool
	size    int
}

// hold puts the session, as ForSearch returns it, in the report.
func (r *anchoredSearchReport) hold(session domain.AnchoredSession) {
	r.session, r.missing = session, false
	var commits strings.Builder
	for _, segment := range session.Body.Segments {
		for _, commit := range segment.Commits {
			commits.WriteString(commit.SHA)
			commits.WriteByte('\n')
			commits.WriteString(strings.ToLower(commit.Subject))
			commits.WriteByte('\n')
		}
	}
	r.commits = commits.String()
}

// view returns the session as the reader may read it, as anchoredReader.listed
// does, and answers false for an archived session and one nothing of which is
// open to the reader.
func (r *anchoredSearchReport) view(actor string) (domain.AnchoredSession, bool) {
	switch {
	case r.missing || r.session.Archived():
		return domain.AnchoredSession{}, false
	case anchoredOwn(actor, r.session.Uploader):
		return r.session, true
	case r.open != nil:
		return *r.open, true
	}
	return domain.AnchoredSession{}, false
}

// anchoredSearchDirectory is every report of a repository as a search reads
// them, the one updated last first, as of one revision of the repository.
type anchoredSearchDirectory struct {
	revision domain.RepositoryRevision
	checked  time.Time
	reports  []*anchoredSearchReport
	// blocks lists where the texts of each conversation document are. It is
	// nil until a search needs it. unlisted names the documents of older
	// conversations it does not say it of yet: finding out takes a look at
	// each document, which right after a start the database reads from its
	// disk. A document in none of the three is not indexed.
	blocks   map[domain.ContentHash][]domain.ConversationBlock
	unlisted map[domain.ContentHash]struct{}
	// packs holds the words of most of the documents, or is nil. Those are
	// in neither of the others: they are searched there.
	packs *searchPackSet
	size  int
	// changed is how many reports are not as they were in the directory it
	// was made from (currentAnchoredReports).
	changed int
}

const (
	// anchoredSearchDirectoryBytes bounds what the directories kept take
	// together, with their packs. One larger than that is made for each
	// search and not kept.
	anchoredSearchDirectoryBytes = 48 << 20
	// anchoredSearchDirectoryFresh is how long a directory is used without
	// asking the store for the marks of the reports again. Every write that
	// changes a report or what is open of it moves the repository's revision
	// in its own transaction, so this is only for a change made around the
	// server.
	anchoredSearchDirectoryFresh = time.Minute
	// conversationDocsListed is how many documents a search asks for the
	// places of before it answers, the newest first. The others are listed
	// after it, as many at a time (listConversations).
	conversationDocsListed = 64
	// anchoredUnlistedBytes is about how much memory a document takes that is
	// not listed yet.
	anchoredUnlistedBytes = 48
)

// anchoredSearchDirectories keeps the directories of the repositories
// searched last. The zero value is ready for use.
type anchoredSearchDirectories struct {
	mu      sync.Mutex
	entries map[domain.ContentHash]*list.Element
	recent  list.List // of anchoredSearchDirectoryEntry, the one used last first
	size    int
}

type anchoredSearchDirectoryEntry struct {
	repo      domain.ContentHash
	directory *anchoredSearchDirectory
}

func (d *anchoredSearchDirectories) get(repo domain.ContentHash) *anchoredSearchDirectory {
	d.mu.Lock()
	defer d.mu.Unlock()
	element, kept := d.entries[repo]
	if !kept {
		return nil
	}
	d.recent.MoveToFront(element)
	return element.Value.(anchoredSearchDirectoryEntry).directory
}

func (d *anchoredSearchDirectories) put(repo domain.ContentHash, directory *anchoredSearchDirectory) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.putLocked(repo, directory)
}

func (d *anchoredSearchDirectories) putLocked(repo domain.ContentHash, directory *anchoredSearchDirectory) {
	if element, kept := d.entries[repo]; kept {
		d.drop(element)
	}
	if directory.size > anchoredSearchDirectoryBytes {
		return
	}
	if d.entries == nil {
		d.entries = map[domain.ContentHash]*list.Element{}
	}
	d.entries[repo] = d.recent.PushFront(anchoredSearchDirectoryEntry{repo: repo, directory: directory})
	d.size += directory.size
	for d.size > anchoredSearchDirectoryBytes {
		d.drop(d.recent.Back())
	}
}

// listed adds what was found out about documents the directory kept of the
// repository does not list yet.
func (d *anchoredSearchDirectories) listed(repo domain.ContentHash, docs []domain.ContentHash, blocks map[domain.ContentHash][]domain.ConversationBlock) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if element, kept := d.entries[repo]; kept {
		directory := element.Value.(anchoredSearchDirectoryEntry).directory
		d.putLocked(repo, directory.withListed(docs, blocks))
	}
}

func (d *anchoredSearchDirectories) drop(element *list.Element) {
	entry := d.recent.Remove(element).(anchoredSearchDirectoryEntry)
	delete(d.entries, entry.repo)
	d.size -= entry.directory.size
}

// anchoredSearchStore is the store that lets a search keep what it read, or
// nil when the store does not, or its account may not read what that takes.
// The account is asked once: its rights change only in a maintenance window,
// with the server stopped.
func (s *Service) anchoredSearchStore(ctx context.Context) (outbound.AnchoredSearchStore, error) {
	store, ok := s.meta.(outbound.AnchoredSearchStore)
	if !ok || s.searchUnkept.Load() {
		return nil, nil
	}
	if !s.searchKept.Load() {
		readable, err := store.AnchoredSearchReadable(ctx)
		if err != nil {
			return nil, err
		}
		if !readable {
			if !s.searchUnkept.Swap(true) {
				log.Print("session search: this server's database account may not read the search tables; every search reads the repository's sessions again")
			}
			return nil, nil
		}
		s.searchKept.Store(true)
	}
	return store, nil
}

// anchoredSearchReports answers the reports of a repository as a search reads
// them. They are kept from one search to the next: a search of a repository
// nothing changed in reads one row, and after a change only the reports that
// changed are read. ctx is a read of the repository, so what is kept is what
// was stored at the revision it is kept under.
func (s *Service) anchoredSearchReports(ctx context.Context, repo domain.ContentHash, took *anchoredSearchTimes) (*anchoredSearchDirectory, error) {
	began := time.Now()
	directory, err := s.readAnchoredSearchReports(ctx, repo, took)
	took.reports = time.Since(began) - took.places
	return directory, err
}

func (s *Service) readAnchoredSearchReports(ctx context.Context, repo domain.ContentHash, took *anchoredSearchTimes) (*anchoredSearchDirectory, error) {
	sessions, err := s.anchoredSessionStore()
	if err != nil {
		return nil, err
	}
	open, err := s.anchoredPublicationStore()
	if err != nil {
		return nil, err
	}
	marked, err := s.anchoredSearchStore(ctx)
	if err != nil {
		return nil, err
	}
	revisions, counts := s.meta.(outbound.RepositoryRevisions)
	if marked == nil || !counts {
		reports, err := sessions.ListRepositoryAnchoredSessions(ctx, repo)
		if err != nil {
			return nil, err
		}
		publications, err := open.ListAnchoredPublications(ctx, repo)
		if err != nil {
			return nil, err
		}
		return newAnchoredSearchDirectory(ctx, nil, nil, reports, publications)
	}
	revision, err := revisions.RepositoryRevision(ctx, repo)
	if err != nil {
		return nil, err
	}
	before := s.searchDirectories.get(repo)
	var packed *searchPackSet
	if before != nil {
		packed = before.packs
	}
	began := time.Now()
	packs, err := s.searchPacks(ctx, repo, packed)
	took.packs = time.Since(began)
	if err != nil {
		return nil, err
	}
	directory := before
	if before == nil || before.revision != revision || time.Since(before.checked) >= anchoredSearchDirectoryFresh {
		if directory, err = s.currentAnchoredReports(ctx, marked, repo, revision, before); err != nil {
			return nil, err
		}
	} else if before.blocks != nil && before.packs == packs {
		return before, nil
	}
	if directory == before {
		// Its reports are as they were: it may have been made when the
		// sessions were listed (seedAnchoredSearch), or before the packs.
		same := *before
		directory = &same
	}
	directory.packs = packs
	if err := directory.listBlocks(ctx, marked, repo, before, s.docsListed(), took); err != nil {
		return nil, err
	}
	s.searchDirectories.put(repo, directory)
	return directory, nil
}

// currentAnchoredReports makes the directory of the reports of a repository at
// its revision, without where their texts are. Only the reports that are not
// the same in the directory before are read; when there is none, that is the
// one stored with the packs, so that a server that has just started does not
// read them all. ctx is a read of the repository.
func (s *Service) currentAnchoredReports(ctx context.Context, marked outbound.AnchoredSearchStore, repo domain.ContentHash, revision domain.RepositoryRevision, before *anchoredSearchDirectory) (*anchoredSearchDirectory, error) {
	now := time.Now()
	stored := before == nil
	if stored {
		var err error
		if before, err = s.storedSearchReports(ctx, repo); err != nil {
			return nil, err
		}
	}
	marks, err := marked.ListAnchoredSessionMarks(ctx, repo)
	if err != nil {
		return nil, err
	}
	var same []*anchoredSearchReport
	changed := marks
	if before != nil {
		known := make(map[anchoredKey]*anchoredSearchReport, len(before.reports))
		for _, report := range before.reports {
			known[anchoredKey{report.mark.Provider, report.mark.SessionID}] = report
		}
		changed = nil
		for _, mark := range marks {
			if report, kept := known[anchoredKey{mark.Provider, mark.SessionID}]; kept && report.mark == mark {
				same = append(same, report)
			} else {
				changed = append(changed, mark)
			}
		}
	}
	if !stored && len(changed) == 0 && len(same) == len(before.reports) {
		// What is open of a session rests on the reports alone.
		again := *before
		again.revision, again.checked, again.changed = revision, now, 0
		return &again, nil
	}
	reports, publications, err := marked.ReadMarkedAnchoredSessions(ctx, repo, changed)
	if err != nil {
		return nil, err
	}
	directory, err := newAnchoredSearchDirectory(ctx, same, changed, reports, publications)
	if err != nil {
		return nil, err
	}
	directory.revision, directory.checked, directory.changed = revision, now, len(reports)
	if before != nil {
		directory.changed += len(before.reports) - len(same)
	}
	return directory, nil
}

// seedAnchoredSearch keeps what the list of the sessions read, when nothing is
// kept of the repository yet: the first search after a start would read all of
// it again, and it is mostly asked from the page that shows the list. ctx is
// the read the sessions and publications come from. It answers whether it
// kept them.
func (s *Service) seedAnchoredSearch(ctx context.Context, repo domain.ContentHash, sessions []domain.AnchoredSession, publications []domain.AnchoredPublication) (bool, error) {
	marked, err := s.anchoredSearchStore(ctx)
	revisions, counts := s.meta.(outbound.RepositoryRevisions)
	if err != nil || marked == nil || !counts || s.searchDirectories.get(repo) != nil {
		return false, err
	}
	revision, err := revisions.RepositoryRevision(ctx, repo)
	if err != nil {
		return false, err
	}
	marks, err := marked.ListAnchoredSessionMarks(ctx, repo)
	if err != nil {
		return false, err
	}
	directory, err := newAnchoredSearchDirectory(ctx, nil, marks, sessions, publications)
	if err != nil {
		return false, err
	}
	directory.revision, directory.checked = revision, time.Now()
	for _, report := range directory.reports {
		directory.size += report.size
	}
	s.searchDirectories.put(repo, directory)
	return true, nil
}

// newAnchoredSearchDirectory makes a directory of the reports that are the
// same as before and of those read now. marks are the marks of the ones read
// now, or nil when the directory is not kept.
func newAnchoredSearchDirectory(ctx context.Context, same []*anchoredSearchReport, marks []domain.AnchoredSessionMark, read []domain.AnchoredSession, publications []domain.AnchoredPublication) (*anchoredSearchDirectory, error) {
	fresh := make(map[anchoredKey]*anchoredSearchReport, len(read))
	for _, mark := range marks {
		fresh[anchoredKey{mark.Provider, mark.SessionID}] = &anchoredSearchReport{mark: mark, missing: true}
	}
	for _, session := range read {
		key := anchoredKey{session.Provider, session.SessionID}
		report := fresh[key]
		if report == nil {
			report = &anchoredSearchReport{mark: domain.AnchoredSessionMark{Provider: key.provider, SessionID: key.id}}
			fresh[key] = report
		}
		report.hold(session.ForSearch())
	}
	for _, publication := range publications {
		if report := fresh[anchoredKey{publication.Provider, publication.SessionID}]; report != nil {
			report.stored = publication.Ranges
		}
	}
	// What counts of a session may rest on what counts of its parents, so
	// one report that changed may change what is open of others: the views
	// are made again for all of them, from what is already read. Everything
	// counted here is known: it does not fail.
	counting := newAnchoredCounting(nil, nil)
	all := make([]*anchoredSearchReport, 0, len(same)+len(fresh))
	for _, report := range same {
		copied := *report
		all = append(all, &copied)
	}
	for _, report := range fresh {
		all = append(all, report)
	}
	for _, report := range all {
		if report.missing {
			continue
		}
		key := anchoredKey{report.session.Provider, report.session.SessionID}
		counting.sessions[key], counting.ranges[key] = report.session, report.stored
	}
	directory := &anchoredSearchDirectory{reports: all}
	for _, report := range all {
		report.open = nil
		if !report.missing && !report.session.Archived() && len(report.stored) > 0 {
			counted, err := counting.of(ctx, anchoredKey{report.session.Provider, report.session.SessionID})
			if err != nil {
				return nil, err
			}
			if view, ok := report.session.OpenView(counted); ok {
				report.open = &view
			}
		}
		report.size = report.bytes()
	}
	sort.Slice(all, func(left, right int) bool {
		one, other := all[left].session, all[right].session
		switch {
		case !one.UpdatedAt.Equal(other.UpdatedAt):
			return one.UpdatedAt.After(other.UpdatedAt)
		case one.Provider != other.Provider:
			return one.Provider < other.Provider
		}
		return one.SessionID < other.SessionID
	})
	return directory, nil
}

func (s *Service) docsListed() int {
	if s.searchListed > 0 {
		return s.searchListed
	}
	return conversationDocsListed
}

// listBlocks says where the texts of the conversations are. What a document
// holds never changes, so only the documents before does not name are asked
// for: the new ones, and those that were not indexed then. At most a number
// of them are, the ones of the newest conversations; the others stay
// unlisted, as those of before do. Those the packs hold are passed over.
func (d *anchoredSearchDirectory) listBlocks(ctx context.Context, texts outbound.ConversationTextStore, repo domain.ContentHash, before *anchoredSearchDirectory, most int, took *anchoredSearchTimes) error {
	d.blocks, d.unlisted = map[domain.ContentHash][]domain.ConversationBlock{}, map[domain.ContentHash]struct{}{}
	var docs []domain.ContentHash
	asked := map[domain.ContentHash]struct{}{}
	for _, report := range d.reports {
		content := report.session.Body.Content
		if report.missing || content == nil {
			continue
		}
		for _, part := range content.Parts {
			if d.packs.holds(part.Doc) {
				continue
			}
			later := false
			if before != nil {
				if blocks, listed := before.blocks[part.Doc]; listed {
					d.blocks[part.Doc] = blocks
					continue
				}
				_, later = before.unlisted[part.Doc]
			}
			if _, twice := asked[part.Doc]; twice {
				continue
			}
			if later || len(docs) >= most {
				d.unlisted[part.Doc] = struct{}{}
				continue
			}
			asked[part.Doc] = struct{}{}
			docs = append(docs, part.Doc)
		}
	}
	began := time.Now()
	listed, err := texts.ListConversationBlocks(ctx, repo, docs)
	took.places += time.Since(began)
	if err != nil {
		return err
	}
	for doc, blocks := range listed {
		d.blocks[doc] = blocks
	}
	d.size = d.packs.bytes() + anchoredUnlistedBytes*len(d.unlisted)
	for _, report := range d.reports {
		d.size += report.size
	}
	for _, blocks := range d.blocks {
		d.size += anchoredListedBytes(blocks)
	}
	return nil
}

// anchoredListedBytes is about how much memory a listed document takes.
func anchoredListedBytes(blocks []domain.ConversationBlock) int { return 160 + 112*len(blocks) }

// withListed is the directory with what was found out about documents it did
// not list: where their texts are, or that they are not indexed.
func (d *anchoredSearchDirectory) withListed(docs []domain.ContentHash, listed map[domain.ContentHash][]domain.ConversationBlock) *anchoredSearchDirectory {
	more := *d
	more.blocks, more.unlisted = maps.Clone(d.blocks), maps.Clone(d.unlisted)
	for _, doc := range docs {
		if _, unlisted := more.unlisted[doc]; !unlisted {
			continue
		}
		delete(more.unlisted, doc)
		more.size -= anchoredUnlistedBytes
		if blocks, indexed := listed[doc]; indexed {
			more.blocks[doc] = blocks
			more.size += anchoredListedBytes(blocks)
		}
	}
	return &more
}

// nextUnlisted names documents that are not listed yet, those of the newest
// conversations first and as many as asked for.
func (d *anchoredSearchDirectory) nextUnlisted(count int) []domain.ContentHash {
	var docs []domain.ContentHash
	named := map[domain.ContentHash]struct{}{}
	for _, report := range d.reports {
		if content := report.session.Body.Content; !report.missing && content != nil {
			for _, part := range content.Parts {
				_, unlisted := d.unlisted[part.Doc]
				if _, twice := named[part.Doc]; !unlisted || twice {
					continue
				}
				if len(docs) == count {
					return docs
				}
				named[part.Doc] = struct{}{}
				docs = append(docs, part.Doc)
			}
		}
	}
	return docs
}

// newestBlocks lists the first blocks of the newest conversations, as many as
// asked for.
func (d *anchoredSearchDirectory) newestBlocks(count int) []string {
	var blocks []string
	for _, report := range d.reports {
		content := report.session.Body.Content
		if report.missing || report.session.Archived() || content == nil {
			continue
		}
		for _, part := range content.Parts {
			for _, block := range d.blocks[part.Doc] {
				if len(blocks) == count {
					return blocks
				}
				blocks = append(blocks, block.Hash)
			}
		}
	}
	return blocks
}

// bytes is about how much memory the report takes.
func (r *anchoredSearchReport) bytes() int {
	size := 1024 + 128*len(r.stored) + len(r.commits)
	views := []*domain.AnchoredSession{&r.session}
	if r.open != nil {
		views = append(views, r.open)
	}
	for number, view := range views {
		size += 160 * len(view.Body.Segments)
		for _, segment := range view.Body.Segments {
			size += 176 * len(segment.Commits)
			if number > 0 {
				// The open view shares the texts of the report.
				continue
			}
			for _, commit := range segment.Commits {
				size += len(commit.SHA) + len(commit.Subject) + 48
			}
		}
	}
	if content := r.session.Body.Content; content != nil {
		size += 176 * len(content.Parts)
	}
	return size
}
