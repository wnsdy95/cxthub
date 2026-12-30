package app

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// emailOutcomesKept is how long what became of an e-mail is remembered.
	emailOutcomesKept = 90 * 24 * time.Hour
	// noticeEmailsKept is how long a notice, which holds an address and a
	// name, stays after its last attempt.
	noticeEmailsKept = 30 * 24 * time.Hour
)

// queueNotice queues an e-mail about something that happened. Queued twice
// under one ID, it is sent once.
func (s *IdentityService) queueNotice(ctx context.Context, id string, message domain.EmailMessage) error {
	store, ok := s.repositories.(outbound.NoticeEmailStore)
	if !ok {
		return errors.New("this store has no queue for it")
	}
	return store.QueueNoticeEmail(ctx, domain.NoticeEmail{ID: id, Message: message, EmailDelivery: domain.EmailDelivery{State: "queued", NextAttempt: time.Now().UTC()}})
}

// NoticeEmailWorker sends the queued notices, and forgets old ones, old
// outcomes and old answers.
type NoticeEmailWorker struct {
	service  *IdentityService
	queue    outbound.NoticeEmailStore
	outcomes outbound.EmailOutcomeStore
	// answers are the ones given when starting a trial. They are forgotten
	// here because this worker also runs where billing is off.
	answers outbound.BillingTrialAnswerStore
}

// NoticeEmailWorker answers false when the store has no such queue.
func (s *IdentityService) NoticeEmailWorker() (*NoticeEmailWorker, bool) {
	queue, queues := s.repositories.(outbound.NoticeEmailStore)
	outcomes, keeps := s.repositories.(outbound.EmailOutcomeStore)
	answers, _ := s.repositories.(outbound.BillingTrialAnswerStore)
	return &NoticeEmailWorker{service: s, queue: queue, outcomes: outcomes, answers: answers}, queues && keeps
}

// Run looks at the queue every three seconds and forgets once an hour.
func (w *NoticeEmailWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if now := time.Now(); !now.Before(next) {
			next = now.Add(time.Hour)
			if err := w.Prune(ctx, now); err != nil && ctx.Err() == nil {
				log.Printf("e-mail: old outcomes, notices or trial answers are still there: %v", err)
			}
		}
		for range 10 {
			sent, err := w.Send(ctx)
			if err != nil && ctx.Err() == nil {
				log.Printf("e-mail: a notice failed: %v", err)
			}
			if err != nil || !sent {
				break
			}
		}
	}
}

func (w *NoticeEmailWorker) Prune(ctx context.Context, now time.Time) error {
	err := w.outcomes.PruneEmails(ctx, now.Add(-emailOutcomesKept), now.Add(-noticeEmailsKept))
	if w.answers != nil {
		err = errors.Join(err, w.answers.PruneBillingTrialAnswers(ctx, now.AddDate(0, -domain.BillingTrialAnswersKept, 0)))
	}
	return err
}

// Send sends at most one due notice and answers whether there was one.
func (w *NoticeEmailWorker) Send(ctx context.Context) (bool, error) {
	if w.service.invitationEmail == nil {
		return false, nil
	}
	e, err := w.queue.ClaimNoticeEmail(ctx, claimEmailDelivery)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e.State == "sending" {
		message, attempt := e.Message, e.EmailDelivery
		message.Priority = domain.EmailLow
		sendCtx, cancel := context.WithTimeout(ctx, emailSendTimeout)
		providerID, sendErr := w.service.invitationEmail.sender.Send(sendCtx, emailDeliveryKey(e.ID, attempt), message)
		cancel()
		if err := finishEmailDelivery(&e.EmailDelivery, attempt, providerID, sendErr); err != nil {
			return true, err
		}
		if err := w.queue.FinishNoticeEmail(ctx, e, attempt.Attempts); err != nil {
			return true, err
		}
	}
	if e.State == "attention" {
		log.Printf("e-mail: the notice %s was given up: %s", e.ID, e.Reason)
	}
	return true, nil
}
