package domain

import (
	"sort"
	"time"
)

// Token usage. A coding tool records, for each answer of the model, how many
// tokens the model read and wrote. cxt sends them to the server per session,
// summed in 15-minute slots of UTC time, so that a profile can show how much
// work was done on each day in any time zone: every UTC offset in use is a
// multiple of 15 minutes, so a slot never lies across a local midnight.
//
// The counts are pinned to one report of the session: each slot names the
// smallest and largest ordinal of the records it counts, and a slot never
// spans two ranges of the report, so the server can tell which slots lie in
// the parts of the session that are open to others.

// AnchoredUsageRuleVersion names the rules SessionUsageSlots counts by.
const AnchoredUsageRuleVersion = 1

// AnchoredUsageSlotSeconds is the length of one slot.
const AnchoredUsageSlotSeconds = 900

// usageEarliestMs is the start of 2020 in UTC. The server keeps no slot
// before it, and no coding tool recorded an answer then, so an answer dated
// earlier has a clock that was wrong and is not counted.
const usageEarliestMs = 1577836800000

// RecordedUsage is the token usage a tool recorded for one answer of the
// model. MessageID names the answer: a tool that writes one answer as several
// records repeats the answer's usage on each of them.
type RecordedUsage struct {
	MessageID  string
	Output     int64
	Input      int64
	CacheWrite int64
	CacheRead  int64
}

// AnchoredUsageSlot is the usage of the answers whose first record lies in
// one 15-minute slot and in one range of the report. At is the start of the
// slot (RFC 3339, UTC, a multiple of 900 seconds); FirstOrdinal and
// LastOrdinal are the smallest and largest ordinal of those first records
// among the session's own records.
type AnchoredUsageSlot struct {
	At           string `json:"at"`
	FirstOrdinal int    `json:"first_ordinal"`
	LastOrdinal  int    `json:"last_ordinal"`
	Output       int64  `json:"output"`
	Input        int64  `json:"input"`
	CacheWrite   int64  `json:"cache_write"`
	CacheRead    int64  `json:"cache_read"`
	Messages     int    `json:"messages"`
}

// AnchoredSessionUsage is the token usage of one session as it is sent. It
// replaces what the server held for the session as a whole. BodyHash is the
// server's hash of the stored report the slots were counted against; the
// server takes the usage only while it still holds that report.
type AnchoredSessionUsage struct {
	RuleVersion int                 `json:"rule_version"`
	BodyHash    ContentHash         `json:"body_hash"`
	Slots       []AnchoredUsageSlot `json:"slots"`
}

// AnchoredUsageReceipt is the server's answer to a usage upload: how many
// slots it stored.
type AnchoredUsageReceipt struct {
	Stored int `json:"stored"`
}

// AnchoredSessionStored is a report as the server holds it for the account
// that uploaded it.
type AnchoredSessionStored struct {
	Revision int64               `json:"revision"`
	BodyHash ContentHash         `json:"body_hash"`
	Body     AnchoredSessionBody `json:"body"`
}

// SessionUsageSlots counts the token usage of a session's own records, given
// in ordinal order, and splits it at the ranges whose first ordinals are
// bounds (ascending, the first one 0).
//
//   - An answer is counted once, however many records repeat it: the records
//     that name the same answer are one, each count is the largest any of
//     them carries, and the answer is placed at the first of them, at its
//     time and its ordinal. A record that names no answer is not counted.
//   - An answer belongs to the 15-minute UTC slot of its first record, and to
//     the range that holds that record. One slot of the result is one slot
//     of time within one range; a slot of time that holds answers of two
//     ranges is two slots of the result.
//
// The result is ordered by time and then by first ordinal, and is never nil.
func SessionUsageSlots(own []RecordedItem, bounds []int) []AnchoredUsageSlot {
	type answer struct {
		ordinal int
		atMs    int64
		usage   RecordedUsage
	}
	var answers []*answer
	byID := map[string]*answer{}
	for ordinal, item := range own {
		recorded := item.Usage
		if recorded == nil || recorded.MessageID == "" {
			continue
		}
		counted, seen := byID[recorded.MessageID]
		if !seen {
			counted = &answer{ordinal: ordinal, atMs: item.AtMs}
			byID[recorded.MessageID] = counted
			answers = append(answers, counted)
		}
		counted.usage.Output = max(counted.usage.Output, recorded.Output)
		counted.usage.Input = max(counted.usage.Input, recorded.Input)
		counted.usage.CacheWrite = max(counted.usage.CacheWrite, recorded.CacheWrite)
		counted.usage.CacheRead = max(counted.usage.CacheRead, recorded.CacheRead)
	}
	type slotKey struct {
		at   int64
		part int
	}
	type sum struct {
		at   int64
		slot AnchoredUsageSlot
	}
	sums := map[slotKey]*sum{}
	var order []*sum
	for _, counted := range answers {
		if counted.atMs < usageEarliestMs {
			continue
		}
		at := counted.atMs / 1000 / AnchoredUsageSlotSeconds * AnchoredUsageSlotSeconds
		// The range that holds the answer's first record: the last one that
		// begins at or before it.
		part := sort.Search(len(bounds), func(i int) bool { return bounds[i] > counted.ordinal }) - 1
		key := slotKey{at, max(part, 0)}
		slot := sums[key]
		if slot == nil {
			slot = &sum{at: at, slot: AnchoredUsageSlot{At: time.Unix(at, 0).UTC().Format(time.RFC3339), FirstOrdinal: counted.ordinal, LastOrdinal: counted.ordinal}}
			sums[key] = slot
			order = append(order, slot)
		}
		slot.slot.FirstOrdinal = min(slot.slot.FirstOrdinal, counted.ordinal)
		slot.slot.LastOrdinal = max(slot.slot.LastOrdinal, counted.ordinal)
		slot.slot.Output += counted.usage.Output
		slot.slot.Input += counted.usage.Input
		slot.slot.CacheWrite += counted.usage.CacheWrite
		slot.slot.CacheRead += counted.usage.CacheRead
		slot.slot.Messages++
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].at != order[j].at {
			return order[i].at < order[j].at
		}
		return order[i].slot.FirstOrdinal < order[j].slot.FirstOrdinal
	})
	out := make([]AnchoredUsageSlot, len(order))
	for index, slot := range order {
		out[index] = slot.slot
	}
	return out
}

// UsageOutput is the output tokens of slots, summed.
func UsageOutput(slots []AnchoredUsageSlot) int64 {
	var total int64
	for _, slot := range slots {
		total += slot.Output
	}
	return total
}

// SameRanges reports whether two reports cut a session's own records into the
// same ranges: the same records at the same ordinals, the same segments and
// the same turns of the uncommitted part. Token usage counted against one
// report fits the other.
func (b AnchoredSessionBody) SameRanges(other AnchoredSessionBody) bool {
	same := func(x, y AnchoredRange) bool {
		return x.First == y.First && x.Last == y.Last && x.FirstOrdinal == y.FirstOrdinal && x.LastOrdinal == y.LastOrdinal
	}
	if b.Records != other.Records || len(b.Segments) != len(other.Segments) || (b.Uncommitted == nil) != (other.Uncommitted == nil) {
		return false
	}
	for index := range b.Segments {
		if !same(b.Segments[index].AnchoredRange, other.Segments[index].AnchoredRange) {
			return false
		}
	}
	if b.Uncommitted == nil {
		return true
	}
	if !same(b.Uncommitted.AnchoredRange, other.Uncommitted.AnchoredRange) || len(b.Uncommitted.Turns) != len(other.Uncommitted.Turns) {
		return false
	}
	for index, turn := range b.Uncommitted.Turns {
		if turn.FirstOrdinal != other.Uncommitted.Turns[index].FirstOrdinal {
			return false
		}
	}
	return true
}

// SegmentUsageState is what happened to the token usage of one session.
type SegmentUsageState string

const (
	// SegmentUsageStored: the server stored the session's usage.
	SegmentUsageStored SegmentUsageState = "stored"
	// SegmentUsageUnchanged: an automatic run had sent the same usage, for
	// the same report, before.
	SegmentUsageUnchanged SegmentUsageState = "unchanged"
	// SegmentUsageNotSent: the run stopped sending usage at this session;
	// the result says why.
	SegmentUsageNotSent SegmentUsageState = "not-sent"
	// SegmentUsageRefused: the server refused this session's usage as it is.
	// An automatic run does not send it again until the session's records
	// or its report change, and says so on each run until then.
	SegmentUsageRefused SegmentUsageState = "refused"
	// SegmentUsageNotOnServer: the server holds no report of the session
	// that is yours, so there is nothing to pin the usage to. An upload
	// finds it so when the session was removed on the server since its
	// report was sent.
	SegmentUsageNotOnServer SegmentUsageState = "not-on-server"
	// SegmentUsageOtherReport: the server holds a report of the session
	// cut from other records than this computer holds now.
	SegmentUsageOtherReport SegmentUsageState = "other-report"
	// SegmentUsageNotRead: cxt does not read this tool's token usage yet.
	SegmentUsageNotRead SegmentUsageState = "not-read"
)

// SegmentPushUsage says what a run did about token usage. Usage is sent after
// a session's report and never stops the run: when the server does not take
// it, the run says why here, sends no more usage, and goes on with the
// reports.
type SegmentPushUsage struct {
	Stored    int `json:"stored"`
	Unchanged int `json:"unchanged"`
	// Refused counts the sessions whose usage the server refused as it is,
	// in this run or, for an automatic run, an earlier one. An automatic
	// run does not send such usage again until the session or its report
	// changes.
	Refused int `json:"refused"`
	// NotSent says why the run sent no usage after a point: the server
	// does not take usage, it holds no report of a session any more, it
	// refused a session's usage, or it answered with an error.
	NotSent string `json:"not_sent,omitempty"`
}

// SegmentUsageSession is one session of a usage-only run.
type SegmentUsageSession struct {
	Provider ProviderKind      `json:"provider"`
	ID       string            `json:"id"`
	State    SegmentUsageState `json:"state"`
	// Slots and OutputTokens say what was sent: how many slots, and the
	// output tokens they add up to.
	Slots        int    `json:"slots,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// SegmentUsageResult is what a usage-only run did: it sends the token usage
// of sessions whose report the server already holds, and nothing else.
type SegmentUsageResult struct {
	Version     int `json:"version"`
	Stored      int `json:"stored"`
	Refused     int `json:"refused"`
	NotOnServer int `json:"not_on_server"`
	OtherReport int `json:"other_report"`
	NotRead     int `json:"not_read"`
	// NotSent says why the run stopped before it went through every session.
	NotSent  string                `json:"not_sent,omitempty"`
	Sessions []SegmentUsageSession `json:"sessions"`
	Unread   []UnreadSessionRecord `json:"unread"`
	// NotFound names sessions the run was asked for that the tools' records
	// on this computer do not hold.
	NotFound []SessionUploadKey `json:"not_found,omitempty"`
}
