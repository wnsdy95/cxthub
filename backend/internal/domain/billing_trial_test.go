package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each answer of each list is taken, and nothing else: every question needs
// one. A refusal names the field and never what was answered.
func TestBillingTrialAnswers(t *testing.T) {
	answers := func(change func(*BillingTrialAnswers)) BillingTrialAnswers {
		a := BillingTrialAnswers{Name: "Alex", JobLevel: "lead", Role: "platform", CompanySize: "s11_50", Purposes: []string{"review"}}
		if change != nil {
			change(&a)
		}
		return a
	}
	check := func(a BillingTrialAnswers) (BillingTrialAnswers, error) {
		out, err := BillingTrialStart{Subject: BillingSubject{Kind: BillingSubjectNamespace, ID: "ns_1"}, Tier: BillingTierPro, Answers: a}.Checked()
		return out.Answers, err
	}
	for _, list := range []struct {
		field string
		codes string
		set   func(*BillingTrialAnswers, string)
	}{
		{"job_level", "member senior lead manager director executive founder independent", func(a *BillingTrialAnswers, s string) { a.JobLevel = s }},
		{"role", "engineering platform data_ai security it product design business education other", func(a *BillingTrialAnswers, s string) { a.Role = s }},
		{"company_size", "s1 s2_10 s11_50 s51_200 s201_1000 s1001", func(a *BillingTrialAnswers, s string) { a.CompanySize = s }},
		{"purposes", "software design_system documents memory review onboarding audit research exploring other", func(a *BillingTrialAnswers, s string) {
			if a.Purposes = []string{s}; s == "other" {
				a.PurposeOther = "notes"
			}
		}},
	} {
		for _, code := range strings.Fields(list.codes) {
			if _, err := check(answers(func(a *BillingTrialAnswers) { list.set(a, code) })); err != nil {
				t.Errorf("%s %s: %v", list.field, code, err)
			}
		}
		for _, code := range []string{"", "Senior", "typed-by-hand", "undisclosed"} {
			_, err := check(answers(func(a *BillingTrialAnswers) { list.set(a, code) }))
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), list.field) || code != "" && strings.Contains(err.Error(), code) {
				t.Errorf("%s %q: %v", list.field, code, err)
			}
			if want := "validation: " + list.field + " is missing or not one of its answers"; list.field != "purposes" && err.Error() != want {
				t.Errorf("%s %q: %v, want %s", list.field, code, err, want)
			}
		}
	}

	hundred := strings.Repeat("\uac00", 100)
	for name, c := range map[string]struct {
		change func(*BillingTrialAnswers)
		field  string // empty: taken
	}{
		"a name of 100 characters":   {func(a *BillingTrialAnswers) { a.Name = hundred }, ""},
		"a name of 101 characters":   {func(a *BillingTrialAnswers) { a.Name = hundred + "a" }, "name"},
		"no name":                    {func(a *BillingTrialAnswers) { a.Name = "  " }, "name"},
		"a name of two lines":        {func(a *BillingTrialAnswers) { a.Name = "Alex\nBcc: x" }, "name"},
		"a name that is no text":     {func(a *BillingTrialAnswers) { a.Name = "\xff" }, "name"},
		"no purposes":                {func(a *BillingTrialAnswers) { a.Purposes = nil }, "purposes"},
		"every purpose":              {func(a *BillingTrialAnswers) { a.Purposes, a.PurposeOther = billingPurposes, "notes" }, ""},
		"a purpose twice":            {func(a *BillingTrialAnswers) { a.Purposes = []string{"review", "review"} }, "purposes"},
		"other without text":         {func(a *BillingTrialAnswers) { a.Purposes = []string{"review", "other"} }, "purpose_other is missing"},
		"other with spaces":          {func(a *BillingTrialAnswers) { a.Purposes, a.PurposeOther = []string{"other"}, "  " }, "purpose_other is missing"},
		"other with text":            {func(a *BillingTrialAnswers) { a.Purposes, a.PurposeOther = []string{"other"}, hundred }, ""},
		"other with too long a text": {func(a *BillingTrialAnswers) { a.Purposes, a.PurposeOther = []string{"other"}, hundred+"a" }, "purpose_other"},
		"text without other":         {func(a *BillingTrialAnswers) { a.PurposeOther = "notes" }, "purpose_other"},
	} {
		_, err := check(answers(c.change))
		if c.field == "" && err != nil || c.field != "" && (!errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), c.field)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := check(answers(func(a *BillingTrialAnswers) {
		a.Name, a.Purposes, a.PurposeOther = " Alex ", []string{"other"}, " notes "
	}))
	if err != nil || got.Name != "Alex" || got.PurposeOther != "notes" || !slices.Equal(got.Purposes, []string{"other"}) {
		t.Fatalf("as stored: %+v %v", got, err)
	}
}

func TestBillingTrialStartChecksTheTier(t *testing.T) {
	answers := BillingTrialAnswers{Name: "Alex", JobLevel: "lead", Role: "platform", CompanySize: "s11_50", Purposes: []string{"review"}}
	// An enterprise tries nothing.
	tried := map[BillingSubjectKind]BillingTier{BillingSubjectRepository: BillingTierBasic, BillingSubjectNamespace: BillingTierPro, BillingSubjectEnterprise: ""}
	for kind, own := range tried {
		for _, tier := range []BillingTier{BillingTierFree, BillingTierBasic, BillingTierPro, BillingTierEnterprise, "gold"} {
			_, err := BillingTrialStart{Subject: BillingSubject{Kind: kind, ID: "x"}, Tier: tier, Answers: answers}.Checked()
			if (err == nil) != (tier == own) || err != nil && !errors.Is(err, ErrValidation) {
				t.Errorf("%s tries %s: %v", kind, tier, err)
			}
		}
	}
	if _, err := (BillingTrialStart{Tier: BillingTierPro, Answers: answers}).Checked(); !errors.Is(err, ErrValidation) {
		t.Errorf("without a subject: %v", err)
	}
	start := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	for tier, days := range map[BillingTier]int{BillingTierFree: 0, BillingTierBasic: 14, BillingTierPro: 14, BillingTierEnterprise: 0} {
		if BillingTrialDays(tier) != days || !BillingTrialEnd(tier, start).Equal(start.AddDate(0, 0, days)) {
			t.Errorf("%s lasts %d days, until %s", tier, BillingTrialDays(tier), BillingTrialEnd(tier, start))
		}
	}
}
