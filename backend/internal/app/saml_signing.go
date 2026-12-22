package app

import (
	"context"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"time"
)

type SAMLSigningInput struct {
	Revision       string `json:"revision"`
	Action         string `json:"action"`
	TrustConfirmed bool   `json:"trust_confirmed"`
}

// SAMLSigningActions are the steps of a rollover, and whether what people
// verified, and the sign-ins under way, go on being valid after it. Evidence
// rests on the identity provider's certificates, never on ours, and preparing or
// cancelling does not even change the key that signs. Activation must end the
// sign-ins under way: one that began before would count as proof that the new
// key works. A step that ends evidence is the safe choice.
var SAMLSigningActions = map[string]bool{
	"prepare": true, "cancel": true,
	"activate": false, "rollback": false, "retire": false,
}

// ChangeSAMLSigning owns the rollover state machine. The browser submits an
// intention and editor revision, never a private key or a computed authority.
func (s *IdentityService) ChangeSAMLSigning(ctx context.Context, actor, id string, in SAMLSigningInput) (SAMLView, error) {
	keepsEvidence, known := SAMLSigningActions[in.Action]
	if !known || in.Revision == "" {
		return SAMLView{}, domain.ErrValidation
	}
	st, err := s.samlStore()
	if err != nil {
		return SAMLView{}, err
	}
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return SAMLView{}, err
	}
	// A new signing key replaces a credential of the same identity
	// provider (its issuer is checked below), which a lapsed enterprise may
	// still do, as it may step back from one (cancel, rollback, retire).
	if in.Action == "prepare" || in.Action == "activate" {
		if _, err := s.enterpriseCredentialRefresh(ctx, id); err != nil {
			return SAMLView{}, err
		}
	}
	observed, err := st.GetSAMLConnection(ctx, id)
	if err != nil {
		return SAMLView{}, err
	}
	if observed.Revision != in.Revision {
		return SAMLView{}, domain.ErrConflict
	}
	var nextCert, nextKey string
	if in.Action == "prepare" {
		if observed.Rotation != nil {
			return SAMLView{}, domain.ErrConflict
		}
		// Generate outside the global identity lock. Recheck authority/state below.
		nextCert, nextKey, err = s.saml.provider.Keys(ctx)
		if err != nil {
			return SAMLView{}, domain.ErrFederationUnavailable
		}
	}
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		c, err := st.GetSAMLConnection(ctx, id)
		if err != nil {
			return err
		}
		if c.Revision != in.Revision {
			return domain.ErrConflict
		}
		settings, err := s.samlSettings(c)
		if err != nil {
			return err
		}
		activeKey := settings.PrivateKey
		purpose := func(rotation string) string { return "saml-rotation:" + id + ":" + rotation }
		validate := func(cert, key string) error {
			candidate := settings
			candidate.Certificate = cert
			candidate.PrivateKey = key
			candidate.AdditionalCertificates = nil
			issuer, err := s.saml.provider.Validate(ctx, candidate)
			if err != nil || issuer != c.Issuer {
				return domain.ErrValidation
			}
			return nil
		}
		now := time.Now().UTC()
		auditTarget := id
		switch in.Action {
		case "prepare":
			if c.Rotation != nil {
				return domain.ErrConflict
			}
			if err = s.verifiedConnectionDomain(ctx, c.EnterpriseID, c.Domain); err != nil {
				return err
			}
			if err = validate(nextCert, nextKey); err != nil {
				return err
			}
			r := &domain.SAMLSigningRotation{ID: domain.NewID("sr_"), State: "prepared", Certificate: nextCert, CreatedAt: now}
			r.PrivateKey, err = s.saml.cipher.Seal(purpose(r.ID), nextKey)
			if err != nil {
				return domain.ErrFederationUnavailable
			}
			c.Rotation = r
			auditTarget = r.ID
		case "activate", "rollback":
			r := c.Rotation
			if r == nil || (in.Action == "activate" && r.State != "prepared") || (in.Action == "rollback" && r.State != "active") {
				return domain.ErrConflict
			}
			if in.Action == "activate" && !in.TrustConfirmed {
				return domain.ErrValidation
			}
			if err = s.verifiedConnectionDomain(ctx, c.EnterpriseID, c.Domain); err != nil {
				return err
			}
			alternate, err := s.saml.cipher.Open(purpose(r.ID), r.PrivateKey)
			if err != nil {
				return domain.ErrFederationUnavailable
			}
			if err = validate(r.Certificate, alternate); err != nil {
				return err
			}
			auditTarget = r.ID
			c.Certificate, r.Certificate = r.Certificate, c.Certificate
			if in.Action == "activate" {
				r.PrivateKey, err = s.saml.cipher.Seal(purpose(r.ID), activeKey)
				if err != nil {
					return domain.ErrFederationUnavailable
				}
				r.State = "active"
				r.ActivatedAt = &now
				r.VerifiedAt = nil
			} else {
				c.Rotation = nil
			}
			activeKey = alternate
		case "cancel", "retire":
			r := c.Rotation
			if r == nil || (in.Action == "cancel" && r.State != "prepared") || (in.Action == "retire" && (r.State != "active" || r.VerifiedAt == nil)) {
				return domain.ErrConflict
			}
			if in.Action == "retire" {
				if err = validate(c.Certificate, activeKey); err != nil {
					return err
				}
			}
			auditTarget = r.ID
			c.Rotation = nil
		}
		// Every action has a new editor revision, so a stale page cannot act on
		// another rotation than it shows. A completion can mark verification
		// without changing it.
		evidence := c.EvidenceRevision()
		c.TrustRevision = ""
		if keepsEvidence {
			c.TrustRevision = evidence
		}
		c.Revision = domain.NewID("sc_")
		c.PrivateKey, err = s.saml.cipher.Seal("saml:"+id+":"+c.Revision, activeKey)
		if err != nil {
			return domain.ErrFederationUnavailable
		}
		if err = st.PutSAMLConnection(ctx, c); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, id, actor, "enterprise.saml.signing."+in.Action, auditTarget)
	})
	if err != nil {
		return SAMLView{}, err
	}
	return s.GetSAMLView(ctx, actor, id, "")
}
