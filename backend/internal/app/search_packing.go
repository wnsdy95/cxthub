package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// searchPackingTick is how often the worker looks for repositories that
	// changed.
	searchPackingTick = time.Minute
	// searchPackingRest is how many times as long as a piece of work took the
	// worker waits after it, so that it takes a fifth of a small database at
	// most, and searchPackingRestMost bounds the wait.
	searchPackingRest     = 4
	searchPackingRestMost = 30 * time.Second
	// searchPackingTurn is how long the worker stays with one repository
	// while others may wait.
	searchPackingTurn = time.Minute
	// searchPackEvents and searchPackTextBytes end a pack: one that has as
	// many events, or was made of as much text, is stored.
	searchPackEvents    = 16 << 10
	searchPackTextBytes = 24 << 20
	// A pack of fewer events than searchPackEvents is put together with the
	// others of its size, of up to searchPackGrowth times as many events,
	// once there are searchPackGrowth of them. So an upload adds a small
	// pack, and no event is written more than a few times.
	searchPackGrowth = 4
	searchPackTiers  = 4
	// searchPackDeadKept is how long a pack may keep words of conversations
	// that are not searched any more: ones that went on, ones that were
	// archived or removed, and ones that newer ones took the place of. When
	// they are a quarter of its events it is made again at once.
	searchPackDeadKept = 6 * time.Hour
	// searchPackedBytes bounds what is searched in the packs of a
	// repository. With the quarter that is not they stay under
	// searchPackBytes, past which a search would read none of them.
	searchPackedBytes = searchPackBytes / 8 * 5
	// searchReportsKept is how old the stored reports are, when some changed
	// since, before they are stored again.
	searchReportsKept = 15 * time.Minute
)

// SearchPackingConfig is what the worker needs: the stores of the sessions,
// of their documents and of the repositories.
type SearchPackingConfig struct {
	Metadata     outbound.MetadataStore
	Blobs        outbound.BlobStore
	Repositories outbound.RepositoryStore
}

// SearchPacking keeps the packs of the words of conversations up to date that
// the session search looks in, and stores the reports as a search reads them.
// It runs where the other maintenance runs: in the API process without
// external workers, else in cxt-worker. It changes nothing a search answers,
// only how long that takes, and what it did not get to is searched without
// it. Everything it does is one bounded piece after another, each stored as
// one change: it goes on after a restart where it was, and of two that run at
// once one finds that its work was done.
type SearchPacking struct {
	service *Service
	store   outbound.SearchIndexStore
	// rest waits after a piece of work that took some time, and turn is
	// searchPackingTurn; a test lowers both. So it does with packBytes and
	// reportBytes, which are searchPackedBytes and storedSearchReportsBytes.
	rest                   func(ctx context.Context, took time.Duration) error
	turn                   time.Duration
	packBytes, reportBytes int
}

// NewSearchPacking answers the worker; on a store without packs (the
// development file store) it does nothing.
func NewSearchPacking(config SearchPackingConfig) (*SearchPacking, error) {
	if !rootAdapterPresent(config.Metadata) || config.Blobs != nil && !rootAdapterPresent(config.Blobs) || config.Repositories != nil && !rootAdapterPresent(config.Repositories) {
		return nil, domain.ErrValidation
	}
	worker := &SearchPacking{turn: searchPackingTurn, packBytes: searchPackedBytes, reportBytes: storedSearchReportsBytes, rest: func(ctx context.Context, took time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(searchPackingRest*took, searchPackingRestMost)):
			return nil
		}
	}}
	store, packs := config.Metadata.(outbound.SearchIndexStore)
	_, reports := config.Metadata.(outbound.AnchoredSearchStore)
	_, revisions := config.Metadata.(outbound.RepositoryRevisions)
	if packs && reports && revisions && config.Blobs != nil {
		worker.store, worker.service = store, NewService(config.Metadata, config.Blobs, config.Repositories)
	}
	return worker, nil
}

// Run brings the packs up to date once a minute until ctx ends.
func (w *SearchPacking) Run(ctx context.Context) {
	if w == nil || w.store == nil {
		return
	}
	writable, err := w.store.SearchPacksWritable(ctx)
	for wait := searchPackingTick; err != nil; wait = min(2*wait, time.Hour) {
		log.Printf("search packs: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		writable, err = w.store.SearchPacksWritable(ctx)
	}
	if !writable {
		log.Print("search packs: this server's database account may not write the search packs or may not execute pg_control_system(); they are not brought up to date until schemas/db/runtime_rights/0210.sql is run, or that right given, and the server started again")
		return
	}
	ticker := time.NewTicker(searchPackingTick)
	defer ticker.Stop()
	for {
		more, err := w.Process(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("search packs: %v", err)
		}
		if more && err == nil && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Process goes through the repositories that changed, and says whether one of
// them needs another turn. One that fails is left to the next time, and does
// not stop the ones after it.
func (w *SearchPacking) Process(ctx context.Context) (more bool, err error) {
	if w == nil || w.store == nil {
		return false, nil
	}
	ctx = inbound.WithSystemActor(ctx)
	var failures []error
	for repo := domain.ContentHash(""); ; {
		if repo, err = w.store.NextSearchRepository(ctx, repo, storedSearchReportsFormat()); err != nil || repo == "" {
			return more, errors.Join(append(failures, err)...)
		}
		again, err := w.repository(ctx, repo)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil && !errors.Is(err, domain.ErrConflict) {
			failures = append(failures, fmt.Errorf("repository %s: %w", repo, err))
		}
		more = more || again
	}
}

// searchPackingTurnOf is the work on one repository.
type searchPackingTurnOf struct {
	*SearchPacking
	repo  domain.ContentHash
	ends  time.Time
	packs *searchPackSet
	// wanted is what is to be in packs (choose), and size about how much of
	// the packs there are is that.
	wanted map[domain.ContentHash]struct{}
	size   int
	// again is how long from now there is more to do, or nil.
	again *time.Duration
	// documents, events, made and merged count what was done.
	documents, events, made, merged int
}

// after has the repository looked at again after this long, or before.
func (t *searchPackingTurnOf) after(wait time.Duration) {
	if t.again == nil || wait < *t.again {
		t.again = &wait
	}
}

func (t *searchPackingTurnOf) over() bool { return time.Now().After(t.ends) }

// repository brings the packs of one repository up to date, and answers true
// when its turn ended before that was done.
func (w *SearchPacking) repository(ctx context.Context, repo domain.ContentHash) (bool, error) {
	began := time.Now()
	directory, err := repositoryRead(ctx, w.service, func(bound context.Context) (*anchoredSearchDirectory, error) {
		revision, err := w.service.meta.(outbound.RepositoryRevisions).RepositoryRevision(bound, repo)
		if err != nil {
			return nil, err
		}
		return w.service.currentAnchoredReports(bound, w.service.meta.(outbound.AnchoredSearchStore), repo, revision, nil)
	})
	if err != nil {
		return false, err
	}
	turn := &searchPackingTurnOf{SearchPacking: w, repo: repo, ends: began.Add(w.turn), wanted: map[domain.ContentHash]struct{}{}}
	if err := turn.list(ctx); err != nil {
		return false, err
	}
	// What a search looks in: the documents of the sessions that are not
	// archived, the newest first.
	var searched []domain.AnchoredContentPart
	for _, report := range directory.reports {
		if content := report.session.Body.Content; !report.missing && !report.session.Archived() && content != nil {
			searched = append(searched, content.Parts...)
		}
	}
	missing := turn.choose(searched)
	if err := w.rest(ctx, time.Since(began)); err != nil {
		return false, err
	}
	if err := turn.add(ctx, missing); err != nil {
		return false, err
	}
	if err := turn.tidy(ctx); err != nil {
		return false, err
	}
	if err := turn.keepReports(ctx, directory); err != nil {
		return false, err
	}
	more := turn.again != nil && *turn.again <= 0
	if turn.made+turn.merged > 0 {
		log.Printf("search packs: repository %s: %d documents of %d events in %d packs, %d packs put together or cleaned, in %s; more to do %v", repo, turn.documents, turn.events, turn.made, turn.merged, time.Since(began).Round(time.Millisecond), more)
	}
	return more, nil
}

// list reads which packs there are now.
func (t *searchPackingTurnOf) list(ctx context.Context) error {
	listed, err := t.store.ListSearchPacks(ctx, t.repo)
	if err != nil {
		return err
	}
	t.packs, err = readSearchPacks(ctx, t.store, t.repo, listed, t.packs)
	return err
}

// choose says which of the documents, given the newest first, are to be in
// packs, and answers those that are in none with their joints: a pack made
// before there were joints is searched until its documents are in newer ones,
// where they take their place. Of a repository with more than
// packBytes the oldest conversations are left out, to be searched as they are,
// and tidy takes them out of the packs again as newer ones come. How large a
// document is in a pack is told by its events, and before it is in one by what
// the events of the others take.
func (t *searchPackingTurnOf) choose(parts []domain.AnchoredContentPart) (missing []domain.AnchoredContentPart) {
	events, size := 0, 0
	for _, kept := range t.packs.packs {
		if kept.pack != nil {
			events, size = events+kept.pack.Events(), size+kept.pack.Size()
		}
	}
	chosen := 0
	for _, part := range parts {
		if _, twice := t.wanted[part.Doc]; twice || part.Events == 0 {
			continue
		}
		held, isHeld := t.packs.docs[part.Doc]
		takes := 0
		if isHeld {
			pack := t.packs.packs[held.pack].pack
			takes = pack.Size() * held.doc.Events / max(1, pack.Events())
		} else if events > 0 {
			takes = size * part.Events / events
		}
		if chosen += takes; chosen > t.packBytes {
			break
		}
		t.wanted[part.Doc] = struct{}{}
		if isHeld && held.doc.Jointed {
			t.size += takes
		} else {
			missing = append(missing, part)
		}
	}
	return missing
}

// add puts documents that are in no pack in new ones, until the turn ends.
// What is not indexed is left to be searched as it is.
func (t *searchPackingTurnOf) add(ctx context.Context, missing []domain.AnchoredContentPart) error {
	var packer domain.ConversationPacker
	text, size := 0, t.size
	store := func() error {
		if packer.Events() == 0 {
			return nil
		}
		began := time.Now()
		parts := packer.Parts()
		size += len(parts.Words) + 4*len(parts.Docs) + 6*len(parts.Starts)
		if err := t.store.PutSearchPack(ctx, t.repo, parts, nil); err != nil {
			return err
		}
		t.made, t.events = t.made+1, t.events+parts.Events
		packer, text = domain.ConversationPacker{}, 0
		return t.rest(ctx, time.Since(began))
	}
	for number, part := range missing {
		if t.over() {
			t.after(0)
			break
		}
		if size > t.packBytes {
			// The ones after it are older (choose), and are not to stay in
			// packs without joints either.
			for _, older := range missing[number:] {
				delete(t.wanted, older.Doc)
			}
			break
		}
		texts, marks, err := t.read(ctx, part)
		if err != nil {
			return err
		}
		if marks == nil {
			// Nor is it searched in an older pack.
			delete(t.wanted, part.Doc)
			continue
		}
		packer.Add(part.Doc, texts, marks)
		t.documents++
		for _, event := range texts {
			text += len(event.Text)
		}
		if packer.Events() >= searchPackEvents || text >= searchPackTextBytes {
			if err := store(); err != nil {
				return err
			}
		}
	}
	if err := store(); err != nil || t.made == 0 {
		return err
	}
	return t.list(ctx)
}

// read reads the texts of a document and who spoke in each event and when. It
// answers no marks for a document that is not indexed.
func (t *searchPackingTurnOf) read(ctx context.Context, part domain.AnchoredContentPart) ([]domain.ConversationBlockEvent, []domain.ConversationMark, error) {
	var texts []domain.ConversationBlockEvent
	var marks []domain.ConversationMark
	for len(marks) < part.Events {
		began, first := time.Now(), len(marks)
		var spoken []*domain.DocEventIndex
		next, err := t.store.ReadConversationTexts(ctx, t.repo, part.Doc, len(marks), func(event domain.DocEventIndex) {
			marks = append(marks, domain.ConversationMark{})
			if event.Text == "" {
				return
			}
			texts = append(texts, domain.ConversationBlockEvent{Ordinal: event.Index, Text: event.Text})
			if role := domain.Role(event.Role); role != domain.RoleSystem && role != domain.RoleDeveloper {
				event.Text = ""
				spoken = append(spoken, &event)
			}
		})
		if err != nil {
			return nil, nil, err
		}
		if next != len(marks) {
			return nil, nil, domain.ErrIntegrity
		}
		if next == first {
			return nil, nil, nil
		}
		for place, start := range t.service.conversationEventStarts(ctx, t.repo, part.Doc, spoken, true) {
			if start == nil {
				marks[spoken[place].Index].Unread = true
				continue
			}
			marks[spoken[place].Index] = domain.ConversationEventMark(start)
		}
		if err := t.rest(ctx, time.Since(began)); err != nil {
			return nil, nil, err
		}
	}
	if len(marks) != part.Events {
		return nil, nil, nil
	}
	return texts, marks, nil
}

// searchPackTier is which packs a pack of this many events is put together
// with; one of the last tier is not.
func searchPackTier(events int) int {
	tier := 0
	for most := searchPackEvents; tier < searchPackTiers; tier++ {
		if events < most>>(2*(searchPackTiers-1-tier)) {
			break
		}
	}
	return tier
}

// tidy puts small packs together, and makes those again that hold too much
// that is not searched any more, until the turn ends.
func (t *searchPackingTurnOf) tidy(ctx context.Context) error {
	for {
		packs, err := t.untidy(ctx)
		if err != nil || len(packs) == 0 {
			return err
		}
		if t.over() {
			t.after(0)
			return nil
		}
		if err := t.merge(ctx, packs); err != nil {
			return err
		}
		t.merged += len(packs)
		if err := t.list(ctx); err != nil {
			return err
		}
	}
}

// live says whether a document is searched in this pack: it is wanted, and
// not in another one of the packs as well.
func (t *searchPackingTurnOf) live(pack int, doc domain.ContentHash) bool {
	_, wanted := t.wanted[doc]
	return wanted && t.packs.docs[doc].pack == pack
}

// untidy names packs that are to be made one, or none.
func (t *searchPackingTurnOf) untidy(ctx context.Context) ([]int, error) {
	if len(t.packs.packs) == 0 {
		return nil, nil
	}
	made, err := t.store.SearchPackAges(ctx, t.repo)
	if err != nil {
		return nil, err
	}
	tiers := make([][]int, searchPackTiers+1)
	var due []time.Duration
	for number, kept := range t.packs.packs {
		if kept.pack == nil {
			// It cannot be read: its documents are put in a new one.
			return []int{number}, nil
		}
		live, all := 0, kept.pack.Events()
		for _, doc := range kept.pack.Docs {
			if t.live(number, doc.Doc) {
				live += doc.Events
			}
		}
		if dead := all - live; dead > 0 {
			left := searchPackDeadKept - time.Since(made[kept.id])
			if dead*4 >= all || left <= 0 {
				return []int{number}, nil
			}
			due = append(due, left)
		}
		tier := searchPackTier(live)
		tiers[tier] = append(tiers[tier], number)
	}
	for _, packs := range tiers[:searchPackTiers] {
		if len(packs) >= searchPackGrowth {
			return packs[:searchPackGrowth], nil
		}
	}
	for _, left := range due {
		t.after(left)
	}
	return nil, nil
}

// merge makes one pack of several, of what is searched in them.
func (t *searchPackingTurnOf) merge(ctx context.Context, packs []int) error {
	began := time.Now()
	var sources []domain.ConversationPackSource
	var replaced []int64
	keep := map[domain.ContentHash]struct{}{}
	for _, number := range packs {
		kept := t.packs.packs[number]
		replaced = append(replaced, kept.id)
		if kept.pack == nil {
			t.after(0)
			continue
		}
		live := false
		for _, doc := range kept.pack.Docs {
			if t.live(number, doc.Doc) {
				keep[doc.Doc], live = struct{}{}, true
			}
		}
		if !live {
			continue
		}
		source := domain.ConversationPackSource{Pack: kept.pack}
		var err error
		if source.Lists, err = t.store.ReadWholeSearchPack(ctx, kept.id, false); err != nil {
			return err
		}
		if source.Marks, err = t.store.ReadWholeSearchPack(ctx, kept.id, true); err != nil {
			return err
		}
		sources = append(sources, source)
	}
	merged, err := domain.MergeConversationPacks(sources, func(doc domain.ContentHash) bool { _, kept := keep[doc]; return kept })
	if errors.Is(err, domain.ErrIntegrity) {
		// The documents are put in new packs from their texts.
		log.Printf("search packs: repository %s: packs %v are made again: %v", t.repo, replaced, err)
		merged, err = domain.ConversationPackParts{}, nil
		t.after(0)
	}
	if err != nil {
		return err
	}
	if err := t.store.PutSearchPack(ctx, t.repo, merged, replaced); err != nil {
		return err
	}
	return t.rest(ctx, time.Since(began))
}

// keepReports stores what the turn came to, and the reports when they changed
// since they were stored and that is a while ago. Of a repository with too
// many none are stored, nor are older ones kept: those of another format or
// database would have the repository looked at for ever.
func (t *searchPackingTurnOf) keepReports(ctx context.Context, directory *anchoredSearchDirectory) error {
	age, kept, err := t.store.SearchReportsAge(ctx, t.repo, storedSearchReportsFormat())
	if err != nil {
		return err
	}
	store := !kept || directory.changed > 0
	if left := searchReportsKept - age; store && kept && left > 0 {
		store = false
		t.after(left)
	}
	if err := t.store.PutSearchState(ctx, t.repo, directory.revision, t.again); err != nil || !store {
		return err
	}
	reports, err := directory.stored(t.reportBytes)
	if err != nil {
		return err
	}
	return t.store.PutSearchReports(ctx, t.repo, reports)
}
