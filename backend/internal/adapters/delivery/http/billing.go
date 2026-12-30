package http

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Billing is the billing service the routes under /api/v1/billing answer
// from. Without one every billing route answers 503 billing_unavailable and
// nothing else changes.
type Billing interface {
	Catalog() domain.BillingCatalog
	Overview(ctx context.Context, account string) (domain.BillingOverview, error)
	Checkout(ctx context.Context, account string, checkout domain.BillingCheckout) (domain.BillingRedirect, error)
	Confirm(ctx context.Context, account, subscriptionID string) (domain.BillingOverview, error)
	Cancel(ctx context.Context, account string, subject domain.BillingSubject) (domain.BillingOverview, error)
	ChangeQuantity(ctx context.Context, account string, subject domain.BillingSubject, quantity int) (domain.BillingRedirect, error)
	StartTrial(ctx context.Context, account string, start domain.BillingTrialStart) (domain.BillingOverview, error)
	HandleWebhook(ctx context.Context, delivery outbound.BillingWebhookDelivery) error
}

func (s *Server) SetBilling(b Billing) { s.billing = b }

// billingBodyLimit bounds every billing request body; a PayPal event is a few
// kilobytes.
const billingBodyLimit = 256 << 10

func (s *Server) registerBillingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/billing/plans", s.billingPlans)
	mux.HandleFunc("GET /api/v1/billing", s.requireUser(s.billingOverview))
	mux.HandleFunc("POST /api/v1/billing/checkout", s.requireUser(s.rateLimit(10, time.Minute, s.billingCheckout)))
	mux.HandleFunc("POST /api/v1/billing/confirm", s.requireUser(s.rateLimit(20, time.Minute, s.billingConfirm)))
	mux.HandleFunc("POST /api/v1/billing/cancel", s.requireUser(s.rateLimit(5, time.Minute, s.billingCancel)))
	mux.HandleFunc("POST /api/v1/billing/quantity", s.requireUser(s.rateLimit(10, time.Minute, s.billingQuantity)))
	mux.HandleFunc("POST /api/v1/billing/trial", s.requireUser(s.rateLimit(5, time.Minute, s.billingTrial)))
	mux.HandleFunc("POST /api/v1/billing/paypal/webhook", s.billingWebhook)
}

func (s *Server) billingAvailable(w http.ResponseWriter) bool {
	w.Header().Set("Cache-Control", "no-store")
	if s.billing == nil {
		s.respond(w, nil, domain.ErrBillingUnavailable)
		return false
	}
	return true
}

func (s *Server) billingPlans(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	s.respond(w, s.billing.Catalog(), nil)
}

func (s *Server) billingOverview(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.Overview(r.Context(), u.ID)
	s.respond(w, out, err)
}

// billingCheckout takes a space, a tier, an interval and a quantity (seats for
// Pro, bundles for Enterprise), never an amount: the price is the provider
// plan's.
func (s *Server) billingCheckout(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	var body domain.BillingCheckout
	if !s.decodeBilling(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.Checkout(r.Context(), u.ID, body)
	s.respond(w, out, err)
}

func (s *Server) billingConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	var body struct {
		SubscriptionID string `json:"subscription_id"`
	}
	if !s.decodeBilling(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.Confirm(r.Context(), u.ID, body.SubscriptionID)
	s.respond(w, out, err)
}

func (s *Server) billingCancel(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	var body struct {
		Subject domain.BillingSubject `json:"subject"`
	}
	if !s.decodeBilling(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.Cancel(r.Context(), u.ID, body.Subject)
	s.respond(w, out, err)
}

// billingQuantity asks to change how many seats (Pro) or ten-person bundles
// (Enterprise) a subscription holds. PayPal asks the subscriber to approve it:
// the answer carries the approval URL.
func (s *Server) billingQuantity(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	var body struct {
		Subject  domain.BillingSubject `json:"subject"`
		Quantity int                   `json:"quantity"`
	}
	if !s.decodeBilling(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.ChangeQuantity(r.Context(), u.ID, body.Subject, body.Quantity)
	s.respond(w, out, err)
}

// billingTrial starts a free trial. The answers in the body are personal data:
// no error and no log line holds one.
func (s *Server) billingTrial(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	var body domain.BillingTrialStart
	if !s.decodeBilling(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.billing.StartTrial(r.Context(), u.ID, body)
	s.respond(w, out, err)
}

func (s *Server) decodeBilling(w http.ResponseWriter, r *http.Request, v any) bool {
	_, ok := s.decodeKnownFields(w, r, billingBodyLimit, v)
	return ok
}

// billingWebhook receives PayPal's deliveries. It has no session: PayPal is
// authenticated by asking PayPal to verify the delivery's signature over its
// exact bytes. A delivery that does not verify answers 400; one the server
// could not process answers an error status, and PayPal delivers it again.
// Nothing of the delivery is logged.
func (s *Server) billingWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.billingAvailable(w) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, billingBodyLimit))
	if err != nil {
		s.writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook exceeds size limit")
		return
	}
	err = s.billing.HandleWebhook(r.Context(), outbound.BillingWebhookDelivery{
		AuthAlgo:         r.Header.Get("PAYPAL-AUTH-ALGO"),
		CertURL:          r.Header.Get("PAYPAL-CERT-URL"),
		TransmissionID:   r.Header.Get("PAYPAL-TRANSMISSION-ID"),
		TransmissionSig:  r.Header.Get("PAYPAL-TRANSMISSION-SIG"),
		TransmissionTime: r.Header.Get("PAYPAL-TRANSMISSION-TIME"),
		Body:             raw,
	})
	s.respond(w, map[string]bool{"accepted": err == nil}, err)
}

// storageWritable refuses an upload to a repository whose space is read-only
// (402 storage_limit) before any of it is read. The route's guard has
// already admitted the caller.
func (s *Server) storageWritable(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if checker, ok := s.id.(interface {
			RequireStorageWritable(context.Context, domain.ContentHash) error
		}); ok {
			if err := checker.RequireStorageWritable(r.Context(), s.repoID(r)); err != nil {
				s.respond(w, nil, err)
				return
			}
		}
		next(w, r)
	}
}
