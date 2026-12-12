package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// An enterprise's retention period for session content (migration 0201): an
// owner sets a whole number of days, and the server deletes the session
// reports of the repositories of the enterprise's organizations that were
// last uploaded longer ago than that, with what only they hold, the way a
// removal from the server does. A shorter period, or one where there was
// none, deletes only after RetentionGrace; a repository under a legal hold
// keeps everything.
const (
	RetentionMinDays = 30
	RetentionMaxDays = 3650
	// RetentionGrace is the wait between saving a period that deletes more
	// than before and its first deletion.
	RetentionGrace = 7 * 24 * time.Hour
	// RetentionSystemActor removes the sessions past the period: it is the
	// remembered removal's remover, and the actor of each run in the
	// enterprise's audit log.
	RetentionSystemActor = "system"
)

var (
	// ErrRetentionConfirmationRequired refuses a save that deletes more than
	// the period in place without the owner's confirmation.
	ErrRetentionConfirmationRequired = errors.New("confirm the retention period: it deletes session content")
	// ErrLegalHold refuses to remove what a legal hold keeps.
	ErrLegalHold = errors.New("the repository is under a legal hold")
	// ErrRetentionUnavailable is a server that cannot keep a retention
	// period (the development file store).
	ErrRetentionUnavailable = errors.New("retention policies are unavailable on this server")
)

// ValidRetentionDays says whether days is a period an owner may set.
func ValidRetentionDays(days int) bool {
	return days >= RetentionMinDays && days <= RetentionMaxDays
}

// ValidateRetentionRevision checks a stored period's revision.
func ValidateRetentionRevision(revision string) error {
	return validatePrefixedHexID(revision, "rt_", 32)
}

// EnterpriseRetention is an enterprise's retention period.
type EnterpriseRetention struct {
	EnterpriseID string
	Revision     string
	// Days is the period the owner saved.
	Days int
	// PreviousDays is the period that applies until EffectiveAt, 0 for
	// none: what applied when a period that deletes more was saved.
	PreviousDays int
	// EffectiveAt is when Days starts to delete.
	EffectiveAt time.Time
	SetBy       string
	SetAt       time.Time
	NextRunAt   time.Time
	// LastRun is the end of the last run that deleted or failed something;
	// nil before the first.
	LastRunAt       *time.Time
	LastRunSessions int
	LastRunReports  int
	LastRunFailed   int
}

// DaysAt is the period that deletes at now: Days from EffectiveAt on, the
// previous period before; 0 for none.
func (p EnterpriseRetention) DaysAt(now time.Time) int {
	if p.Days == 0 || !now.Before(p.EffectiveAt) {
		return p.Days
	}
	return p.PreviousDays
}

// RetentionCutoff is the upload time before which a session is past days at
// now.
func RetentionCutoff(now time.Time, days int) time.Time {
	return now.AddDate(0, 0, -days)
}

// NextEnterpriseRetention is the period an owner saves in place of current
// (the zero value for none) at now: a period that may delete more than the
// one that applies at now (a first one, or a shorter one) takes effect after
// RetentionGrace, with the one that applies at now applying until then; any
// other takes effect at once. It says whether the save deletes more.
func NextEnterpriseRetention(current EnterpriseRetention, enterpriseID, actor string, days int, now time.Time) (EnterpriseRetention, bool) {
	next := EnterpriseRetention{EnterpriseID: enterpriseID, Revision: NewID("rt_"), Days: days, SetBy: actor, SetAt: now, NextRunAt: now,
		LastRunAt: current.LastRunAt, LastRunSessions: current.LastRunSessions, LastRunReports: current.LastRunReports, LastRunFailed: current.LastRunFailed}
	applies := current.DaysAt(now)
	if applies != 0 && days >= applies {
		next.EffectiveAt = now
		return next, false
	}
	// Within the grace of a period, one that deletes no more than it keeps
	// its first deletion: saving it again does not put it off.
	if current.Days != 0 && days >= current.Days && now.Before(current.EffectiveAt) {
		next.EffectiveAt, next.PreviousDays = current.EffectiveAt, current.PreviousDays
		return next, false
	}
	next.EffectiveAt = now.Add(RetentionGrace)
	if applies > days {
		next.PreviousDays = applies
	}
	return next, true
}

// RepositoryLegalHold is a legal hold on a repository.
type RepositoryLegalHold struct {
	RepositoryID string    `json:"repository_id"`
	EnterpriseID string    `json:"-"`
	HeldBy       string    `json:"held_by"`
	HeldAt       time.Time `json:"held_at"`
}

// RetentionRepository is a repository a retention period applies to, as the
// settings page lists it.
type RetentionRepository struct {
	ID           string               `json:"id"`
	Organization string               `json:"organization"`
	Slug         string               `json:"slug"`
	Hold         *RepositoryLegalHold `json:"hold,omitempty"`
}

// RetentionPreview counts what a period would delete at its first run:
// AsOf is that run (now for a period that takes effect at once), Cutoff the
// upload time before which a session is past it. Held repositories are left
// out and counted apart.
type RetentionPreview struct {
	Days            int       `json:"days"`
	AsOf            time.Time `json:"as_of"`
	Cutoff          time.Time `json:"cutoff"`
	Sessions        int       `json:"sessions"`
	Reports         int       `json:"replaced_reports"`
	Repositories    int       `json:"repositories"`
	HeldSessions    int       `json:"held_sessions"`
	HeldRepos       int       `json:"held_repositories"`
	DeletesMore     bool      `json:"deletes_more"`
	FirstDeletionAt time.Time `json:"first_deletion_at"`
}

// RetentionView is what an enterprise's settings page shows of its
// retention period to its owners and admins.
type RetentionView struct {
	Available    bool                  `json:"available"`
	Configured   bool                  `json:"configured"`
	Revision     string                `json:"revision,omitempty"`
	Days         int                   `json:"days,omitempty"`
	PreviousDays int                   `json:"previous_days,omitempty"`
	EffectiveAt  *time.Time            `json:"effective_at,omitempty"`
	SetAt        *time.Time            `json:"set_at,omitempty"`
	LastRunAt    *time.Time            `json:"last_run_at,omitempty"`
	LastSessions int                   `json:"last_run_sessions,omitempty"`
	LastReports  int                   `json:"last_run_replaced_reports,omitempty"`
	LastFailed   int                   `json:"last_run_failed,omitempty"`
	Repositories []RetentionRepository `json:"repositories"`
	// More says that the enterprise has more repositories than listed.
	More bool `json:"more_repositories,omitempty"`
}

// RetentionTarget is a session past an enterprise's period.
type RetentionTarget struct {
	Repo         ContentHash
	RepositoryID string
	Provider     ProviderKind
	SessionID    string
	UpdatedAt    time.Time
}

// RetentionRun is what one run deleted, for the enterprise's audit log
// (counts only).
type RetentionRun struct {
	Days         int
	Sessions     int
	Reports      int
	Repositories int
	Failed       int
	// More says that the run stopped at its limit with more past the period.
	More bool
}

// AuditTarget is the run as its audit event's target: counts, never names.
func (run RetentionRun) AuditTarget() string {
	return fmt.Sprintf("days=%d sessions=%d replaced_reports=%d repositories=%d failed=%d", run.Days, run.Sessions, run.Reports, run.Repositories, run.Failed)
}

// RetentionInput is what an owner saves.
type RetentionInput struct {
	Days     int    `json:"days"`
	Revision string `json:"revision"`
	// Confirm is required when the period deletes more than the one in
	// place: a first one, or a shorter one.
	Confirm bool `json:"confirm"`
}

// ValidateRetentionHoldActor checks the account that places a hold.
func ValidateRetentionHoldActor(actor string) error {
	if actor == "" || strings.TrimSpace(actor) != actor || len(actor) > 512 {
		return fmt.Errorf("%w: legal hold: account", ErrValidation)
	}
	return nil
}
