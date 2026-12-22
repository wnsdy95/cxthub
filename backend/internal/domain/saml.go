package domain

import "time"

// SAMLConnection has two revisions. Revision is new with every change: it is
// the editor's lock and part of the private key's encryption purpose. Evidence
// and open sign-ins are bound to EvidenceRevision, which stays the same through
// a change that touches nothing they rest on.
type SAMLConnection struct {
	EnterpriseID string `json:"enterprise_id"`
	Domain       string `json:"domain"`
	Issuer       string `json:"issuer"`
	Revision     string `json:"revision"`
	// TrustRevision is the earlier Revision evidence is still bound to; empty
	// means Revision. Whoever writes a changed connection leaves it empty, which
	// ends all evidence, unless the change is known to keep it.
	TrustRevision string               `json:"trust_revision,omitempty"`
	Certificate   string               `json:"certificate"`
	Metadata      string               `json:"-"`
	PrivateKey    string               `json:"-"`
	Rotation      *SAMLSigningRotation `json:"rotation,omitempty"`
}

// EvidenceRevision is what evidence and open sign-ins must have been made under.
func (c SAMLConnection) EvidenceRevision() string {
	if c.TrustRevision != "" {
		return c.TrustRevision
	}
	return c.Revision
}

// The alternate is the upcoming key while prepared, then the previous key
// while active. Its encryption purpose uses ID, independently of config edits.
type SAMLSigningRotation struct {
	ID          string     `json:"id"`
	State       string     `json:"state"`
	Certificate string     `json:"certificate"`
	PrivateKey  string     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	ActivatedAt *time.Time `json:"activated_at,omitempty"`
	VerifiedAt  *time.Time `json:"verified_at,omitempty"`
}

// The raw response is never persisted. A validated proof awaits a separate
// browser-bound completion, since cross-site POSTs cannot rely on a Lax cookie.
type SAMLAttempt struct {
	Hash, EnterpriseID, ConnectionRevision, UserID, SessionHash, RequestID string
	CreatedAt, ExpiresAt                                                   time.Time
	Received, Completed                                                    bool
	FinishHash, AssertionID                                                string
	Proof                                                                  FederationSession
}
