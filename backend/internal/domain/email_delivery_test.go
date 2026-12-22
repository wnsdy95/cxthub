package domain

import (
	"encoding/json"
	"testing"
	"time"
)

// Both e-mail queues are stored as JSON: the names and their order stay.
func TestStoredEmailFormat(t *testing.T) {
	first := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	message := EmailMessage{From: "a@example.test", To: []string{"b@example.test"}, Subject: "s", HTML: "h", Text: "t"}
	const stored = `"message":{"from":"a@example.test","to":["b@example.test"],"subject":"s","html":"h","text":"t"},` +
		`"state":"accepted","reason":"r","provider_id":"p","attempts":2,"first_attempt":"2026-12-06T12:00:00Z","next_attempt":"2026-12-06T12:02:00Z"}`
	const fresh = `"message":{"from":"a@example.test","to":["b@example.test"],"subject":"s","html":"h","text":"t"},` +
		`"state":"queued","attempts":0,"first_attempt":"0001-01-01T00:00:00Z","next_attempt":"2026-12-06T12:02:00Z"}`

	invitation := InvitationEmail{InvitationID: "i", Message: message}
	invitation.State, invitation.NextAttempt = "queued", first.Add(2*time.Minute)
	change := SettingChangeEmail{RequestID: "q", RecipientID: "u", Message: message}
	change.State, change.NextAttempt = "queued", first.Add(2*time.Minute)
	requireJSON(t, invitation, `{"invitation_id":"i",`+fresh)
	requireJSON(t, change, `{"request_id":"q","recipient_id":"u",`+fresh)

	invitation.State, invitation.Reason, invitation.ProviderID, invitation.Attempts, invitation.FirstAttempt = "accepted", "r", "p", 2, first
	change.State, change.Reason, change.ProviderID, change.Attempts, change.FirstAttempt = "accepted", "r", "p", 2, first
	requireJSON(t, invitation, `{"invitation_id":"i",`+stored)
	requireJSON(t, change, `{"request_id":"q","recipient_id":"u",`+stored)
}

func requireJSON(t *testing.T, value any, want string) {
	t.Helper()
	got, err := json.Marshal(value)
	if err != nil || string(got) != want {
		t.Fatalf("stored as\n%s\nwant\n%s (%v)", got, want, err)
	}
}
