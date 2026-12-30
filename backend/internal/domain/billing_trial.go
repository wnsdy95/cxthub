package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// billingTrialDays is how many days a trial of a plan lasts, of 24 hours each.
// The price list, the FAQ and the terms name them. Enterprise has no trial.
var billingTrialDays = map[BillingTier]int{BillingTierBasic: 14, BillingTierPro: 14}

// BillingTrialDays answers how many days a trial of a tier lasts, 0 for one
// without trials.
func BillingTrialDays(tier BillingTier) int { return billingTrialDays[tier] }

// BillingTrialEnd answers when a trial of a tier started at a time ends.
func BillingTrialEnd(tier BillingTier, start time.Time) time.Time {
	return start.Add(time.Duration(BillingTrialDays(tier)) * 24 * time.Hour)
}

// BillingTrialAnswersKept is how long the answers given when starting a trial
// are kept, in months.
const BillingTrialAnswersKept = 12

// The answers a person chooses from when starting a trial, one to every
// question. They are checked here and not in the database, so that a list may
// change without a migration.
const (
	BillingAnswerOther = "other"
	// billingAnswerLength bounds the name and what "other" stands for, in
	// characters.
	billingAnswerLength = 100
)

var (
	billingJobLevels    = []string{"member", "senior", "lead", "manager", "director", "executive", "founder", "independent"}
	billingRoles        = []string{"engineering", "platform", "data_ai", "security", "it", "product", "design", "business", "education", BillingAnswerOther}
	billingCompanySizes = []string{"s1", "s2_10", "s11_50", "s51_200", "s201_1000", "s1001"}
	billingPurposes     = []string{"software", "design_system", "documents", "memory", "review", "onboarding", "audit", "research", "exploring", BillingAnswerOther}
)

// BillingTrialAnswers is what a person answers to start a trial: the last
// answers of each account, kept to show the person where to begin and to
// decide what to improve. They are personal data, so nothing writes them to a
// log or an error.
type BillingTrialAnswers struct {
	Name        string `json:"name"`
	JobLevel    string `json:"job_level"`
	Role        string `json:"role"`
	CompanySize string `json:"company_size"`
	// Purposes are one or more.
	Purposes []string `json:"purposes"`
	// PurposeOther says what "other" among the purposes stands for.
	PurposeOther string `json:"purpose_other,omitempty"`
}

// BillingTrialAnswerRow is one account's answers, for the operator.
type BillingTrialAnswerRow struct {
	AccountID string `json:"account_id"`
	BillingTrialAnswers
	AnsweredAt time.Time `json:"answered_at"`
}

// checked answers the answers without the spaces around their texts, or
// refuses them. The message names the field, never what was answered.
func (a BillingTrialAnswers) checked() (BillingTrialAnswers, error) {
	a.Name, a.PurposeOther = strings.TrimSpace(a.Name), strings.TrimSpace(a.PurposeOther)
	if a.Name == "" {
		return a, fmt.Errorf("%w: name is missing", ErrValidation)
	}
	for _, text := range []struct{ field, value string }{{"name", a.Name}, {"purpose_other", a.PurposeOther}} {
		if utf8.RuneCountInString(text.value) > billingAnswerLength || !utf8.ValidString(text.value) || strings.ContainsFunc(text.value, unicode.IsControl) {
			return a, fmt.Errorf("%w: %s is one line of at most %d characters", ErrValidation, text.field, billingAnswerLength)
		}
	}
	for _, choice := range []struct {
		field, value string
		list         []string
	}{{"job_level", a.JobLevel, billingJobLevels}, {"role", a.Role, billingRoles}, {"company_size", a.CompanySize, billingCompanySizes}} {
		if !slices.Contains(choice.list, choice.value) {
			return a, fmt.Errorf("%w: %s is missing or not one of its answers", ErrValidation, choice.field)
		}
	}
	if len(a.Purposes) == 0 {
		return a, fmt.Errorf("%w: purposes is missing", ErrValidation)
	}
	for i, purpose := range a.Purposes {
		if !slices.Contains(billingPurposes, purpose) || slices.Contains(a.Purposes[:i], purpose) {
			return a, fmt.Errorf("%w: purposes holds something that is not one of its answers, or one twice", ErrValidation)
		}
	}
	other := slices.Contains(a.Purposes, BillingAnswerOther)
	switch {
	case other && a.PurposeOther == "":
		return a, fmt.Errorf("%w: purpose_other is missing", ErrValidation)
	case !other && a.PurposeOther != "":
		return a, fmt.Errorf("%w: purpose_other is only for the purpose %s", ErrValidation, BillingAnswerOther)
	}
	return a, nil
}

// BillingTrialStart is what a manager of a subject asks to try, with their
// answers.
type BillingTrialStart struct {
	Subject BillingSubject      `json:"subject"`
	Tier    BillingTier         `json:"tier"`
	Answers BillingTrialAnswers `json:"answers"`
	// Marketing is their consent to advertising by e-mail, or that they take
	// it back (MarketingConsent). Nil leaves it as it is.
	Marketing *bool `json:"marketing"`
}

// Checked answers the request with its answers as they are stored, or refuses
// a tier the subject may not try, or an answer.
func (t BillingTrialStart) Checked() (BillingTrialStart, error) {
	if !t.Subject.Valid() {
		return t, fmt.Errorf("%w: choose a space to try a plan on", ErrValidation)
	}
	if BillingTrialDays(t.Tier) == 0 || !t.Subject.Sells(t.Tier) {
		return t, fmt.Errorf("%w: a repository tries Basic, a personal space or an organization Pro", ErrValidation)
	}
	var err error
	t.Answers, err = t.Answers.checked()
	return t, err
}

// BillingTrialState is what the trial of a subject's plan is to the account
// that asks.
type BillingTrialState string

const (
	// BillingTrialOffered: the account may start one here now.
	BillingTrialOffered BillingTrialState = "offered"
	// BillingTrialRunning: the subject's plan is a trial.
	BillingTrialRunning BillingTrialState = "running"
	// BillingTrialEnded: the subject had one, and no plan since.
	BillingTrialEnded BillingTrialState = "ended"
	// BillingTrialAccountUsed: one may start here, but not by this account,
	// which had its own trial of the plan.
	BillingTrialAccountUsed BillingTrialState = "account_used"
)

// BillingSpaceTrial is BillingSpace.Trial.
type BillingSpaceTrial struct {
	State BillingTrialState `json:"state"`
	// EndsAt is when a running trial ends, or when one ended.
	EndsAt *time.Time `json:"ends_at,omitempty"`
}

// BillingTrialRow is one trial, for the operator.
type BillingTrialRow struct {
	SubscriptionID string         `json:"subscription_id"`
	Tier           BillingTier    `json:"tier"`
	Subject        BillingSubject `json:"subject"`
	// Slug is the subject's address, empty when it is gone for good.
	Slug string `json:"slug"`
	// AccountID is who started it.
	AccountID string     `json:"account_id"`
	StartedAt time.Time  `json:"started_at"`
	EndsAt    *time.Time `json:"ends_at"`
	Running   bool       `json:"running"`
	// Bought says that the subject had a subscription at PayPal that began
	// after the trial did.
	Bought bool `json:"bought"`
}

// ErrTrialUsed refuses a trial of a subject that had one or a plan before, or
// by an account that had its trial of the plan (409 trial_used).
var ErrTrialUsed = errors.New("the trial has already been used")
