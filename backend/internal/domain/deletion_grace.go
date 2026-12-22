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
	at := deletedAt.UTC()
	ends := at.AddDate(0, DeletionGraceMonths, 0)
	if ends.Day() != at.Day() {
		// The month has no such day: AddDate went as many days past its end.
		ends = ends.AddDate(0, 0, -ends.Day())
	}
	return ends
}
