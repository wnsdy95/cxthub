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
	// ReviseQuantity asks the provider to change a subscription's quantity.
	// ApproveURL is set when the subscriber must approve the change.
	ReviseQuantity(context.Context, BillingRevision) (BillingProviderRevision, error)
	GetPlan(context.Context, string) (BillingProviderPlan, error)
	// VerifyWebhook asks the provider whether a delivery is one it signed
	// for the configured webhook.
	VerifyWebhook(context.Context, BillingWebhookDelivery) (bool, error)
}

type BillingSubscriptionRequest struct {
	PlanID string
	// Quantity is 0 for a plan without a quantity (a flat plan).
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

// BillingStore keeps subscriptions and processed provider events, and puts
// the storage policy entitlements decide on the spaces. Only the PostgreSQL
// store implements it; without it billing is unavailable.
type BillingStore interface {
	// SaveBillingSubscription inserts or replaces a subscription by its
	// provider ID. A stored subscription keeps its account: saving one under
	// another account answers domain.ErrConflict. A second active
	// subscription of an account answers domain.ErrSubscriptionExists.
	// ActivatedAt, once set, is kept; CurrentPeriodEnd is kept when the new
	// value is nil.
	SaveBillingSubscription(context.Context, domain.BillingSubscription) (domain.BillingSubscription, error)
	GetBillingSubscription(ctx context.Context, provider, subscriptionID string) (domain.BillingSubscription, error)
	ListBillingSubscriptions(ctx context.Context, accountID string) ([]domain.BillingSubscription, error)
	// BillingSubscriptionsToRefresh lists, oldest read first, subscriptions
	// whose state may have changed without a webhook reaching the server:
	// approved, active or suspended ones last read before updatedBefore, and
	// pending ones among them created after pendingSince. At most limit.
	BillingSubscriptionsToRefresh(ctx context.Context, updatedBefore, pendingSince time.Time, limit int) ([]domain.BillingSubscription, error)
	// RecordBillingEvent stores a provider event ID and answers false when it
	// was stored before.
	RecordBillingEvent(ctx context.Context, provider, eventID, eventType, resourceID string) (bool, error)
	BillingEventRecorded(ctx context.Context, provider, eventID string) (bool, error)
	// PruneBillingEvents deletes the events received before a time, which
	// the provider no longer delivers again, and answers how many.
	PruneBillingEvents(ctx context.Context, before time.Time) (int64, error)
	// WithinBilling runs fn in one transaction.
	WithinBilling(context.Context, func(context.Context) error) error

	// ApplyBillingPolicies puts on every space the storage policy of the best
	// entitling subscription of the account it is billed to at now (a
	// personal space's user, an organization's creator while the creator is
	// an owner), Free when none, and answers how many spaces changed. A space whose plan the operator provisioned (team,
	// enterprise) is left alone. accountID limits the work to the spaces
	// billed to that account; empty means every space.
	ApplyBillingPolicies(ctx context.Context, accountID string, now time.Time) (int, error)
	// BillingSpaces answers the spaces billed to an account with their storage.
	BillingSpaces(ctx context.Context, accountID string) ([]domain.BillingSpace, error)
	// BillingSpacesOver answers the spaces holding more than the given bytes.
	BillingSpacesOver(ctx context.Context, bytes int64) ([]domain.BillingSpace, error)

	// BillingSeatPool answers the pool whose plan governs a space's seats:
	// the account it is billed to with that account's entitlement at now,
	// or, for an organization billed to nobody, the organization alone on
	// Free. ok is false for a space that does not exist.
	BillingSeatPool(ctx context.Context, namespaceID string, now time.Time) (pool domain.BillingSeatPool, ok bool, err error)
	// BillingSeatHolders answers the people with write access in a pool's
	// spaces, its account included, by user ID with each one's email in lower
	// case. In a transaction it first takes the pool's seat lock, so two
	// changes in one pool are counted one after the other.
	BillingSeatHolders(ctx context.Context, pool domain.BillingSeatPool) (map[string]string, error)
	// ClearBillingPeriod forgets a subscription's paid period, for one the
	// server refused, so that it never entitles.
	ClearBillingPeriod(ctx context.Context, provider, subscriptionID string) error
}

// StorageWriteState answers the storage policy and bytes of the space that
// owns a repository, for refusing uploads to a space that is read-only.
// ok is false for a repository without an owning space or a storage account.
type StorageWriteState interface {
	StorageWriteState(ctx context.Context, repo domain.ContentHash) (usage domain.StorageUsage, ok bool, err error)
}
