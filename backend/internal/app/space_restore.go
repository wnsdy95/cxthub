package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Who the audit log names when no account decided.
const (
	deletionBySystem   = "system"
	deletionByOperator = "operator"
)

// DeletionView is a deletion as those see it who may decide about it. It can
// be restored as long as State is waiting.
type DeletionView struct {
	domain.DeletionDetail
	// FinalFrom is from when it can be deleted for good, and FinalBy when
	// that happens by itself unless a legal hold keeps it.
	FinalFrom time.Time `json:"final_from"`
	FinalBy   time.Time `json:"final_by"`
	// StorageCounted says whether its content counts towards the storage of
	// its space now.
	StorageCounted bool `json:"storage_counted"`
	// CanDeleteForGood says whether the caller is an owner: only owners may
	// delete it for good. Whether it is time is FinalFrom and Holds.
	CanDeleteForGood bool `json:"can_delete_for_good"`
	// AccessRefused is a repository of an enterprise whose access policy or
	// IP allowlist refuses the caller's credential: People is left out, and
	// restoring and deleting for good are refused.
	AccessRefused bool `json:"access_refused"`
	// CanReleaseHolds is a legal hold the caller may release.
	CanReleaseHolds bool `json:"can_release_holds"`
	// EmailRefused is an e-mail about this deletion that the caller's own
	// address refused: they should correct it to be told.
	EmailRefused bool `json:"email_refused"`
}

// DeletionRestored is what a restore did not bring back: how many rows of
// which table.
type DeletionRestored struct {
	Kind      domain.SpaceKind `json:"kind"`
	SubjectID string           `json:"subject_id"`
	LeftOut   map[string]int64 `json:"left_out"`
}

func (s *IdentityService) deletionStore() (outbound.SpaceDeletionStore, error) {
	store, transactional := s.spaceDeletionStore()
	if store == nil || !transactional {
		return nil, domain.ErrNotFound
	}
	return store, nil
}

// ListDeletions answers what the caller may restore or delete for good,
// newest first.
func (s *IdentityService) ListDeletions(ctx context.Context, actor string) ([]DeletionView, error) {
	views := []DeletionView{}
	store, err := s.deletionStore()
	if err != nil || actor == "" {
		return views, nil
	}
	accounts, err := store.DeletionAccounts(ctx, "", actor)
	if err != nil {
		return nil, err
	}
	for _, account := range accounts {
		detail, err := store.ReadDeletion(ctx, account.DeletionID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !account.MayDecideDeletion(detail.Kind) || (detail.State != "waiting" && detail.State != "finalizing") {
			continue
		}
		view, err := s.deletionView(ctx, detail, actor, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		view.CanDeleteForGood = account.Owns(detail.Kind)
		if err := s.checkDeletedRepositoryAccess(ctx, detail, actor); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			view.AccessRefused, view.People = true, []domain.DeletionPerson{}
		}
		views = append(views, view)
	}
	slices.SortFunc(views, func(a, b DeletionView) int {
		if c := b.DeletedAt.Compare(a.DeletedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return views, nil
}

func (s *IdentityService) deletionView(ctx context.Context, detail domain.DeletionDetail, actor string, now time.Time) (DeletionView, error) {
	view := DeletionView{DeletionDetail: detail, FinalFrom: domain.DeletionGraceEnds(detail.DeletedAt), FinalBy: domain.DeletionYearEnds(detail.DeletedAt)}
	// A notice that went out late, after a legal hold for example, moves the
	// end: nobody has less than a month.
	notice, err := s.lastNotice(ctx, detail.ID)
	if err != nil {
		return view, err
	}
	told := now
	if notice != nil {
		told = *notice
	}
	if ends := domain.DeletionNoticeEnds(told); view.FinalBy.Before(ends) {
		view.FinalBy = ends
	}
	if view.EmailRefused, err = s.deletionMailRefused(ctx, detail.ID, actor); err != nil {
		return view, err
	}
	view.StorageCounted = detail.Kind == domain.SpaceRepository && !detail.ParentDeleted && !domain.DeletionStorageWaived(detail.DeletedAt, now)
	for _, hold := range detail.Holds {
		owns, err := s.ownsHoldingEnterprise(ctx, hold.EnterpriseID, actor)
		if err != nil {
			return view, err
		}
		if owns {
			view.CanReleaseHolds = true
			break
		}
	}
	return view, nil
}

// lastNotice is when the first last notice that arrived was accepted, or nil.
func (s *IdentityService) lastNotice(ctx context.Context, id string) (*time.Time, error) {
	store, err := s.deletionStore()
	if err != nil {
		return nil, err
	}
	mails, err := store.DeletionMails(ctx, id, domain.DeletionMailLast)
	return domain.DeletionNoticeAt(mails), err
}

// deletionMailRefused says whether the address the account has now refused
// an e-mail about the deletion.
func (s *IdentityService) deletionMailRefused(ctx context.Context, id, actor string) (bool, error) {
	store, err := s.deletionStore()
	if err != nil {
		return false, err
	}
	mails, err := store.DeletionMails(ctx, id, "")
	if err != nil {
		return false, err
	}
	mails = slices.DeleteFunc(mails, func(m domain.DeletionMail) bool { return m.RecipientID != actor || !m.Outcome.AddressRefused() })
	if len(mails) == 0 {
		return false, nil
	}
	user, err := s.repositories.GetUser(ctx, actor)
	if err != nil {
		return false, err
	}
	address, err := domain.NormalizeInvitationEmail(user.Email)
	return err == nil && slices.ContainsFunc(mails, func(m domain.DeletionMail) bool { return m.Address == address }), nil
}

// checkDeletedRepositoryAccess applies the access policy and the IP
// allowlist of a repository's enterprise to the credential in the context,
// as the routes of a repository that is there do. Organizations and
// enterprises are managed without them, deleted or not. A refusal is
// recorded, so it runs outside the identity transaction.
func (s *IdentityService) checkDeletedRepositoryAccess(ctx context.Context, detail domain.DeletionDetail, actor string) error {
	if detail.Kind != domain.SpaceRepository {
		return nil
	}
	if err := inbound.CheckRepositoryCredential(ctx, detail.SubjectID, actor); err != nil {
		return err
	}
	return s.CheckRepositoryNetwork(ctx, detail.SubjectID, actor)
}

// enterDeletion is what comes before an account decides about a deletion:
// it may, and its credential passes.
func (s *IdentityService) enterDeletion(ctx context.Context, store outbound.SpaceDeletionStore, actor, id string) error {
	detail, _, err := s.decidableDeletion(ctx, store, actor, id)
	if err != nil {
		return err
	}
	return s.checkDeletedRepositoryAccess(ctx, detail, actor)
}

// ownsHoldingEnterprise says whether an account owns an enterprise, or owned
// it when it was deleted.
func (s *IdentityService) ownsHoldingEnterprise(ctx context.Context, enterpriseID, actor string) (bool, error) {
	if role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, actor); ok {
		return role == domain.EnterpriseOwner, nil
	}
	store, err := s.deletionStore()
	if err != nil {
		return false, err
	}
	accounts, err := store.DeletionAccounts(ctx, "", actor)
	if err != nil {
		return false, err
	}
	for _, account := range accounts {
		if account.EnterpriseRole != domain.EnterpriseOwner {
			continue
		}
		detail, err := store.ReadDeletion(ctx, account.DeletionID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
		if err == nil && detail.Kind == domain.SpaceEnterprise && detail.SubjectID == enterpriseID && !detail.Bare {
			return true, nil
		}
	}
	return false, nil
}

// decidableDeletion reads a deletion the actor may decide about; to anyone
// else it does not exist.
func (s *IdentityService) decidableDeletion(ctx context.Context, store outbound.SpaceDeletionStore, actor, id string) (domain.DeletionDetail, domain.DeletionAccount, error) {
	if actor == "" {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, domain.ErrUnauthorized
	}
	if id == "" || len(id) > 100 {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, domain.ErrNotFound
	}
	accounts, err := store.DeletionAccounts(ctx, id, actor)
	if err != nil {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, err
	}
	if len(accounts) != 1 {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, domain.ErrNotFound
	}
	detail, err := store.ReadDeletion(ctx, id)
	if err != nil {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, err
	}
	if !accounts[0].MayDecideDeletion(detail.Kind) {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, domain.ErrNotFound
	}
	if detail.State != "waiting" {
		return domain.DeletionDetail{}, domain.DeletionAccount{}, domain.ErrDeletionDecided
	}
	return detail, accounts[0], nil
}

// RestoreDeletion brings back what a deletion deleted, for an account that
// could have deleted it, as long as it is not being deleted for good. names
// gives new names by ID where another took the old one, and without the
// accounts that do not come back. Nothing is charged: what had a paid plan
// comes back without one.
func (s *IdentityService) RestoreDeletion(ctx context.Context, actor, id string, names map[string]string, without []string) (DeletionRestored, error) {
	store, err := s.deletionStore()
	if err != nil {
		return DeletionRestored{}, err
	}
	if err := s.enterDeletion(ctx, store, actor, id); err != nil {
		return DeletionRestored{}, err
	}
	var out DeletionRestored
	var recount []string
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		recount = nil
		detail, _, err := s.decidableDeletion(ctx, store, actor, id)
		if err != nil {
			return err
		}
		if detail.ParentDeleted {
			return domain.ErrDeletionParent
		}
		chosen, err := deletionNames(detail, names)
		if err != nil {
			return err
		}
		if len(detail.People) > 0 && !slices.ContainsFunc(detail.People, func(p domain.DeletionPerson) bool {
			return p.Role == "owner" && !slices.Contains(without, p.UserID)
		}) && detail.Kind != domain.SpaceRepository {
			return domain.ErrDeletionNoOwner
		}
		now := time.Now().UTC()
		left, err := store.RestoreDeletion(ctx, id, chosen, without, now)
		switch {
		case errors.Is(err, domain.ErrConflict):
			return domain.ErrDeletionNameTaken
		case errors.Is(err, domain.ErrValidation):
			return domain.ErrDeletionNoOwner
		case err != nil:
			return err
		}
		out = DeletionRestored{Kind: detail.Kind, SubjectID: detail.SubjectID, LeftOut: left}
		recount, err = s.settleRestored(ctx, detail, actor, now)
		if err != nil {
			return err
		}
		// Last: the groups give and end access by what is back.
		_, enterprise, err := store.DeletionParents(ctx, id)
		if err != nil || enterprise == "" {
			return err
		}
		for _, name := range detail.Names {
			if name.Kind != domain.SpaceOrganization {
				continue
			}
			if err := s.QueueRestoredOrganizationGroups(ctx, actor, enterprise, name.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return DeletionRestored{}, err
	}
	for _, namespace := range recount {
		s.recountSpace(ctx, store, namespace, id)
	}
	return out, nil
}

// deletionNames checks the names a restore uses: those it had, unless
// another took one, and those chosen instead.
func deletionNames(detail domain.DeletionDetail, names map[string]string) (map[string]string, error) {
	chosen, known := map[string]string{}, map[string]bool{}
	for _, name := range detail.Names {
		known[name.ID] = true
		slug := strings.ToLower(strings.TrimSpace(names[name.ID]))
		if slug == "" {
			if name.Taken {
				return nil, domain.ErrDeletionNameTaken
			}
			continue
		}
		valid := domain.ValidNamespaceSlug(slug)
		if name.Kind == domain.SpaceRepository {
			valid = domain.ValidRepositorySlug(slug)
		}
		if !valid {
			return nil, fmt.Errorf("%w: invalid name for %s", domain.ErrValidation, name.ID)
		}
		chosen[name.ID] = slug
	}
	for id := range names {
		if !known[id] {
			return nil, fmt.Errorf("%w: the deletion has no such name", domain.ErrValidation)
		}
	}
	return chosen, nil
}

// settleRestored writes the audit events of a restore, sets the storage
// policies of what is back, as creating it does, and answers the spaces to
// count.
func (s *IdentityService) settleRestored(ctx context.Context, detail domain.DeletionDetail, actor string, now time.Time) ([]string, error) {
	var namespaces []string
	for _, name := range detail.Names {
		if name.Kind != domain.SpaceOrganization {
			continue
		}
		organization, err := s.organization.GetOrganization(ctx, name.ID)
		if err != nil {
			return nil, err
		}
		namespaces = append(namespaces, organization.NamespaceID)
		if err := s.putSpaceStoragePolicies(ctx, organization.NamespaceID); err != nil {
			return nil, err
		}
	}
	for _, name := range detail.Names {
		if name.Kind != domain.SpaceRepository {
			continue
		}
		if err := s.putRepositoryStoragePolicy(ctx, name.ID); err != nil {
			return nil, err
		}
		if detail.Kind == domain.SpaceRepository {
			repository, err := s.repositories.GetRepository(ctx, name.ID)
			if err != nil {
				return nil, err
			}
			if repository.OwnerNamespaceID != "" {
				namespaces = append(namespaces, repository.OwnerNamespaceID)
			}
		}
	}
	return namespaces, s.auditDeletion(ctx, detail, actor, "restored", detail.Name, now)
}

// auditDeletion records what became of a deletion: in the audit log of each
// organization it concerns, and of its enterprise.
func (s *IdentityService) auditDeletion(ctx context.Context, detail domain.DeletionDetail, actor, verb, reason string, now time.Time) error {
	store, err := s.deletionStore()
	if err != nil {
		return err
	}
	organization, enterprise, err := store.DeletionParents(ctx, detail.ID)
	if err != nil {
		return err
	}
	var organizations []string
	if organization != "" {
		organizations = append(organizations, organization)
	} else {
		for _, name := range detail.Names {
			if name.Kind == domain.SpaceOrganization {
				organizations = append(organizations, name.ID)
			}
		}
	}
	for _, organization := range organizations {
		if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, organization, actor, string(detail.Kind)+"."+verb, string(detail.Kind), detail.SubjectID, reason, now)); err != nil {
			return err
		}
	}
	if enterprise == "" {
		return nil
	}
	return s.enterpriseAudit(ctx, enterprise, actor, string(detail.Kind)+"."+verb, detail.SubjectID)
}

func (s *IdentityService) recountSpace(ctx context.Context, store outbound.SpaceDeletionStore, namespaceID, deletionID string) {
	// The request that brought it here may end; the count goes on.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := store.RecountSpaceStorage(ctx, namespaceID, deletionID); err != nil {
		log.Printf("deletions: space %s was not counted after a deletion or restore; the daily count will do it: %v", namespaceID, err)
	}
}

// DeleteForGood deletes for good what waits, for one of its owners,
// once the three months are over. confirm is its name. It cannot
// be restored from then on; the content goes in batches.
func (s *IdentityService) DeleteForGood(ctx context.Context, actor, id, confirm string) error {
	store, err := s.deletionStore()
	if err != nil {
		return err
	}
	if err := s.enterDeletion(ctx, store, actor, id); err != nil {
		return err
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		detail, account, err := s.decidableDeletion(ctx, store, actor, id)
		if err != nil {
			return err
		}
		if !account.Owns(detail.Kind) {
			return domain.ErrForbidden
		}
		if detail.ParentDeleted {
			return domain.ErrDeletionParent
		}
		now := time.Now().UTC()
		if from := domain.DeletionGraceEnds(detail.DeletedAt); now.Before(from) {
			return fmt.Errorf("%w; it can be from %s", domain.ErrDeletionTooEarly, from.Format(time.RFC3339))
		}
		if len(detail.Holds) > 0 {
			return domain.ErrDeletionHeld
		}
		if !domain.ConfirmsDeletion(confirm, detail.Name) {
			return domain.ErrConfirmationMismatch
		}
		return s.finalizeDeletion(ctx, store, detail, domain.DeletionRequested, actor, "deleted for good on request", now)
	})
}

// finalizeDeletion tells the owners, records and decides, in the identity
// transaction.
func (s *IdentityService) finalizeDeletion(ctx context.Context, store outbound.SpaceDeletionStore, detail domain.DeletionDetail, cause domain.DeletionCause, actor, reason string, now time.Time) error {
	deletion := domain.SpaceDeletion{ID: detail.ID, Kind: detail.Kind, SubjectID: detail.SubjectID, Name: detail.Name, DeletedBy: detail.DeletedBy, DeletedAt: detail.DeletedAt}
	if _, err := s.queueDeletionMail(ctx, store, deletion, domain.DeletionMailFinal, string(cause), now, time.Time{}); err != nil {
		return err
	}
	if err := s.auditDeletion(ctx, detail, actor, "deleted_for_good", reason, now); err != nil {
		return err
	}
	return store.FinalizeDeletion(ctx, detail.ID, cause, actor, now)
}

// ReleaseDeletionHolds releases the legal holds on a deletion that belong to
// an enterprise the actor owns, or owned when it was deleted.
func (s *IdentityService) ReleaseDeletionHolds(ctx context.Context, actor, id string) (int, error) {
	store, err := s.deletionStore()
	if err != nil {
		return 0, err
	}
	if err := s.enterDeletion(ctx, store, actor, id); err != nil {
		return 0, err
	}
	released := 0
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		detail, _, err := s.decidableDeletion(ctx, store, actor, id)
		if err != nil {
			return err
		}
		if len(detail.Holds) == 0 {
			return nil
		}
		released, err = s.releaseHolds(ctx, store, id, actor, actor)
		if err == nil && released == 0 {
			return domain.ErrForbidden
		}
		return err
	})
	return released, err
}

func (s *IdentityService) releaseHolds(ctx context.Context, store outbound.SpaceDeletionStore, id, owner, actor string) (int, error) {
	holds, err := store.ReleaseDeletionHolds(ctx, id, owner)
	if err != nil {
		return 0, err
	}
	for _, hold := range holds {
		if err := s.enterpriseAudit(ctx, hold.EnterpriseID, actor, "enterprise.retention.hold_released", hold.RepositoryID); err != nil {
			return 0, err
		}
	}
	return len(holds), nil
}

// OperatorDeletion is what the operator says to delete a waiting deletion
// for good before its time: its name, the date of the online meeting and the
// account ID of who asked in it.
type OperatorDeletion struct {
	ID      string
	Confirm string
	Meeting string
	AskedBy string
	// Holds releases the legal holds instead; Released is how many.
	Holds    bool
	Released int
}

// OperatorDeletionDetail reads a waiting deletion for the operator.
func (s *IdentityService) OperatorDeletionDetail(ctx context.Context, id string) (domain.DeletionDetail, error) {
	store, err := s.deletionStore()
	if err != nil {
		return domain.DeletionDetail{}, err
	}
	detail, err := store.ReadDeletion(ctx, id)
	if err != nil {
		return detail, err
	}
	if detail.State != "waiting" {
		return detail, domain.ErrDeletionDecided
	}
	return detail, nil
}

// DeleteForGoodByOperator deletes a waiting deletion for good before its
// time, or with Holds releases its legal holds instead. Who asked must be
// an owner of it. A legal hold refuses the deletion.
func (s *IdentityService) DeleteForGoodByOperator(ctx context.Context, request OperatorDeletion) (OperatorDeletion, error) {
	meeting, err := time.Parse(time.DateOnly, request.Meeting)
	if err != nil || meeting.After(time.Now().UTC().AddDate(0, 0, 1)) {
		return request, fmt.Errorf("%w: the date of the meeting is a past day, as 2026-12-31", domain.ErrValidation)
	}
	store, err := s.deletionStore()
	if err != nil {
		return request, err
	}
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		detail, err := s.OperatorDeletionDetail(ctx, request.ID)
		if err != nil {
			return err
		}
		if !domain.ConfirmsDeletion(request.Confirm, detail.Name) {
			return domain.ErrConfirmationMismatch
		}
		if _, account, err := s.decidableDeletion(ctx, store, request.AskedBy, request.ID); err != nil || !account.Owns(detail.Kind) {
			return fmt.Errorf("%w: the account that asked is not an owner of what was deleted", domain.ErrForbidden)
		}
		if detail.ParentDeleted && !request.Holds {
			return domain.ErrDeletionParent
		}
		reason := "by the operator, asked by " + request.AskedBy + " in the meeting of " + request.Meeting
		now := time.Now().UTC()
		if request.Holds {
			if len(detail.Holds) == 0 {
				return nil
			}
			if request.Released, err = s.releaseHolds(ctx, store, request.ID, "", deletionByOperator); err != nil {
				return err
			}
			return s.auditDeletion(ctx, detail, deletionByOperator, "holds_released", "legal holds released "+reason, now)
		}
		if len(detail.Holds) > 0 {
			return domain.ErrDeletionHeld
		}
		return s.finalizeDeletion(ctx, store, detail, domain.DeletionByOperator, deletionByOperator, "deleted for good "+reason, now)
	})
	return request, err
}

// queueDeletionMail puts an e-mail to each owner into the outbox and answers
// how many; cause says why it is deleted for good, and ends when it will be.
// Without a mailer it queues none. A last notice goes to the owners it is due
// for (domain.DeletionNoticeDue).
func (s *IdentityService) queueDeletionMail(ctx context.Context, store outbound.SpaceDeletionStore, d domain.SpaceDeletion, kind domain.DeletionMailKind, cause string, now, ends time.Time) (int, error) {
	if s.invitationEmail == nil {
		return 0, nil
	}
	accounts, err := store.DeletionAccounts(ctx, d.ID, "")
	if err != nil {
		return 0, err
	}
	var before []domain.DeletionMail
	if kind == domain.DeletionMailLast {
		if before, err = store.DeletionMails(ctx, d.ID, kind); err != nil {
			return 0, err
		}
	}
	var emails []domain.DeletionEmail
	for _, account := range accounts {
		if !account.Owns(d.Kind) {
			continue
		}
		user, err := s.repositories.GetUser(ctx, account.UserID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		address, err := domain.NormalizeInvitationEmail(user.Email)
		if err != nil || !domain.DeletionNoticeDue(before, account.UserID, address, now) {
			continue
		}
		emails = append(emails, domain.DeletionEmail{DeletionID: d.ID, Kind: kind, RecipientID: account.UserID, Message: s.deletionMessage(d, kind, cause, ends, address)})
	}
	return len(emails), store.QueueDeletionEmails(ctx, emails, now)
}

func (s *IdentityService) deletionMessage(d domain.SpaceDeletion, kind domain.DeletionMailKind, cause string, ends time.Time, to string) domain.EmailMessage {
	day := func(at time.Time) string { return at.UTC().Format("2 January 2006") }
	what := fmt.Sprintf("%s %s", d.Kind, d.Name)
	from, last := day(domain.DeletionGraceEnds(d.DeletedAt)), day(domain.DeletionYearEnds(d.DeletedAt))
	var subject string
	var text []string
	switch kind {
	case domain.DeletionMailDeleted:
		subject = "CXTHub: " + string(d.Kind) + " deleted"
		text = []string{
			fmt.Sprintf("The %s was deleted on %s. Nobody can reach it any more.", what, day(d.DeletedAt)),
			fmt.Sprintf("You can restore it. From %s an owner can also delete it for good. If nobody decides, that happens on %s.", from, last),
			"To have it deleted for good earlier, write to the contact address on " + s.invitationEmail.baseURL + "/legal/terms. It is done after an online meeting that confirms who is asking.",
		}
	case domain.DeletionMailReady:
		subject = "CXTHub: a deleted " + string(d.Kind) + " can be deleted for good"
		text = []string{
			fmt.Sprintf("The %s was deleted on %s. The three months are over: you can now delete it for good or restore it.", what, day(d.DeletedAt)),
			fmt.Sprintf("If nobody decides, it is deleted for good on %s.", last),
		}
		if d.Kind == domain.SpaceRepository {
			text = append(text, "From now until then its content counts towards your storage again.")
		}
	case domain.DeletionMailLast:
		subject = "CXTHub: a deleted " + string(d.Kind) + " is deleted for good soon"
		text = []string{fmt.Sprintf("The %s was deleted on %s. On %s it is deleted for good, with everything in it. Until then you can restore it.", what, day(d.DeletedAt), day(ends))}
	case domain.DeletionMailFinal:
		subject = "CXTHub: " + string(d.Kind) + " deleted for good"
		why := "an owner asked for it"
		switch domain.DeletionCause(cause) {
		case domain.DeletionByOperator:
			why = "one of you asked the operator for it in an online meeting"
		case domain.DeletionExpired:
			why = "a year has passed since it was deleted"
		case domain.DeletionWithParent:
			why = "what it belonged to is deleted for good"
		}
		text = []string{fmt.Sprintf("The %s is deleted for good now, because %s. It cannot be restored. Backups may hold it for up to 30 more days.", what, why)}
	}
	link := s.invitationEmail.baseURL + "/settings/deletions"
	if kind != domain.DeletionMailFinal {
		text = append(text, "Restore it or decide about it here: "+link)
	}
	body := "<h1>" + html.EscapeString(subject) + "</h1>"
	for _, paragraph := range text {
		body += "<p>" + html.EscapeString(paragraph) + "</p>"
	}
	return domain.EmailMessage{From: s.invitationEmail.from, To: []string{to}, Subject: subject, Text: strings.Join(text, "\n\n"), HTML: body}
}

// DeletionWorker does what the age of a deletion brings, sends its e-mails,
// and ends it when a year has passed.
type DeletionWorker struct {
	service *IdentityService
	store   outbound.SpaceDeletionStore
	mu      sync.Mutex
	told    map[string]time.Time
}

// DeletionWorker answers false when the store holds no deletions.
func (s *IdentityService) DeletionWorker() (*DeletionWorker, bool) {
	store, err := s.deletionStore()
	return &DeletionWorker{service: s, store: store, told: map[string]time.Time{}}, err == nil
}

// Run looks at the waiting deletions every ten minutes and at the outbox
// every three seconds.
func (w *DeletionWorker) Run(ctx context.Context) {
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
			next = now.Add(10 * time.Minute)
			if err := w.Process(inbound.WithCorrelation(ctx, domain.NewID("cor_")), now.UTC()); err != nil && ctx.Err() == nil {
				log.Printf("deletions: %v", err)
			}
		}
		for range 10 {
			sent, err := w.Send(ctx)
			if err != nil && ctx.Err() == nil {
				log.Printf("deletions: an e-mail failed: %v", err)
			}
			if err != nil || !sent {
				break
			}
		}
	}
}

// Process goes through the waiting deletions once. One that fails does not
// stop the others.
func (w *DeletionWorker) Process(ctx context.Context, now time.Time) error {
	var failures []error
	for after := ""; ; {
		waiting, err := w.store.ListWaitingDeletions(ctx, after, 100)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, d := range waiting {
			after = d.ID
			if err := w.age(ctx, d, now); err != nil {
				failures = append(failures, fmt.Errorf("deletion %s: %w", d.ID, err))
			}
		}
		if len(waiting) < 100 || ctx.Err() != nil {
			return errors.Join(failures...)
		}
	}
}

func (w *DeletionWorker) age(ctx context.Context, d domain.WaitingDeletion, now time.Time) error {
	if d.Kind == domain.SpaceRepository && d.Waived != domain.DeletionStorageWaived(d.DeletedAt, now) {
		namespaces, err := w.store.WaiveDeletionStorage(ctx, d.ID, !d.Waived)
		if err != nil {
			return err
		}
		for _, namespace := range namespaces {
			w.service.recountSpace(ctx, w.store, namespace, d.ID)
		}
	}
	// While a legal hold keeps it, or the space it belongs to waits itself,
	// nobody can delete it for good, and no e-mail would be true. A last
	// notice from before is not either: when that is over there is another,
	// and its month begins then.
	if d.Held || d.Above == domain.DeletionAboveWaits {
		return w.store.DropDeletionEmails(ctx, d.ID, domain.DeletionMailLast)
	}
	if now.Before(domain.DeletionGraceEnds(d.DeletedAt)) {
		return nil
	}
	if d.Above == domain.DeletionAboveGone {
		// Nobody can restore it any more.
		return w.finalize(ctx, d, domain.DeletionWithParent, "deleted for good after what it belonged to", now)
	}
	if now.Before(domain.DeletionLastNotice(d.DeletedAt)) {
		ready, err := w.store.DeletionMails(ctx, d.ID, domain.DeletionMailReady)
		if err != nil || len(ready) > 0 {
			return err
		}
		return w.service.withIdentity(ctx, func(ctx context.Context) error {
			_, err := w.service.queueDeletionMail(ctx, w.store, d.SpaceDeletion, domain.DeletionMailReady, "", now, time.Time{})
			return err
		})
	}
	return w.lastMonth(ctx, d, now)
}

// lastMonth tells the owners when a deletion will be deleted for good and
// does it then. Without a notice that was accepted a month before and, as far
// as the provider told, arrived, it waits and tells the operator; one whose owners' accounts are all gone goes
// at the end of the year.
func (w *DeletionWorker) lastMonth(ctx context.Context, d domain.WaitingDeletion, now time.Time) error {
	accounts, err := w.store.DeletionAccounts(ctx, d.ID, "")
	if err != nil {
		return err
	}
	owned := slices.ContainsFunc(accounts, func(a domain.DeletionAccount) bool { return a.Owns(d.Kind) })
	ends := domain.DeletionYearEnds(d.DeletedAt)
	if owned {
		mails, err := w.store.DeletionMails(ctx, d.ID, domain.DeletionMailLast)
		if err != nil {
			return err
		}
		notice := domain.DeletionNoticeAt(mails)
		if notice == nil {
			if !slices.ContainsFunc(mails, func(m domain.DeletionMail) bool { return m.Open }) {
				// The date they are told is never less than a month away.
				told := domain.DeletionNoticeEnds(now.Add(24 * time.Hour))
				if told.Before(ends) {
					told = ends
				}
				queued := 0
				if err := w.service.withIdentity(ctx, func(ctx context.Context) error {
					var err error
					queued, err = w.service.queueDeletionMail(ctx, w.store, d.SpaceDeletion, domain.DeletionMailLast, "", now, told)
					return err
				}); err != nil {
					return err
				}
				if queued == 0 {
					w.tell(d.ID, now, "its owners cannot be told by e-mail (no mail provider, no address, or the last notice did not arrive)")
				}
			}
			if !now.Before(ends) {
				w.tell(d.ID, now, "a year has passed, but no owner was told a month before")
			}
			return nil
		}
		if noticed := domain.DeletionNoticeEnds(*notice); ends.Before(noticed) {
			ends = noticed
		}
	}
	if now.Before(ends) {
		return nil
	}
	return w.finalize(ctx, d, domain.DeletionExpired, "deleted for good one year after the deletion", now)
}

func (w *DeletionWorker) finalize(ctx context.Context, d domain.WaitingDeletion, cause domain.DeletionCause, reason string, now time.Time) error {
	return w.service.withIdentity(ctx, func(ctx context.Context) error {
		detail, err := w.store.ReadDeletion(ctx, d.ID)
		if err != nil || detail.State != "waiting" || len(detail.Holds) > 0 || detail.ParentDeleted != (d.Above != "") {
			return err
		}
		return w.service.finalizeDeletion(ctx, w.store, detail, cause, deletionBySystem, reason, now)
	})
}

// tell logs once a day why a deletion waits.
func (w *DeletionWorker) tell(id string, now time.Time, why string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if last, ok := w.told[id]; ok && now.Sub(last) < 24*time.Hour {
		return
	}
	w.told[id] = now
	log.Printf("deletions: %s is not deleted for good by itself: %s", id, why)
}

// Send sends at most one due e-mail and answers whether there was one.
func (w *DeletionWorker) Send(ctx context.Context) (bool, error) {
	if w.service.invitationEmail == nil {
		return false, nil
	}
	e, err := w.store.ClaimDeletionEmail(ctx, claimEmailDelivery)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e.State == "sending" {
		message, attempt := e.Message, e.EmailDelivery
		message.Priority = domain.EmailLow
		if e.Kind == domain.DeletionMailLast {
			// The end of the year waits for it.
			message.Priority = domain.EmailUrgent
		}
		sendCtx, cancel := context.WithTimeout(ctx, emailSendTimeout)
		providerID, sendErr := w.service.invitationEmail.sender.Send(sendCtx, emailDeliveryKey("deletion/"+e.DeletionID+"/"+string(e.Kind)+"/"+domain.HashToken(e.RecipientID), attempt), message)
		cancel()
		if err := finishEmailDelivery(&e.EmailDelivery, attempt, providerID, sendErr); err != nil {
			return true, err
		}
		if err := w.store.FinishDeletionEmail(ctx, e, attempt.Attempts); err != nil {
			return true, err
		}
	}
	if e.State == "attention" {
		log.Printf("deletions: the %s e-mail about %s to one owner was given up: %s", e.Kind, e.DeletionID, e.Reason)
	}
	return true, nil
}
