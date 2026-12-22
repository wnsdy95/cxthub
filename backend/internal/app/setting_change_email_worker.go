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
// recipient may still change the setting and the requester is still a
// member: otherwise the e-mail is not sent.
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
		// Who asked must still be a member, and who is told must still be
		// able to change the setting. A lookup that fails is retried later,
		// never taken as a lost role.
		member, err := worker.identity.settingChangeMember(ctx, request, request.RequesterID)
		if err != nil {
			return j, err
		}
		may, err := worker.identity.mayChangeSetting(ctx, request, j.RecipientID)
		if err != nil {
			return j, err
		}
		switch {
		case !member:
			j.State, j.Reason = "cancelled", "requester_not_member"
		case !may:
			j.State, j.Reason = "cancelled", "recipient_not_authorized"
		default:
			claimEmailDelivery(&j.EmailDelivery, now)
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
	// idempotency key is the same on every attempt for this recipient, unless
	// a quota refused them all.
	message := j.Message
	message.Priority = domain.EmailLow
	sendCtx, cancel := context.WithTimeout(ctx, emailSendTimeout)
	providerID, sendErr := worker.sender.Send(sendCtx, emailDeliveryKey("setting-change/"+j.RequestID+"/"+domain.HashToken(j.RecipientID), j.EmailDelivery), message)
	cancel()
	err = withIdentityTransactions(ctx, worker.transactions, func(ctx context.Context) error {
		current, err := worker.queue.GetSettingChangeEmail(ctx, j.RequestID, j.RecipientID)
		if err != nil {
			return err
		}
		if err := finishEmailDelivery(&current.EmailDelivery, j.EmailDelivery, providerID, sendErr); err != nil {
			return err
		}
		return worker.queue.PutSettingChangeEmail(ctx, current)
	})
	return true, err
}
