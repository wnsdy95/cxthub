package app

import (
	"context"
	"errors"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SettingChangeEmailWorker sends the e-mail of setting change requests, with
// the retry rules of invitation e-mail. Before each attempt it checks that the
// recipient may still change the setting: one who no longer may is not told.
type SettingChangeEmailWorker struct {
	identity     *IdentityService
	queue        outbound.SettingChangeRequestStore
	transactions outbound.IdentityTransactions
	sender       outbound.InvitationMailer
}

// SettingChangeEmailWorker sends with the server's invitation e-mail sender;
// without one it sends nothing.
func (s *IdentityService) SettingChangeEmailWorker() *SettingChangeEmailWorker {
	var sender outbound.InvitationMailer
	if s.invitationEmail != nil {
		sender = s.invitationEmail.sender
	}
	return NewSettingChangeEmailWorker(s, sender)
}

// NewSettingChangeEmailWorker sends with sender, checking authority through
// identity. A storage without the queue, or no sender, gives a worker that
// sends nothing.
func NewSettingChangeEmailWorker(identity *IdentityService, sender outbound.InvitationMailer) *SettingChangeEmailWorker {
	queue, _ := identity.repositories.(outbound.SettingChangeRequestStore)
	transactions, _ := identity.repositories.(outbound.IdentityTransactions)
	if queue == nil {
		sender = nil
	}
	return &SettingChangeEmailWorker{identity: identity, queue: queue, transactions: transactions, sender: sender}
}

func (worker *SettingChangeEmailWorker) Run(ctx context.Context) {
	if worker.sender == nil {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			for n := 0; n < 10; n++ {
				worked, err := worker.Process(ctx)
				if err != nil || !worked {
					break
				}
			}
			timer.Reset(3 * time.Second)
		}
	}
}

// mayStillChange says whether the recipient may change the requested setting now.
func (worker *SettingChangeEmailWorker) mayStillChange(ctx context.Context, request domain.SettingChangeRequest, recipient string) bool {
	if request.Kind == "organization" {
		role, ok := worker.identity.OrganizationRoleOf(ctx, request.TargetID, recipient)
		return ok && role.AtLeast(domain.SettingChangeRole(request.Setting))
	}
	return worker.identity.IsOwner(ctx, request.TargetID, recipient)
}

func (worker *SettingChangeEmailWorker) claim(ctx context.Context) (domain.SettingChangeEmail, error) {
	return identityResultWithTransactions(ctx, worker.transactions, func(ctx context.Context) (domain.SettingChangeEmail, error) {
		j, now, err := worker.queue.NextSettingChangeEmail(ctx)
		if err != nil {
			return j, err
		}
		request, err := worker.queue.GetSettingChangeRequest(ctx, j.RequestID)
		if err != nil {
			return j, err
		}
		switch {
		case !worker.mayStillChange(ctx, request, j.RecipientID):
			j.State, j.Reason = "cancelled", "recipient_not_authorized"
		case !j.FirstAttempt.IsZero() && !now.Before(j.FirstAttempt.Add(23*time.Hour)):
			j.State, j.Reason = "attention", "retry_window_expired"
		case j.Attempts >= 12:
			j.State, j.Reason = "attention", "attempts_exhausted"
		default:
			j.State, j.Reason = "sending", ""
			j.Attempts++
			if j.FirstAttempt.IsZero() {
				j.FirstAttempt = now
			}
			j.NextAttempt = now.Add(2 * time.Minute)
		}
		return j, worker.queue.PutSettingChangeEmail(ctx, j)
	})
}

// Process sends at most one due e-mail. It answers whether there was one.
func (worker *SettingChangeEmailWorker) Process(ctx context.Context) (bool, error) {
	if worker.sender == nil {
		return false, nil
	}
	j, err := worker.claim(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if j.State != "sending" {
		return true, nil
	}
	// Never hold the identity transaction across the provider request. The
	// idempotency key is the same on every attempt for this recipient.
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	providerID, sendErr := worker.sender.Send(sendCtx, "setting-change/"+j.RequestID+"/"+domain.HashToken(j.RecipientID), j.Message)
	cancel()
	err = withIdentityTransactions(ctx, worker.transactions, func(ctx context.Context) error {
		current, err := worker.queue.GetSettingChangeEmail(ctx, j.RequestID, j.RecipientID)
		if err != nil {
			return err
		}
		if current.State != "sending" || current.Attempts != j.Attempts {
			return domain.ErrConflict
		}
		current.State, current.Reason, current.ProviderID = "accepted", "", providerID
		if sendErr != nil {
			failure := &outbound.EmailDeliveryError{Reason: "transport_failed", Retryable: true}
			var classified *outbound.EmailDeliveryError
			if errors.As(sendErr, &classified) {
				failure = classified
			}
			current.State, current.Reason, current.ProviderID = "attention", failure.Reason, ""
			if failure.Retryable && j.Attempts < 12 {
				delay := min(time.Duration(1<<min(j.Attempts, 10))*30*time.Second, time.Hour)
				if failure.RetryAfter > delay {
					delay = failure.RetryAfter
				}
				current.NextAttempt = j.NextAttempt.Add(-2*time.Minute + 10*time.Second + delay)
				if current.NextAttempt.Before(j.FirstAttempt.Add(23 * time.Hour)) {
					current.State = "retrying"
				} else {
					current.Reason = "retry_window_expired"
				}
			}
		}
		return worker.queue.PutSettingChangeEmail(ctx, current)
	})
	return true, err
}
