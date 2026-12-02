package domain

import (
	"fmt"
	"sort"
	"time"
)

// The token usage of a session is what its uploader's CLI counted from the
// tool's own records: the tokens of each message once, in 15-minute slots of
// UTC time. Within a slot the CLI splits again at every point publication can
// open the session at (a segment boundary, the start of the uncommitted part,
// a turn), so every slot it reports lies inside one range a reader other than
// the uploader can be given. The server keeps a session's usage whole,
// replaced on each upload, and only ever adds it up.

const (
	// AnchoredUsageRuleVersion is the version of the counting rules this
	// server understands.
	AnchoredUsageRuleVersion = 1
	// AnchoredUsageSlotSeconds is the length of a slot. Every UTC offset in
	// use is a multiple of it, so a slot never straddles a local midnight.
	AnchoredUsageSlotSeconds = 900

	anchoredUsageSlotLimit    = 20000
	anchoredUsageTokenLimit   = 1_000_000_000_000
	anchoredUsageMessageLimit = 1_000_000
	// anchoredUsageSpanMargin is how far a slot may lie outside the times the
	// report gives for the session: a record's slot starts up to 15 minutes
	// before the record.
	anchoredUsageSpanMargin = 15 * time.Minute
	// anchoredUsageClockSkew is how far into the future a slot may lie when
	// the report names no time of its own.
	anchoredUsageClockSkew = 24 * time.Hour
)

// anchoredUsageEpoch is the earliest slot taken: no coding agent wrote a
// record before it.
var anchoredUsageEpoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// AnchoredUsageSlot is the usage of the messages of one slot of a session
// that lie between two records of it. FirstOrdinal and LastOrdinal are the
// positions, among the session's own records, of the first and the last
// message it counts, as the ranges of the report number them.
type AnchoredUsageSlot struct {
	At           time.Time `json:"at"`
	FirstOrdinal int       `json:"first_ordinal"`
	LastOrdinal  int       `json:"last_ordinal"`
	Output       int64     `json:"output"`
	Input        int64     `json:"input"`
	CacheWrite   int64     `json:"cache_write"`
	CacheRead    int64     `json:"cache_read"`
	Messages     int       `json:"messages"`
}

// AnchoredSessionUsage is what a CLI uploads for one session's usage. BodyHash
// names the stored report the usage was counted against: the ordinals are
// that report's, and usage counted against another report is refused.
type AnchoredSessionUsage struct {
	RuleVersion int                 `json:"rule_version"`
	BodyHash    ContentHash         `json:"body_hash"`
	Slots       []AnchoredUsageSlot `json:"slots"`
}

// AnchoredUsageReceipt answers an upload of usage: how many slots are stored.
type AnchoredUsageReceipt struct {
	Stored int `json:"stored"`
}

func anchoredUsageInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: session usage: %s", ErrValidation, fmt.Sprintf(format, args...))
}

// Validate checks that an upload is well formed: slots aligned to the slot
// length and in order of time then first ordinal, ranges that do not overlap
// within a slot, and counts within their bounds. Whether the ordinals fit the
// stored report is checked against it (ForReport).
func (u AnchoredSessionUsage) Validate() error {
	if u.RuleVersion != AnchoredUsageRuleVersion {
		return anchoredUsageInvalid("rule version %d is not supported", u.RuleVersion)
	}
	if err := ValidateContentHash(u.BodyHash); err != nil {
		return anchoredUsageInvalid("it names no report by its body hash")
	}
	if len(u.Slots) > anchoredUsageSlotLimit {
		return anchoredUsageInvalid("more than %d slots", anchoredUsageSlotLimit)
	}
	for index, slot := range u.Slots {
		if slot.At.IsZero() || slot.At.Nanosecond() != 0 || slot.At.Unix()%AnchoredUsageSlotSeconds != 0 {
			return anchoredUsageInvalid("slot %d does not start at a multiple of %d seconds", index+1, AnchoredUsageSlotSeconds)
		}
		if slot.FirstOrdinal < 0 || slot.LastOrdinal < slot.FirstOrdinal {
			return anchoredUsageInvalid("slot %d must name its first record at or after 0 and its last at or after the first", index+1)
		}
		for _, count := range []int64{slot.Output, slot.Input, slot.CacheWrite, slot.CacheRead} {
			if count < 0 || count > anchoredUsageTokenLimit {
				return anchoredUsageInvalid("slot %d has a token count outside 0 to %d", index+1, int64(anchoredUsageTokenLimit))
			}
		}
		if slot.Messages < 0 || slot.Messages > anchoredUsageMessageLimit {
			return anchoredUsageInvalid("slot %d has a message count outside 0 to %d", index+1, anchoredUsageMessageLimit)
		}
		if index == 0 {
			continue
		}
		previous := u.Slots[index-1]
		switch {
		case slot.At.Before(previous.At):
			return anchoredUsageInvalid("slot %d starts before the slot before it", index+1)
		case slot.At.Equal(previous.At) && slot.FirstOrdinal <= previous.LastOrdinal:
			// In order of first ordinal, and not overlapping the one before:
			// within one slot the ranges are disjoint.
			return anchoredUsageInvalid("slot %d overlaps or comes before the slot before it", index+1)
		}
	}
	return nil
}

// ForReport checks the upload against the stored report it was counted
// against and returns the slots to store, in UTC. Every ordinal must be one
// of the report's records.
//
// A slot outside the report's own time span (from 15 minutes before the
// session started to 15 minutes after the last time the report gives for it;
// without those times, from 2020 to a day after now) is dropped, not refused:
// a record whose clock was wrong would otherwise lose the whole session's
// usage, and what is dropped is bounded by the report itself.
func (u AnchoredSessionUsage) ForReport(session AnchoredSession, now time.Time) ([]AnchoredUsageSlot, error) {
	if err := u.Validate(); err != nil {
		return nil, err
	}
	last := session.Body.Records - 1
	earliest, latest := session.Body.usageSpan(now)
	slots := make([]AnchoredUsageSlot, 0, len(u.Slots))
	for index, slot := range u.Slots {
		if slot.LastOrdinal > last {
			return nil, anchoredUsageInvalid("slot %d names record %d; the report has %d", index+1, slot.LastOrdinal, session.Body.Records)
		}
		slot.At = slot.At.UTC()
		if slot.At.Before(earliest) || slot.At.After(latest) {
			continue
		}
		slots = append(slots, slot)
	}
	return slots, nil
}

// usageSpan is the time span the slots of a report's usage may lie in.
func (b AnchoredSessionBody) usageSpan(now time.Time) (time.Time, time.Time) {
	earliest, latest := anchoredUsageEpoch, now.UTC().Add(anchoredUsageClockSkew)
	if b.StartedAt != nil && b.StartedAt.Add(-anchoredUsageSpanMargin).After(earliest) {
		earliest = b.StartedAt.UTC().Add(-anchoredUsageSpanMargin)
	}
	var ended *time.Time
	later := func(at *time.Time) {
		if at != nil && (ended == nil || at.After(*ended)) {
			ended = at
		}
	}
	later(b.EndedAt)
	for _, segment := range b.Segments {
		later(segment.EndedAt)
	}
	if b.Uncommitted != nil {
		later(b.Uncommitted.EndedAt)
	}
	if ended != nil {
		latest = ended.UTC().Add(anchoredUsageSpanMargin)
	}
	return earliest, latest
}

// AnchoredUsageOpen reports whether a usage slot counts for a reader other
// than the uploader. It follows content access (PublishedEvents), not the
// segments OpenView shows: the slot counts when every record it counts lies
// in one of the merged spans open (PublishedOrdinals), so a slot inside the
// open part of a segment counts even where OpenView hides that segment
// because the segment is open only in part. Those records' conversation is
// open to the reader too; nothing is counted that the reader cannot read.
func AnchoredUsageOpen(open [][2]int, first, last int) bool {
	for _, span := range open {
		if span[0] <= first && last < span[1] {
			return true
		}
	}
	return false
}

// TokenUsageQuery selects the usage a read of one person's token activity
// adds up: the person's slots in [From, To), of the repositories named (all
// of them when Repos is nil), of public repositories only when PublicOnly is
// set, and of what is open only when OpenOnly is set. A session that is
// archived, or whose parent or a parent's parent is, is never counted.
type TokenUsageQuery struct {
	Uploader   string
	From, To   time.Time
	Repos      []ContentHash
	PublicOnly bool
	OpenOnly   bool
}

// TokenUsageRow is a session's usage in one slot of one repository, as the
// stores read it before the counting rule is applied.
type TokenUsageRow struct {
	Repo      ContentHash
	Provider  ProviderKind
	SessionID string
	At        time.Time
	Tokens    int64
}

// TokenUsageSlot is what one slot adds up to.
type TokenUsageSlot struct {
	At     time.Time
	Tokens int64
}

// SumTokenUsage applies the counting rule to the rows of one person: the rows
// of a session in a slot add up within each repository; a session reported
// to several repositories (one tool session that worked in two of them)
// counts once, at the largest of those repositories' sums for the slot,
// because the tokens belong to the session and the repositories only decide
// who may see them; the sessions then add up per slot. The slots come out in
// order of time.
func SumTokenUsage(rows []TokenUsageRow) []TokenUsageSlot {
	type repoKey struct {
		repo     ContentHash
		provider ProviderKind
		session  string
		at       int64
	}
	type sessionKey struct {
		provider ProviderKind
		session  string
		at       int64
	}
	perRepo := map[repoKey]int64{}
	for _, row := range rows {
		perRepo[repoKey{row.Repo, row.Provider, row.SessionID, row.At.Unix()}] += row.Tokens
	}
	perSession := map[sessionKey]int64{}
	for key, tokens := range perRepo {
		session := sessionKey{key.provider, key.session, key.at}
		if tokens > perSession[session] {
			perSession[session] = tokens
		}
	}
	perSlot := map[int64]int64{}
	for key, tokens := range perSession {
		perSlot[key.at] += tokens
	}
	slots := make([]TokenUsageSlot, 0, len(perSlot))
	for at, tokens := range perSlot {
		if tokens > 0 {
			slots = append(slots, TokenUsageSlot{At: time.Unix(at, 0).UTC(), Tokens: tokens})
		}
	}
	sort.Slice(slots, func(left, right int) bool { return slots[left].At.Before(slots[right].At) })
	return slots
}
