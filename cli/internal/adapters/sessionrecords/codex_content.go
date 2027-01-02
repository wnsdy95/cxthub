package sessionrecords

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// CodexContent reads the conversation of a Codex thread's records. A record
// is one item of the thread; the items are converted by the codec that reads
// the shape Codex publishes for them, and masked as capture masks.
//
// The items are read from the thread history database, the place the records
// themselves were listed from, so that the conversation and the report it
// belongs to cannot disagree.
type CodexContent struct {
	home string
	rows SQLiteRows
	// partBytes is where a part of a conversation is sealed.
	partBytes int
	// scrubWorkers bounds the workers that scrub parts; zero is as many as
	// Go runs threads (WithScrubWorkers).
	scrubWorkers int
	// withoutPatternScrub leaves the pattern scrub out
	// (WithoutPatternScrub).
	withoutPatternScrub bool
	// others read back the suspected strings of other tools' sessions
	// (LearningFrom).
	others []suspectedPlaceReader
}

// NewCodexContent reads the databases under the Codex home directory.
func NewCodexContent(home string) *CodexContent {
	return &CodexContent{home: home, rows: sqliteProgramRows, partBytes: domain.SessionPartBytes}
}

// WithScrubWorkers bounds how many workers scrub the parts of one read: the
// collector, which runs while the person works, leaves them part of the
// computer. Zero, the default, uses as many as Go runs threads.
func (c *CodexContent) WithScrubWorkers(n int) *CodexContent {
	c.scrubWorkers = n
	return c
}

// WithoutPatternScrub reads the conversation with the values listed in
// .cxtsecrets masked, as always, but without the pattern scrub and without
// hiding local paths: what the count of suspected secrets reads, which applies
// the steps it needs itself (capture.SuspectedInDoc). Nothing read so is
// uploaded.
func (c *CodexContent) WithoutPatternScrub() *CodexContent {
	c.withoutPatternScrub = true
	return c
}

// ReadSessionParts converts the records named by ids, in order, into the
// parts of the thread's conversation that follow what from stands for. A
// record that is no longer among the thread's items is listed as missing,
// never skipped silently. The thread's items are asked for anew every time:
// no place to go on from is remembered.
func (c *CodexContent) ReadSessionParts(ctx context.Context, repoRoot string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error) {
	out := domain.SessionPartsRead{}
	if records.Provider != domain.ProviderCodex || !codexThreadID.MatchString(records.ID) {
		return out, fmt.Errorf("no Codex thread is recorded for session %s", records.ID)
	}
	items, err := c.threadItems(ctx, records.ID)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if errors.Is(err, errSQLiteMissing) {
			return out, fmt.Errorf("session %s: the sqlite3 program is not installed, so the thread's items were not read", records.ID)
		}
		if errors.Is(err, errCodexHistoryMissing) {
			return out, fmt.Errorf("session %s: %w", records.ID, err)
		}
		return out, fmt.Errorf("session %s: %s", records.ID, codexReadFailure(ctx, c.home, c.rows, err))
	}
	c.giveCompactionSummaries(records.ID, items, ids)
	sizes := make([]int, len(ids))
	for index, id := range ids {
		item, ok := items[id]
		if !ok {
			out.Missing = append(out.Missing, id)
			continue
		}
		sizes[index] = len(item.JSON)
	}
	if len(out.Missing) > 0 {
		return out, nil
	}
	cut, sealed := domain.CutSessionParts(sizes, c.partBytes)
	envelope, events, at := from.Envelope, from.Events, 0
	// The thread is named by the report's own identifier.
	envelope.SessionOriginID = records.ID
	// The pattern scrub of each part runs beside the conversion of the parts
	// after it; the parts are returned once every one is scrubbed.
	parts := make([]domain.SessionPartRead, len(cut))
	step, err := openSuspectedStep(ctx, repoRoot, records, c.withoutPatternScrub, append([]suspectedPlaceReader{c}, c.others...), len(cut))
	if err != nil {
		return domain.SessionPartsRead{}, err
	}
	// recordAt is the record an event of a part comes from.
	recordAt := func(part, event int) string {
		first := 0
		for _, held := range cut[:part] {
			first += held
		}
		for index, count := range parts[part].Counts {
			if event < count {
				return ids[first+index]
			}
			event -= count
		}
		return ""
	}
	if step != nil {
		// cxt up to 0.6.0 took the records of a converted thread for copies
		// of another's with the same names and could leave them out, so that
		// a report of later ones does not say that these were uploaded.
		step.always = func(part, event int) bool {
			turn, _, _ := strings.Cut(recordAt(part, event), "/")
			return domain.ConvertedCodexTurn(turn)
		}
	}
	scrubber := newPartScrubber(parts, repoRoot, scrubWorkers(c.scrubWorkers, len(cut)), c.withoutPatternScrub).withSuspected(step)
	defer func() {
		if scrubber != nil {
			scrubber.wait()
		}
	}()
	// The count asks once what is listed and masks only the items that hold
	// it; a read to upload reads the list for each item, as it is by then.
	listed := func([]byte) bool { return true }
	if c.withoutPatternScrub && len(ids) > 0 {
		if listed, err = capture.ListedSecrets(repoRoot); err != nil {
			return domain.SessionPartsRead{}, err
		}
	}
	for index, held := range cut {
		if err := ctx.Err(); err != nil {
			return domain.SessionPartsRead{}, err
		}
		chosen := make([]codec.CodexItem, 0, held)
		for _, id := range ids[at : at+held] {
			item := items[id]
			// The same two masking steps capture applies: the repository's
			// listed secret values on the tool's bytes, then the pattern scrub
			// on events.
			if listed(item.JSON) {
				scrubbed, _, err := capture.ScrubSecrets(item.JSON, repoRoot)
				if err != nil {
					return domain.SessionPartsRead{}, err
				}
				item.JSON = scrubbed
			}
			chosen = append(chosen, item)
		}
		doc, counts, err := codec.DecodeCodexItemsCounted(chosen, envelope, events)
		if err != nil {
			return domain.SessionPartsRead{}, fmt.Errorf("session %s: %w", records.ID, err)
		}
		envelope = doc.Envelope
		events += len(doc.Events)
		parts[index] = domain.SessionPartRead{Counts: counts, Events: doc.Events, Envelope: envelope, Sealed: sealed || index < len(cut)-1}
		scrubber.scrub(index)
		at += held
	}
	done := scrubber
	scrubber = nil
	done.wait()
	if step != nil {
		out.Suspected, out.Again, err = step.finish(ctx, parts, func(part, event int) domain.SuspectedPlace {
			return domain.SuspectedPlace{Record: recordAt(part, event)}
		}, from, func(forms [][]byte) (bool, error) {
			return codexHoldsBefore(items, ids, forms), nil
		})
		if err != nil || out.Again {
			return domain.SessionPartsRead{Again: out.Again}, err
		}
	}
	out.Parts = parts
	return out, nil
}

// errCodexHistoryMissing reports that Codex keeps no thread history database
// under its home directory.
var errCodexHistoryMissing = errors.New("no Codex thread history database was found")

type codexContentRow struct {
	TurnID      string `json:"turn_id"`
	ItemID      string `json:"item_id"`
	CreatedAtMs int64  `json:"created_at_ms"`
	ItemJSON    string `json:"item_json"`
	Ordinal     int64  `json:"rollout_ordinal"`
}

// threadItems returns the items of one thread by record identifier.
func (c *CodexContent) threadItems(ctx context.Context, threadID string) (map[string]codec.CodexItem, error) {
	history := latestVersionedFile(c.home, "thread_history_", ".sqlite")
	if history == "" {
		if items, err := rolloutItems(c.home, threadID); err != nil || items != nil {
			return items, err
		}
		return nil, errCodexHistoryMissing
	}
	items := map[string]codec.CodexItem{}
	query := "SELECT turn_id, item_id, created_at_ms, item_json, rollout_ordinal FROM thread_items WHERE thread_id='" + threadID + "' ORDER BY rollout_ordinal"
	err := c.rows(ctx, history, query, func(raw json.RawMessage) error {
		var row codexContentRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return err
		}
		record := row.TurnID + "/" + row.ItemID
		if _, dup := items[record]; !dup {
			items[record] = codec.CodexItem{TurnID: row.TurnID, CreatedAtMs: row.CreatedAtMs, Ordinal: row.Ordinal, JSON: json.RawMessage(row.ItemJSON)}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		if kept, err := rolloutItems(c.home, threadID); err != nil || kept != nil {
			return kept, err
		}
	}
	return items, nil
}
