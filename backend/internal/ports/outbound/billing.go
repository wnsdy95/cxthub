package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// BillingProvider is the payment provider of billing (PayPal). What it
// answers about a subscription is the only source of a subscription's state:
// a webhook only says that something changed, and the server then reads the
// subscription again here. Errors never carry the provider's credentials, a
// webhook's signature, or a subscriber's details.
type BillingProvider interface {
	CreateSubscription(context.Context, BillingSubscriptionRequest) (BillingProviderSubscription, error)
	// GetSubscription answers domain.ErrNotFound for an unknown ID.
	GetSubscription(context.Context, string) (BillingProviderSubscription, error)
	// CancelSubscription answers domain.ErrConflict when the provider holds
	// the subscription in a state that cannot be cancelled (already
	// cancelled, expired, or never approved).
	CancelSubscription(ctx context.Context, subscriptionID, reason string) error
	// SuspendSubscription stops the payments of an active subscription, and
	// ActivateSubscription lets those of a suspended one go on. Both answer
	// domain.ErrConflict when the provider holds the subscription in another
	// state, which includes the one asked for: what holds is read after.
	SuspendSubscription(ctx context.Context, subscriptionID, reason string) error
	ActivateSubscription(ctx context.Context, subscriptionID, reason string) error
	// ReviseQuantity asks the provider to change a subscription's quantity.
	// ApproveURL is set when the subscriber must approve the change.
	ReviseQuantity(context.Context, BillingRevision) (BillingProviderRevision, error)
	GetPlan(context.Context, string) (BillingProviderPlan, error)
	// VerifyWebhook asks the provider whether a delivery is one it signed
	// for the configured webhook.
	VerifyWebhook(context.Context, BillingWebhookDelivery) (bool, error)
	// LastPayment answers a subscription's last completed payment made
	// since a time, domain.ErrNotFound when there is none (a free first
	// month).
	LastPayment(ctx context.Context, subscriptionID string, since time.Time) (BillingProviderPayment, error)
	// RefundPayment refunds part of a payment and answers the refund's ID.
	// RequestID makes a retried refund the first one. A payment the provider
	// no longer refunds answers domain.ErrBillingRefundUnavailable.
	RefundPayment(ctx context.Context, r BillingRefundRequest) (string, error)
}

// BillingProviderPayment is a completed payment of a subscription.
type BillingProviderPayment struct {
	// ID is the provider's ID of the payment, which a refund names.
	ID       string
	Cents    int64
	Currency string
	Time     time.Time
}

// BillingRefundRequest refunds Cents of a payment.
type BillingRefundRequest struct {
	PaymentID string
	Cents     int64
	Currency  string
	Note      string
	RequestID string
}

type BillingSubscriptionRequest struct {
	PlanID string
	// Quantity is the seats or bundles bought, at least one.
	Quantity  int
	CustomID  string
	ReturnURL string
	CancelURL string
	// RequestID makes a retried creation return the first subscription.
	RequestID string
}

// BillingProviderSubscription is a subscription as the provider answers it,
// without subscriber details.
type BillingProviderSubscription struct {
	ID              string
	PlanID          string
	CustomID        string
	Status          domain.BillingStatus
	Quantity        int
	NextBillingTime *time.Time
	ApproveURL      string
	// PayerID is the PayPal account that pays (subscriber.payer_id), once
	// the subscriber approved; empty before. It is never logged.
	PayerID string
	// StatusUpdateTime is when the subscription took its status at the
	// provider (when it activated, for an active one); nil when not said.
	StatusUpdateTime *time.Time
}

type BillingRevision struct {
	SubscriptionID string
	// PlanID, when set, moves the subscription to another plan with the
	// quantity.
	PlanID    string
	Quantity  int
	ReturnURL string
	CancelURL string
}

type BillingProviderRevision struct {
	PlanID     string
	Quantity   int
	ApproveURL string
}

// BillingProviderPlan is a provider plan as the provider answers it.
type BillingProviderPlan struct {
	ID                string
	Status            string
	QuantitySupported bool
	Cycles            []BillingProviderCycle
}

// BillingProviderCycle is one billing cycle of a provider plan. Price is in
// the server's terms; a cycle the server cannot express (another currency, a
// malformed amount) makes GetPlan fail.
type BillingProviderCycle struct {
	Trial       bool
	Sequence    int
	TotalCycles int
	Unit        string // MONTH or YEAR
	Count       int
	Price       domain.BillingCyclePrice
}

// BillingWebhookDelivery is what the provider sent: its transmission headers
// and the exact bytes of the event.
type BillingWebhookDelivery struct {
	AuthAlgo         string
	CertURL          string
	TransmissionID   string
	TransmissionSig  string
	TransmissionTime string
	Body             []byte
}

// BillingPauseStore keeps the plans deletions stopped. Every change of a pause
// names the version it was read with, and answers domain.ErrBillingPauseMoved
// when another came first.
type BillingPauseStore interface {
	// AddBillingPause records a pause; domain.ErrConflict when one of the
	// subscription is open.
	AddBillingPause(ctx context.Context, pause domain.BillingPause) error
	ChangeBillingPause(ctx context.Context, pause domain.BillingPause) error
	// OpenBillingPause answers the pause of a subscription that is not done,
	// domain.ErrNotFound when there is none.
	OpenBillingPause(ctx context.Context, provider, subscriptionID string) (domain.BillingPause, error)
	// ListBillingPauses answers the pauses of a deletion, or the open ones
	// of all with "".
	ListBillingPauses(ctx context.Context, deletionID string) ([]domain.BillingPause, error)
	// PausedPlansOf answers the PayPal pauses of what is deleted now whose
	// subscriptions an account bought.
	PausedPlansOf(ctx context.Context, account string) ([]domain.BillingPause, error)
	// ClaimBillingPause gives the caller the next due pause until lease;
	// domain.ErrNotFound when none is due.
	ClaimBillingPause(ctx context.Context, now, lease time.Time) (domain.BillingPause, error)
	// WakeBillingPause makes a pause due now.
	WakeBillingPause(ctx context.Context, id string, now time.Time) error
	// ReopenBillingSubscription takes back the end a deletion put on a
	// subscription and gives it a status. False: it has another end, which
	// stays.
	ReopenBillingSubscription(ctx context.Context, pause domain.BillingPause, status domain.BillingStatus, now time.Time) (bool, error)
}

// BillingTrialAnswerStore forgets old answers, whether billing is on or not.
type BillingTrialAnswerStore interface {
	// PruneBillingTrialAnswers deletes the answers given before a time.
	PruneBillingTrialAnswers(ctx context.Context, before time.Time) error
}

// BillingStore keeps subscriptions and processed provider events, answers
// who manages a subject, and puts the storage policies entitlements decide
// on the spaces. Only the PostgreSQL store implements it; without it billing
// is unavailable.
type BillingStore interface {
	BillingPauseStore
	// SaveBillingSubscription inserts or replaces a subscription by its
	// provider ID. A stored subscription keeps its subject and its buyer:
	// saving one under another subject answers domain.ErrConflict. A second
	// active subscription of a subject answers domain.ErrSubscriptionExists.
	// A second trial of a subject, or of a tier by an account, answers
	// domain.ErrTrialUsed.
	// ActivatedAt, ShortfallDueAt and EndedAt, once set, are kept;
	// CurrentPeriodEnd is kept when the new value is nil.
	SaveBillingSubscription(context.Context, domain.BillingSubscription) (domain.BillingSubscription, error)
	GetBillingSubscription(ctx context.Context, provider, subscriptionID string) (domain.BillingSubscription, error)
	// ListBillingSubscriptions answers a subject's subscriptions, latest
	// first.
	ListBillingSubscriptions(ctx context.Context, subject domain.BillingSubject) ([]domain.BillingSubscription, error)
	// BillingSubscriptionsToRefresh lists, oldest read first, PayPal
	// subscriptions whose state may have changed without a webhook reaching
	// the server: approved, active or suspended ones last read before
	// updatedBefore, and pending ones among them created after
	// pendingSince. At most limit.
	BillingSubscriptionsToRefresh(ctx context.Context, updatedBefore, pendingSince time.Time, limit int) ([]domain.BillingSubscription, error)
	// ActiveCountedSubscriptions lists the active PayPal Basic, Pro and
	// Enterprise subscriptions, whose seats or bundles are compared with
	// their people.
	ActiveCountedSubscriptions(ctx context.Context) ([]domain.BillingSubscription, error)
	// SandboxSubscriptionsToEnd answers the PayPal subscriptions recorded
	// as made in the sandbox that would still entitle or renew at now.
	SandboxSubscriptionsToEnd(ctx context.Context, now time.Time) ([]domain.BillingSubscription, error)
	// EndSandboxSubscription ends at now a subscription recorded as made in
	// the sandbox, and answers false when it is not one or already ended.
	EndSandboxSubscription(ctx context.Context, provider, id string, now time.Time) (bool, error)
	// TouchBillingSubscription records that a subscription was read at.
	TouchBillingSubscription(ctx context.Context, provider, id string, at time.Time) error
	// RenewingSubscriptions answers the PayPal subscriptions that would renew:
	// active, suspended, or approved and not yet active.
	RenewingSubscriptions(ctx context.Context) ([]domain.BillingSubscription, error)
	// SetBillingShortfall sets or clears (nil) when a subscription's seats
	// or bundles were due to cover its people.
	SetBillingShortfall(ctx context.Context, provider, subscriptionID string, due *time.Time) error
	// ClearBillingPeriod forgets a subscription's paid period, for one the
	// server refused, so that it never entitles.
	ClearBillingPeriod(ctx context.Context, provider, subscriptionID string) error
	// RecordBillingEvent stores a provider event ID and answers false when it
	// was stored before.
	RecordBillingEvent(ctx context.Context, provider, eventID, eventType, resourceID string) (bool, error)
	BillingEventRecorded(ctx context.Context, provider, eventID string) (bool, error)
	// PruneBillingEvents deletes the events received before a time, which
	// the provider no longer delivers again, and answers how many.
	PruneBillingEvents(ctx context.Context, before time.Time) (int64, error)
	// BillingPromotionUsed says whether an account bought a PayPal
	// subscription on a launch promotion that became active, other than the
	// subscription except: the promotion is had once by each account that
	// pays.
	// BillingPromotionUsedByPayer answers whether a PayPal payer had the
	// launch promotion on a subscription other than except.
	// Both take billing's PayPal environment: billing that runs in live does
	// not count the subscriptions recorded as made in the sandbox, which
	// charged nobody.
	BillingPromotionUsedByPayer(ctx context.Context, payerID, except, environment string) (bool, error)
	BillingPromotionUsed(ctx context.Context, account, except, environment string) (bool, error)
	// BillingStartedAt answers when billing first ran on this database,
	// storing now the first time.
	BillingStartedAt(ctx context.Context, now time.Time) (time.Time, error)
	// WithinBilling runs fn in one transaction.
	WithinBilling(context.Context, func(context.Context) error) error

	// The contracts of operator grants (cxt-admin billing-contract). The
	// operator writes them; the server only reads contracts and invoices.
	//
	// SaveBillingContract inserts the contract of an annual Enterprise
	// operator grant, or replaces its reference and agreed storage. Its
	// invoices are not saved with it.
	SaveBillingContract(context.Context, domain.BillingContract) error
	// GetBillingContract answers a grant's contract with its invoices,
	// latest issued first, or domain.ErrNotFound when the grant has none.
	GetBillingContract(ctx context.Context, subscriptionID string) (domain.BillingContract, error)
	// ListBillingSubjectInvoices answers the invoices of all of a subject's
	// contracts, oldest due first.
	ListBillingSubjectInvoices(ctx context.Context, subject domain.BillingSubject) ([]domain.BillingInvoice, error)
	// AddBillingInvoice records an invoice of a contract; a second invoice
	// of the contract with the same reference answers domain.ErrConflict.
	AddBillingInvoice(context.Context, domain.BillingInvoice) error
	GetBillingInvoice(ctx context.Context, id string) (domain.BillingInvoice, error)
	// PayBillingInvoice records that an open invoice was paid at paidAt, and
	// VoidBillingInvoice that it is owed no more; one paid or voided already
	// answers domain.ErrConflict.
	PayBillingInvoice(ctx context.Context, id string, paidAt time.Time, actor string) (domain.BillingInvoice, error)
	VoidBillingInvoice(ctx context.Context, id string, at time.Time, actor string) (domain.BillingInvoice, error)
	// AppendBillingContractEvent adds to a contract's append-only history.
	AppendBillingContractEvent(context.Context, domain.BillingContractEvent) error
	// ListBillingContractEvents answers a contract's history, oldest first.
	ListBillingContractEvents(ctx context.Context, subscriptionID string) ([]domain.BillingContractEvent, error)
	// EndBillingTrial closes the trial of a subject that is marked active:
	// it ended at its end when that has passed, else at now. What it limited
	// (its repository, or its space with the repositories that have no plan of
	// their own) is left without a limit, so that the first limit after a
	// trial comes with the grace of a first limit: the caller applies the
	// policies (ApplyBillingPolicies) in the same transaction. It answers
	// false, and changes nothing, without such a trial.
	EndBillingTrial(ctx context.Context, subject domain.BillingSubject, now time.Time) (bool, error)
	// ActiveBillingTrials answers the trials marked active.
	ActiveBillingTrials(ctx context.Context) ([]domain.BillingSubscription, error)
	// RaiseBillingTrial raises a trial's seats. It never lowers them, and
	// never brings back a trial that ended meanwhile.
	RaiseBillingTrial(ctx context.Context, subscriptionID string, quantity int, now time.Time) error
	// BillingTrialTiers answers the tiers an account started a trial of,
	// whatever became of it.
	BillingTrialTiers(ctx context.Context, account string) ([]domain.BillingTier, error)
	// SaveBillingTrialAnswers keeps an account's answers, in place of its
	// earlier ones, and BillingTrialAnswers answers them,
	// domain.ErrNotFound when there are none.
	SaveBillingTrialAnswers(ctx context.Context, account string, answers domain.BillingTrialAnswers, now time.Time) error
	BillingTrialAnswers(ctx context.Context, account string) (domain.BillingTrialAnswers, error)
	// SaveMarketingConsent adds what an account says about advertising by
	// e-mail to what it said before, unless it says the same to the same
	// words. Like SaveBillingTrialAnswers it keeps nothing for a deleted
	// account; call both in the transaction of what they come with.
	SaveMarketingConsent(ctx context.Context, account string, consented bool, now time.Time) error
	// StaleOperatorGrants answers the operator grants, trials among them,
	// still marked active whose end has passed.
	StaleOperatorGrants(ctx context.Context, now time.Time) ([]domain.BillingSubscription, error)
	// BillingInvoicesPastDue answers the open invoices past their due date,
	// with their enterprise.
	BillingInvoicesPastDue(ctx context.Context, now time.Time) ([]BillingInvoiceAlert, error)
	// ClaimBillingInvoiceAlert says whether the operator should be told
	// about an invoice now: at most once a day, across processes.
	ClaimBillingInvoiceAlert(ctx context.Context, invoiceID string, now time.Time) (bool, error)

	// ApplyBillingPolicies puts on every space the storage policy of its
	// entitlement at now and answers how many spaces changed: an
	// organization of an enterprise with an entitling Enterprise
	// subscription is measured only; any other space gets its own
	// subscription's, Free without one. A space whose plan the operator
	// provisioned (team, enterprise) is left alone. Then each repository of
	// those spaces gets its own (ApplyRepositoryStoragePolicy). subject
	// limits the work to its spaces, or to one repository; nil means every
	// space. A space under a trial has a limit that only rises, and is never
	// less than its own repositories' without the trial, nor, when the trial
	// starts, than what they hold (domain.TrialStorage); one whose policy
	// something else changed meanwhile waits for the next call. With a Basic
	// that is no trial in it, it has none, and each repository has its own
	// (domain.RepositoryLikeBasic): there one repository's plan changes the
	// others' limits. A trial past its end that decides a policy here is
	// closed first (EndBillingTrial).
	ApplyBillingPolicies(ctx context.Context, subject *domain.BillingSubject, now time.Time) (int, error)
	// ApplyRepositoryStoragePolicy puts one repository's storage policy at
	// now: Basic's 10 GiB with its own Basic subscription, else Free's
	// 1 GiB, or none where its space's plan covers it, except in a trial
	// beside a Basic (domain.RepositoryLikeBasic). It is called when a
	// repository was created, moved or restored, or its visibility changed:
	// under a trial, its space's limit then makes room for what it holds.
	ApplyRepositoryStoragePolicy(ctx context.Context, repositoryID string, now time.Time) (int, error)
	// BillingManagedSubjects answers the subjects an account manages: its
	// personal space and its repositories, the organizations it owns and
	// their repositories, the enterprises it owns, and last, marked
	// Elsewhere, the repositories of other spaces it is an owner of. Each
	// subject appears once.
	BillingManagedSubjects(ctx context.Context, account string) ([]BillingSubjectInfo, error)
	// BillingFindSubject answers the space (a user's or an organization's
	// namespace), the enterprise, or the repository ("owner/slug") with a
	// slug, domain.ErrNotFound when there is none.
	BillingFindSubject(ctx context.Context, kind domain.BillingSubjectKind, slug string) (BillingSubjectInfo, error)
	// BillingDescribeSubject answers what a subject is (its kind, slug and
	// name), domain.ErrNotFound when there is none.
	BillingDescribeSubject(ctx context.Context, subject domain.BillingSubject) (BillingSubjectInfo, error)
	// BillingCanManage says whether an account manages a subject: one
	// BillingManagedSubjects answers. Every owner of a repository may pay
	// for it.
	BillingCanManage(ctx context.Context, account string, subject domain.BillingSubject) (bool, error)
	// BillingSubjectStorage answers what a subject holds against its plan:
	// a repository its own storage, a namespace its own, an enterprise its
	// organizations together.
	BillingSubjectStorage(ctx context.Context, subject domain.BillingSubject) (domain.BillingStorage, error)
	// BillingCoveredBy answers the plan that already covers a subject from
	// above at now: Pro for a repository of a space on Pro, Enterprise for
	// an organization (or its repository) of an enterprise on Enterprise,
	// domain.BillingCoveredByOperator for a repository of a space with a
	// plan the operator provisioned; empty for none. It tells a trial above
	// from a plan that lasts.
	BillingCoveredBy(ctx context.Context, subject domain.BillingSubject, now time.Time) (domain.BillingCoverage, error)
	// BillingPeople answers the people with write access to a repository or
	// in a space (with the user of a personal space, or an organization's
	// owners), or across an enterprise's organizations, each counted once.
	BillingPeople(ctx context.Context, subject domain.BillingSubject) (int, error)
	// BillingEnterpriseCreatedAt answers when an enterprise was created
	// (domain.ErrNotFound for none).
	BillingEnterpriseCreatedAt(ctx context.Context, enterpriseID string) (time.Time, error)
	// BillingOperatorAlerts answers what the operator is told about, at
	// now: spaces without a paid plan whose Free repositories hold more than
	// domain.FreeSpaceAlertBytes together (counted once; a repository on
	// Basic is left out), and enterprises on Enterprise holding more than
	// domain.EnterpriseAlertBytesPerBundle for each bundle. Nothing is
	// refused for either.
	BillingOperatorAlerts(ctx context.Context, now time.Time) ([]BillingAlert, error)
	// ClaimBillingAlert records that the operator is told about a subject
	// at now, and answers false when it was told in the 24 hours before:
	// whichever process asks, a subject is told about at most once a day.
	ClaimBillingAlert(ctx context.Context, subject domain.BillingSubject, now time.Time) (bool, error)

	// BillingCoveredPlans answers the organizations' own subscriptions that
	// entitle at now while the Enterprise plan of their enterprise covers
	// them. scope limits it to a space or to an enterprise's spaces; nil
	// means every space.
	BillingCoveredPlans(ctx context.Context, scope *domain.BillingSubject, now time.Time) ([]domain.BillingCoveredPlan, error)
	// EndBillingSubscription ends a subscription at the refund's EndedAt and
	// records the refund, in one transaction; a subscription already ended
	// changes nothing and answers false.
	EndBillingSubscription(ctx context.Context, refund domain.BillingCoverageRefund) (bool, error)
	// PendingCoverageRefunds claims and answers at most limit refunds still
	// to settle, none another process claimed in the last five minutes,
	// oldest first.
	PendingCoverageRefunds(ctx context.Context, limit int) ([]domain.BillingCoverageRefund, error)
	// SaveCoverageRefund records how a refund was settled.
	SaveCoverageRefund(ctx context.Context, refund domain.BillingCoverageRefund) error
	// LatestCoverageRefund answers a subject's latest refund,
	// domain.ErrNotFound when there is none.
	LatestCoverageRefund(ctx context.Context, subject domain.BillingSubject) (domain.BillingCoverageRefund, error)
}

// BillingSubjectInfo is a subject with what names it on the billing page.
type BillingSubjectInfo struct {
	Subject domain.BillingSubject `json:"subject"`
	// Kind is user, organization, enterprise or repository.
	Kind string `json:"kind"`
	// Slug is the address: a space's or an enterprise's slug, or
	// "owner/slug" for a repository.
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Parent is the namespace a repository belongs to.
	Parent *domain.BillingSubject `json:"parent,omitempty"`
	// Elsewhere marks a repository the account owns while its space is one
	// the account does not manage.
	Elsewhere bool `json:"elsewhere,omitempty"`
	// Public marks a public repository: free, with no storage limit, so it
	// buys no Basic.
	Public bool `json:"public,omitempty"`
}

// BillingAlert is a space or an enterprise past the operator's alert size.
type BillingAlert struct {
	Subject domain.BillingSubject
	// Slug names an organization or an enterprise; it is empty for a
	// personal space, whose slug is its user's name and is not logged.
	Slug         string
	CurrentBytes int64
	AlertBytes   int64
	// Repositories is how many Free repositories of a space hold
	// CurrentBytes together (0 for an enterprise).
	Repositories int
	// Contract says that the enterprise is on a contract: its storage is
	// to be reviewed with it, rather than a contract offered.
	Contract bool
}

// BillingInvoiceAlert is an open invoice past its due date, for the
// operator.
type BillingInvoiceAlert struct {
	Invoice domain.BillingInvoice
	Subject domain.BillingSubject
	// Slug is the enterprise's.
	Slug string
}

// StorageWriteState answers the storage policy and bytes of the space that
// owns a repository, for refusing uploads to a space that is read-only.
// ok is false for a repository without an owning space or a storage account.
type StorageWriteState interface {
	StorageWriteState(ctx context.Context, repo domain.ContentHash) (usage domain.StorageUsage, ok bool, err error)
}
