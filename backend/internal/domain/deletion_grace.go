package domain

import "time"

// DeletionGraceMonths is how many calendar months the content of a deleted
// repository, organization or enterprise is kept before it is deleted for
// good (the owner's decision of 2026-12-22).
const DeletionGraceMonths = 3

// DeletionGraceEnds is when what was deleted at deletedAt may be deleted for
// good: DeletionGraceMonths later at the same time of day in UTC, or on the
// last day of that month when it has no such day (30 November to 28 or 29
// February). PostgreSQL adds an interval of months the same way;
// time.Time.AddDate would run on into the next month.
func DeletionGraceEnds(deletedAt time.Time) time.Time {
	return deletionMonths(deletedAt, DeletionGraceMonths)
}

// DeletionYearMonths is how many calendar months after a deletion it is
// deleted for good by itself, and DeletionNoticeMonths how long before that
// its owners must have been told.
const (
	DeletionYearMonths   = 12
	DeletionNoticeMonths = 1
)

// DeletionYearEnds is when the year of a deletion nobody decided about ends,
// and DeletionLastNotice when its owners are told that it will be deleted for
// good.
func DeletionYearEnds(deletedAt time.Time) time.Time {
	return deletionMonths(deletedAt, DeletionYearMonths)
}

func DeletionLastNotice(deletedAt time.Time) time.Time {
	return deletionMonths(deletedAt, DeletionYearMonths-DeletionNoticeMonths)
}

// DeletionEnds is when a deletion nobody decided about is deleted for good: at
// the end of its year, and not before a month after each moment of the last
// notice: when it was queued, which gives the time the notice names, and when
// the provider accepted it.
func DeletionEnds(deletedAt time.Time, notice ...time.Time) time.Time {
	ends := DeletionYearEnds(deletedAt)
	for _, at := range notice {
		if month := deletionMonths(at, DeletionNoticeMonths); ends.Before(month) {
			ends = month
		}
	}
	return ends
}

// DeletionStorageWaived is the rule for what a deleted repository's content
// counts towards the storage of a space that stays: nothing during the
// grace, and in full from then on until it is restored or deleted for good.
func DeletionStorageWaived(deletedAt, now time.Time) bool {
	return now.Before(DeletionGraceEnds(deletedAt))
}

func deletionMonths(deletedAt time.Time, months int) time.Time {
	at := deletedAt.UTC()
	ends := at.AddDate(0, months, 0)
	if ends.Day() != at.Day() {
		// The month has no such day: AddDate went as many days past its end.
		ends = ends.AddDate(0, 0, -ends.Day())
	}
	return ends
}
