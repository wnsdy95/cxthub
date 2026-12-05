package domain

import (
	"fmt"
	"time"
)

// MaxReplacedReportRetentionDays is the longest retention period a manager
// can set for the replaced reports of a repository's sessions
// (Repository.ReplacedReportRetentionDays): ten years.
const MaxReplacedReportRetentionDays = 3650

// ReplacedReportRetention is how long the server keeps a session report that
// a report dropping records replaced, with the conversation documents only it
// names, in a repository whose retention period is days. It is zero, and the
// server keeps them with no time limit, when days is zero: the default.
func ReplacedReportRetention(days int) time.Duration {
	if days <= 0 {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}

// AnchoredRecordsDropped reports whether next, replacing before, leaves out
// records before holds. A CLI that read the session's records only in part
// sends such a report (cxt 0.3.3, before it compared the server's report with
// what it read, sent one on 2026-11-28 after a tool began a session's file
// anew), and taking it as it is would delete the conversation the earlier
// report named.
//
// The server holds no list of records, only what each report names of them:
// the first and the last record of each range, by the tool's own identifier,
// and their positions among the session's own records. A session that goes
// on only adds records after the ones it had, so a report that keeps every
// record keeps every end the earlier report named where it was, or further on
// when records were found before it. next drops records when
//
//   - it holds fewer records than before;
//   - it names a record before named as an end at an earlier position: the
//     records before that one are gone; or
//   - at the position of an end before named it names another record as an
//     end, and that record of before is no end of next.
//
// Only the ends are known, so a report that drops records between them and
// adds as many elsewhere is not found by this, and a report that adds
// records before an end that no longer is one is taken for one that drops
// records. The first costs what the server did before; the second only keeps
// the earlier report and its documents, for the repository's retention
// period or with no time limit.
func AnchoredRecordsDropped(before, next AnchoredSessionBody) bool {
	if next.Records < before.Records {
		return true
	}
	type end struct {
		record  string
		ordinal int
	}
	ends := func(body AnchoredSessionBody) []end {
		var out []end
		for _, segment := range body.Segments {
			out = append(out, end{segment.First, segment.FirstOrdinal}, end{segment.Last, segment.LastOrdinal})
		}
		if part := body.Uncommitted; part != nil {
			out = append(out, end{part.First, part.FirstOrdinal}, end{part.Last, part.LastOrdinal})
		}
		return out
	}
	at, named := map[string]int{}, map[int]string{}
	for _, each := range ends(next) {
		if _, seen := at[each.record]; !seen {
			at[each.record] = each.ordinal
		}
		named[each.ordinal] = each.record
	}
	for _, each := range ends(before) {
		if ordinal, kept := at[each.record]; kept {
			if ordinal < each.ordinal {
				return true
			}
			continue
		}
		if record, ok := named[each.ordinal]; ok && record != each.record {
			return true
		}
	}
	return false
}

// AnchoredReplacedReport is a session report that a report dropping records
// replaced (AnchoredRecordsDropped), kept as it was stored so that an
// operator can recover the session from it. No reader is given it. While it
// is kept, the conversation documents it names count as in use: neither a
// replacement nor a removal of another session deletes them. It is kept with
// no time limit, unless a manager of the repository set a retention period
// (Repository.ReplacedReportRetentionDays): then the server's maintenance
// deletes it once it was replaced longer ago than that period, and then each
// of its documents that nothing else names.
type AnchoredReplacedReport struct {
	// Session is the replaced report with what the server attached to it,
	// its archive mark included.
	Session AnchoredSession `json:"session"`
	// ReplacedAt is when the report replacing it was stored, and ReplacedBy
	// that report's revision.
	ReplacedAt time.Time `json:"replaced_at"`
	ReplacedBy int64     `json:"replaced_by"`
}

// Validate checks what a kept report must hold besides the stored report
// itself, which the store checks as it checks a stored one.
func (r AnchoredReplacedReport) Validate() error {
	if r.ReplacedAt.IsZero() || r.ReplacedBy <= r.Session.Revision {
		return fmt.Errorf("%w: replaced report: a later revision replaces it at a known time", ErrValidation)
	}
	return nil
}

// AnchoredReplacedPurge says what one pass of the maintenance deleted in one
// repository: the kept reports past its retention period, and the
// conversation documents only they named. Repo is empty when no kept report
// was past the period of its repository. Left says that the repository holds more of them than one pass
// deletes.
type AnchoredReplacedPurge struct {
	Repo      ContentHash
	Reports   int
	Documents int
	Left      bool
}
