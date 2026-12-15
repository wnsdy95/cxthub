package domain

import (
	"fmt"
	"time"
)

const GiB int64 = 1 << 30

// StoragePolicy is provisioned by the trusted billing operator, never by clients.
// An empty Plan means measurement only until commercial entitlements are activated.
type StoragePolicy struct {
	Plan          string     `json:"plan"`
	IncludedBytes int64      `json:"included_bytes"`
	PayAsYouGo    bool       `json:"pay_as_you_go"`
	MaxBytes      *int64     `json:"max_bytes"`
	GraceBytes    int64      `json:"grace_bytes"`
	GraceUntil    *time.Time `json:"grace_until"`
}

// Validate checks a policy before it is stored. free, basic, pro and
// enterprise_pool are the plans billing puts on a space
// (BillingEntitlement.StoragePolicy); team and enterprise are provisioned by
// the operator and never changed by billing.
func (p StoragePolicy) Validate() error {
	switch p.Plan {
	case "free", "team", "enterprise", string(BillingTierBasic), string(BillingTierPro), StoragePlanEnterprisePool:
	default:
		return ErrValidation
	}
	if p.IncludedBytes < 0 || p.IncludedBytes > 1<<60 || p.GraceBytes < 0 || p.GraceBytes > 1<<60 || (p.MaxBytes != nil && (*p.MaxBytes < 0 || *p.MaxBytes > 1<<60)) {
		return ErrValidation
	}
	if p.Plan == "enterprise" && (p.IncludedBytes != 50*GiB || !p.PayAsYouGo) {
		return fmt.Errorf("%w: Enterprise includes 50 GiB and meters excess storage", ErrValidation)
	}
	if p.Plan == "free" && p.PayAsYouGo {
		return ErrValidation
	}
	if terms, ok := billingStorageTerms(p.Plan); ok {
		if p.PayAsYouGo {
			return fmt.Errorf("%w: %s caps storage and meters nothing", ErrValidation, p.Plan)
		}
		if terms.StoragePerUnit {
			if p.IncludedBytes <= 0 || p.IncludedBytes%terms.StorageBytes != 0 {
				return fmt.Errorf("%w: %s includes %d bytes for each unit", ErrValidation, p.Plan, terms.StorageBytes)
			}
		} else if p.IncludedBytes != terms.StorageBytes {
			return fmt.Errorf("%w: %s includes %d bytes", ErrValidation, p.Plan, terms.StorageBytes)
		}
	}
	return nil
}

// billingStorageTerms answers the billing terms behind a storage plan that
// billing puts on a space or a repository: Pro's 10 GiB for each seat, and
// Basic's 10 GiB for a repository. enterprise_pool, which billing writes no
// more, keeps the terms it was written with: 1 TiB for each bundle.
func billingStorageTerms(plan string) (BillingPlanTerms, bool) {
	switch plan {
	case string(BillingTierPro):
		return BillingTerms(BillingTierPro)
	case string(BillingTierBasic):
		return BillingTerms(BillingTierBasic)
	case StoragePlanEnterprisePool:
		return BillingPlanTerms{Tier: BillingTierEnterprise, StorageBytes: TiB, StoragePerUnit: true, StorageLimited: true}, true
	}
	return BillingPlanTerms{}, false
}

type StorageUsage struct {
	NamespaceID string `json:"namespace_id"`
	// RepositoryID is set when the usage is a repository's own (Free and
	// Basic count by repository).
	RepositoryID     string              `json:"repository_id,omitempty"`
	Policy           StoragePolicy       `json:"policy"`
	PolicyRevision   int64               `json:"policy_revision"`
	CurrentBytes     int64               `json:"current_bytes"`
	ExcessBytes      int64               `json:"excess_bytes"`
	State            string              `json:"state"`
	MeteredSince     *time.Time          `json:"metered_since"`
	PeriodStart      time.Time           `json:"period_start"`
	PeriodEnd        time.Time           `json:"period_end"`
	OverageByteHours string              `json:"overage_byte_hours"`
	Entries          []StorageUsageEntry `json:"entries"`
	// Unmeasured is set while the storage worker has not yet measured the
	// account with what migration 0179 counts. No limit is held then, and
	// the state reads as metering.
	Unmeasured bool `json:"-"`
}
type StorageUsageEntry struct {
	Sequence   int64     `json:"sequence"`
	DeltaBytes int64     `json:"delta_bytes"`
	BytesAfter int64     `json:"bytes_after"`
	Reason     string    `json:"reason"`
	OccurredAt time.Time `json:"occurred_at"`
}

func (u *StorageUsage) ProjectState(now time.Time) {
	p := u.Policy
	if p.Plan == "" || u.Unmeasured {
		u.State = "metering"
		return
	}
	u.ExcessBytes = max(0, u.CurrentBytes-p.IncludedBytes)
	var cap *int64
	if p.PayAsYouGo {
		cap = p.MaxBytes
	} else {
		v := p.IncludedBytes
		if p.MaxBytes != nil {
			v = min(v, *p.MaxBytes)
		}
		cap = &v
	}
	switch {
	case cap != nil && u.CurrentBytes >= *cap:
		if p.GraceUntil != nil && now.Before(*p.GraceUntil) && u.CurrentBytes-*cap <= p.GraceBytes {
			u.State = "grace"
		} else {
			u.State = "read_only"
		}
	case u.ExcessBytes > 0 && p.PayAsYouGo:
		u.State = "overage"
	case p.IncludedBytes > 0 && u.CurrentBytes >= p.IncludedBytes-p.IncludedBytes/10:
		u.State = "warning"
	default:
		u.State = "active"
	}
}

// StorageMeasureError is a first measurement (after migration 0179) that
// failed: of which space or repository, and how often it has failed.
type StorageMeasureError struct {
	Kind, ID string
	Failures int
	Err      error
}

func (e *StorageMeasureError) Error() string {
	return fmt.Sprintf("first measurement of %s %s failed (%d times): %v", e.Kind, e.ID, e.Failures, e.Err)
}

func (e *StorageMeasureError) Unwrap() error { return e.Err }

// Whose storage limit holds a repository, as its settings show it.
const (
	// RepositoryStorageOwn: the repository's own limit, Free's or Basic's.
	RepositoryStorageOwn = "repository"
	// RepositoryStorageShared: its space's limit, shared by the space's
	// repositories: Pro's, or a plan the operator provisioned.
	RepositoryStorageShared = "space"
	// RepositoryStorageUnlimited: no limit (a public repository, which
	// counts nothing in its space, a repository of an organization of an
	// enterprise on Enterprise, or a server that sells no plans).
	RepositoryStorageUnlimited = "none"
)

// RepositoryStorage is what a repository's settings show of its storage:
// what counts against its limit (CurrentBytes: the repository's own count,
// or its space's when the space holds the limit or is counted as a whole),
// the limit and the plan it comes from, and what the repository itself
// holds. Plan is "" when no plan limits it; enterprise when an enterprise on
// Enterprise covers it (scope space, counted for the space, no limit).
type RepositoryStorage struct {
	Scope string `json:"scope"`
	BillingStorage
	// RepositoryBytes is what the repository holds, a document it shares
	// with another repository of its space included.
	RepositoryBytes int64 `json:"repository_bytes"`
	// SpaceVisible is set, with scope space, when the caller may read the
	// space's storage (the user of a personal space, an organization's admins
	// and owners), and CurrentBytes, LimitBytes and the grace are the space's.
	// To anyone else they are left out (0): a repository's owner does not
	// learn what the space's other repositories hold, nor its seats.
	SpaceVisible bool `json:"space_visible"`
	// CanUpgrade is set when the caller manages the plan that sets the
	// limit: the repository's (Free, Basic) or its space's Pro.
	CanUpgrade bool `json:"can_upgrade"`
	// NamespaceID is the repository's space, for the access check.
	NamespaceID string `json:"-"`
}

// HideSpace leaves out what a shared limit tells of the space: what it
// holds, its limit (its seats) and its grace.
func (s *RepositoryStorage) HideSpace() {
	s.SpaceVisible = false
	s.CurrentBytes, s.LimitBytes, s.GraceUntil, s.GraceLimitBytes = 0, 0, nil, 0
}
