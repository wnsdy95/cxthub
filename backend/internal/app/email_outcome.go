package app

import (
	"context"
	"fmt"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// ConfigureEmailEvents is startup-only. It lets the mail provider's webhook
// tell what became of e-mails. Without it nothing is known beyond "accepted".
func (s *IdentityService) ConfigureEmailEvents(reader outbound.EmailEventReader) error {
	if _, ok := s.repositories.(outbound.EmailOutcomeStore); !ok || reader == nil {
		return fmt.Errorf("e-mail events need a store that keeps them")
	}
	s.emailEvents = reader
	return nil
}

// HandleEmailEvent keeps what one webhook delivery says. An event about an
// e-mail this server does not know is kept too: it can come before the ID is
// stored.
func (s *IdentityService) HandleEmailEvent(ctx context.Context, delivery outbound.EmailEventDelivery) error {
	store, ok := s.repositories.(outbound.EmailOutcomeStore)
	if !ok || s.emailEvents == nil {
		return domain.ErrNotFound
	}
	outcome, found, err := s.emailEvents.ReadEmailEvent(delivery, time.Now())
	if err != nil || !found {
		return err
	}
	return store.PutEmailOutcome(ctx, outcome)
}

// invitationEmailState is how an invitation's e-mail stands for the people
// who manage it: one that was accepted and did not arrive needs attention.
func (s *IdentityService) invitationEmailState(ctx context.Context, d domain.EmailDelivery) (state, reason string, err error) {
	store, ok := s.repositories.(outbound.EmailOutcomeStore)
	if !ok || d.State != "accepted" {
		return d.State, d.Reason, nil
	}
	outcome, err := store.EmailOutcome(ctx, d.ProviderID)
	if err != nil || !outcome.NotArrived() {
		return d.State, d.Reason, err
	}
	return "attention", string(outcome), nil
}
