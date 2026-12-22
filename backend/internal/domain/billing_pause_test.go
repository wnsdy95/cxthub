package domain

import (
	"testing"
	"time"
)

// The rule of docs/REPOSITORY_ORGANIZATIONS.md for whose payments go on after
// a restore, row by row.
func TestBuyerReturns(t *testing.T) {
	const buyer = "usr_buyer"
	people := []DeletionPerson{{UserID: buyer, Role: "member"}}
	for _, c := range []struct {
		name    string
		kind    SpaceKind
		people  []DeletionPerson
		account *DeletionAccount
		base    bool
		back    bool // with everybody
		leftOut bool // without the buyer
	}{
		{"a viewer of the repository", SpaceRepository, people, &DeletionAccount{RepositoryRole: RoleViewer}, false, true, false},
		{"through a team", SpaceRepository, nil, &DeletionAccount{RepositoryRole: RoleMember, OrganizationRole: OrganizationMember}, false, true, false},
		{"the user whose space it is in", SpaceRepository, people, &DeletionAccount{Personal: true, RepositoryRole: RoleOwner}, false, true, true},
		{"an owner of the organization above", SpaceRepository, nil, &DeletionAccount{OrganizationRole: OrganizationOwner}, false, true, true},
		{"a member where members get a role", SpaceRepository, nil, &DeletionAccount{OrganizationRole: OrganizationMember}, true, true, true},
		{"a member where they get none", SpaceRepository, nil, &DeletionAccount{OrganizationRole: OrganizationMember}, false, false, false},
		{"a member of the organization", SpaceOrganization, people, &DeletionAccount{OrganizationRole: OrganizationMember}, false, true, false},
		{"only in one of its repositories", SpaceOrganization, people, nil, false, true, false},
		{"a member of the enterprise above", SpaceOrganization, nil, &DeletionAccount{EnterpriseRole: EnterpriseMember, InEnterprise: true}, false, true, true},
		{"a member of the enterprise", SpaceEnterprise, people, &DeletionAccount{EnterpriseRole: EnterpriseMember}, false, true, false},
		{"removed before, or no account any more", SpaceRepository, nil, nil, true, false, false},
		{"removed before from an enterprise", SpaceEnterprise, nil, nil, false, false, false},
	} {
		detail := DeletionDetail{People: c.people}
		detail.Kind = c.kind
		if got := BuyerReturns(detail, buyer, c.account, c.base, []string{"usr_other"}); got != c.back {
			t.Errorf("%s: %t with everybody", c.name, got)
		}
		if got := BuyerReturns(detail, buyer, c.account, c.base, []string{buyer}); got != c.leftOut {
			t.Errorf("%s: %t when left out", c.name, got)
		}
	}
}

func TestInTimeToRenew(t *testing.T) {
	now := time.Date(2027, 1, 14, 9, 0, 0, 0, time.UTC)
	for minutes, want := range map[int]bool{-1: false, 0: false, 59: false, 60: false, 61: true} {
		next := now.Add(time.Duration(minutes) * time.Minute)
		if got := (BillingPause{PeriodEnd: &next}).InTimeToRenew(now); got != want {
			t.Errorf("%d minutes before: %t", minutes, got)
		}
	}
	if (BillingPause{}).InTimeToRenew(now) {
		t.Error("without a date")
	}
}
