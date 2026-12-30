package domain

import "time"

// MarketingWording is the version of the words the web asks for the consent to
// advertising by e-mail with, in both languages. Each consent is stored with
// it, so change it whenever those words change.
const MarketingWording = "2027-01"

// MarketingConsent is a person's last word on advertising by e-mail: that they
// agreed to it, or that they did not or no longer do, and since when.
type MarketingConsent struct {
	Consented bool      `json:"consented"`
	At        time.Time `json:"at"`
}

// MarketingMailRow is an account that may be sent advertising by e-mail, for
// the operator.
type MarketingMailRow struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	// Answers are the ones given when starting a trial, nil when none are kept.
	Answers *BillingTrialAnswers `json:"answers,omitempty"`
}
