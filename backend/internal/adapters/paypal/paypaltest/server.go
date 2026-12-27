// Package paypaltest is a PayPal REST API stand-in for tests: OAuth client
// credentials, the eight billing plans, subscriptions with their approval,
// cancellation and revision, and webhook signature verification. Tests drive
// what a subscriber does at PayPal (approve, a failed payment) through its
// methods, and build signed webhook deliveries with Event.
package paypaltest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"crypto/rand"
	"encoding/hex"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const (
	ClientID     = "test-client-id"
	ClientSecret = "test-client-secret"
	WebhookID    = "WH-TEST-0001"
	token        = "test-access-token"
)

// PlanID is the plan ID the stand-in holds for a plan key.
func PlanID(key domain.BillingPlanKey) string {
	return "P-" + strings.ReplaceAll(strings.TrimPrefix(key.EnvName(), "PAYPAL_PLAN_"), "_", "-")
}

// Plans maps every plan key to its stand-in plan ID.
func Plans() map[domain.BillingPlanKey]string {
	out := map[domain.BillingPlanKey]string{}
	for _, key := range domain.BillingPlanKeys() {
		out[key] = PlanID(key)
	}
	return out
}

type Subscription struct {
	ID              string
	PlanID          string
	CustomID        string
	Quantity        int
	Status          domain.BillingStatus
	NextBillingTime *time.Time
	// resumes is the next billing time a suspended one had, from which an
	// activation goes on.
	resumes         *time.Time
	PendingQuantity int
	PendingPlanID   string
	// Payer is the PayPal account that approved it; empty, each
	// subscription has a payer of its own.
	Payer string
	// StatusTime is when it took its status (status_update_time).
	StatusTime *time.Time
}

type Server struct {
	*httptest.Server

	mu            sync.Mutex
	subscriptions map[string]*Subscription
	next          int
	// prefix keeps subscription IDs of separate stand-ins apart, as tests
	// share a database.
	prefix string
	// Requests counts requests by "METHOD path".
	Requests map[string]int
	// Bodies keeps the last request body by "METHOD path".
	Bodies map[string][]byte
	// PlanPrices overrides the regular price a plan answers, for tests of a
	// plan whose prices differ from the server's.
	PlanPrices map[string]domain.BillingCyclePrice
	// FixedPlans answer that they take no quantity, as the fixed-price Basic
	// plans of 2026-12-02 do.
	FixedPlans map[string]bool
	// Down makes every request but the token answer 503.
	Down bool
	// IgnoreCancel makes a cancellation answer 204 and change nothing.
	IgnoreCancel bool
	// IgnoreSuspend does the same to a suspension.
	IgnoreSuspend bool
	// LoseAnswers makes requests to these paths ("cancel", "suspend" or
	// "activate") do what they ask and answer 503, as when PayPal's answer
	// is lost.
	LoseAnswers map[string]bool
	// ActivatedNextBilling, when set, is the next billing time an activation
	// gives instead of the one the subscription had.
	ActivatedNextBilling *time.Time
	// payments are the completed payments of each subscription (Pay).
	payments map[string][]Payment
	// Refunds are the refunds made, by payment ID.
	Refunds map[string][]Refund
	// refundsByRequest answers a retried refund with the first one.
	refundsByRequest map[string]Refund
	// RefuseRefunds makes a refund of these payment IDs answer that PayPal
	// no longer refunds them.
	RefuseRefunds map[string]bool
}

// Payment is a completed payment of a subscription.
type Payment struct {
	ID    string
	Cents int64
	Time  time.Time
}

// Refund is a refund of part of a payment.
type Refund struct {
	ID    string
	Cents int64
}

// Pay records a completed payment of a subscription, as PayPal does when it
// charges the subscriber, and answers its ID.
func (s *Server) Pay(subscriptionID string, cents int64, at time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := fmt.Sprintf("CAP-%s-%d", s.prefix, s.next)
	s.payments[subscriptionID] = append(s.payments[subscriptionID], Payment{ID: id, Cents: cents, Time: at.UTC().Truncate(time.Second)})
	return id
}

// RefundsOf answers the refunds made of a payment.
func (s *Server) RefundsOf(paymentID string) []Refund {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Refund(nil), s.Refunds[paymentID]...)
}

func New() *Server {
	random := make([]byte, 4)
	_, _ = rand.Read(random)
	s := &Server{subscriptions: map[string]*Subscription{}, Requests: map[string]int{}, Bodies: map[string][]byte{}, PlanPrices: map[string]domain.BillingCyclePrice{}, FixedPlans: map[string]bool{}, prefix: strings.ToUpper(hex.EncodeToString(random)),
		payments: map[string][]Payment{}, Refunds: map[string][]Refund{}, refundsByRequest: map[string]Refund{}, RefuseRefunds: map[string]bool{}, LoseAnswers: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func (s *Server) Subscription(id string) Subscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub, ok := s.subscriptions[id]; ok {
		return *sub
	}
	return Subscription{}
}

// Approve is the subscriber approving a subscription: it becomes active
// with its next billing one interval away.
func (s *Server) Approve(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := s.subscriptions[id]
	sub.Status = domain.BillingActive
	at := now.UTC().Truncate(time.Second)
	sub.StatusTime = &at
	next := nextBilling(sub.PlanID, at)
	sub.NextBillingTime = &next
}

// nextBilling is one interval of a plan after a billing time.
func nextBilling(plan string, at time.Time) time.Time {
	if strings.Contains(plan, "ANNUAL") {
		return at.AddDate(1, 0, 0)
	}
	return at.AddDate(0, 1, 0)
}

// SetNextBilling moves the next billing time of a subscription, as when time
// went by.
func (s *Server) SetNextBilling(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at = at.UTC().Truncate(time.Second)
	s.subscriptions[id].NextBillingTime = &at
}

// ApproveRevision is the subscriber approving a quantity revision.
func (s *Server) ApproveRevision(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := s.subscriptions[id]
	if sub.PendingQuantity > 0 {
		sub.Quantity, sub.PendingQuantity = sub.PendingQuantity, 0
	}
	// A plan change keeps the paid period: the new plan's price applies from
	// the next billing time.
	if sub.PendingPlanID != "" {
		sub.PlanID, sub.PendingPlanID = sub.PendingPlanID, ""
	}
}

// SetPayer makes one PayPal account the payer of a subscription, as when one
// person approves the checkouts of several spaces.
func (s *Server) SetPayer(id, payer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscriptions[id].Payer = payer
}

// SetStatus changes a subscription at PayPal without the server knowing,
// as a failed payment or an expiry does.
func (s *Server) SetStatus(id string, status domain.BillingStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscriptions[id].Status = status
	if status != domain.BillingActive {
		s.subscriptions[id].NextBillingTime = nil
	}
}

// Forget removes a subscription, as the live API does not know one made in
// the sandbox: every call about it answers 404.
func (s *Server) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subscriptions, id)
}

// Put stores a subscription as if it had been made at PayPal by someone.
func (s *Server) Put(sub Subscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copy := sub
	s.subscriptions[sub.ID] = &copy
}

// Delivery is a webhook delivery: its headers and body.
type Delivery struct {
	Headers http.Header
	Body    []byte
}

// Event builds a delivery of an event about a resource. A signed delivery
// verifies; an unsigned one carries a signature the stand-in refuses.
func Event(id, eventType, resourceID string, signed bool) Delivery {
	resource := map[string]any{"id": resourceID}
	if strings.HasPrefix(eventType, "PAYMENT.SALE.") {
		resource = map[string]any{"id": "SALE-" + resourceID, "billing_agreement_id": resourceID, "state": "completed"}
	}
	// Indented, as a reminder that the bytes are PayPal's: the server must
	// pass them on unchanged for verification.
	body, _ := json.MarshalIndent(map[string]any{"id": id, "event_type": eventType, "event_version": "1.0", "resource": resource}, "", "  ")
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("PAYPAL-AUTH-ALGO", "SHA256withRSA")
	h.Set("PAYPAL-CERT-URL", "https://api.sandbox.paypal.com/v1/notifications/certs/CERT-TEST")
	h.Set("PAYPAL-TRANSMISSION-ID", "TX-"+id)
	h.Set("PAYPAL-TRANSMISSION-TIME", time.Now().UTC().Format(time.RFC3339))
	sig := "forged"
	if signed {
		sig = signature("TX-"+id, body)
	}
	h.Set("PAYPAL-TRANSMISSION-SIG", sig)
	return Delivery{Headers: h, Body: body}
}

func signature(transmission string, body []byte) string {
	return fmt.Sprintf("signed:%s:%d", transmission, len(body))
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	key := r.Method + " " + r.URL.Path
	s.Requests[key]++
	s.Bodies[key] = raw
	down := s.Down
	s.mu.Unlock()
	if r.URL.Path == "/v1/oauth2/token" {
		id, secret, ok := r.BasicAuth()
		if !ok || id != ClientID || secret != ClientSecret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 32400})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"name": "AUTHENTICATION_FAILURE"})
		return
	}
	if down {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"name": "SERVICE_UNAVAILABLE"})
		return
	}
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v2/payments/captures/") && strings.HasSuffix(r.URL.Path, "/refund") {
		s.refund(w, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/payments/captures/"), "/refund"), r.Header.Get("PayPal-Request-Id"), raw)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "billing/subscriptions/") && strings.HasSuffix(path, "/transactions"):
		s.transactions(w, strings.TrimSuffix(strings.TrimPrefix(path, "billing/subscriptions/"), "/transactions"), r.URL.Query())
	case r.Method == http.MethodPost && path == "billing/subscriptions":
		s.create(w, raw)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "billing/subscriptions/"):
		s.get(w, strings.TrimPrefix(path, "billing/subscriptions/"))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "billing/subscriptions/") && strings.HasSuffix(path, "/cancel"):
		s.cancel(w, strings.TrimSuffix(strings.TrimPrefix(path, "billing/subscriptions/"), "/cancel"))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "billing/subscriptions/") && strings.HasSuffix(path, "/suspend"):
		s.suspend(w, strings.TrimSuffix(strings.TrimPrefix(path, "billing/subscriptions/"), "/suspend"))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "billing/subscriptions/") && strings.HasSuffix(path, "/activate"):
		s.activate(w, strings.TrimSuffix(strings.TrimPrefix(path, "billing/subscriptions/"), "/activate"))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "billing/subscriptions/") && strings.HasSuffix(path, "/revise"):
		s.revise(w, strings.TrimSuffix(strings.TrimPrefix(path, "billing/subscriptions/"), "/revise"), raw)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "billing/plans/"):
		s.plan(w, strings.TrimPrefix(path, "billing/plans/"))
	case r.Method == http.MethodPost && path == "notifications/verify-webhook-signature":
		s.verify(w, raw)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) view(sub *Subscription) map[string]any {
	out := map[string]any{"id": sub.ID, "plan_id": sub.PlanID, "custom_id": sub.CustomID, "status": string(sub.Status), "quantity": strconv.Itoa(sub.Quantity),
		// Subscriber details are part of PayPal's answer; the server must
		// drop them.
		"subscriber": map[string]any{"email_address": "buyer@example.test", "name": map[string]any{"given_name": "Test", "surname": "Buyer"}}}
	if sub.Status != domain.BillingApprovalPending {
		payer := sub.Payer
		if payer == "" {
			payer = "PAYER" + strings.ReplaceAll(sub.ID, "-", "")
		}
		out["subscriber"].(map[string]any)["payer_id"] = payer
	}
	if sub.StatusTime != nil {
		out["status_update_time"] = sub.StatusTime.Format(time.RFC3339)
	}
	info := map[string]any{"failed_payments_count": 0}
	if sub.NextBillingTime != nil {
		info["next_billing_time"] = sub.NextBillingTime.Format(time.RFC3339)
	}
	out["billing_info"] = info
	links := []map[string]any{{"rel": "self", "href": s.URL + "/v1/billing/subscriptions/" + sub.ID, "method": "GET"}}
	if sub.Status == domain.BillingApprovalPending {
		links = append(links, map[string]any{"rel": "approve", "href": "https://www.sandbox.paypal.com/webapps/billing/subscriptions?ba_token=BA-" + sub.ID, "method": "GET"})
	}
	out["links"] = links
	return out
}

func (s *Server) create(w http.ResponseWriter, raw []byte) {
	var body struct {
		PlanID   string `json:"plan_id"`
		Quantity string `json:"quantity"`
		CustomID string `json:"custom_id"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.PlanID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"name": "INVALID_REQUEST"})
		return
	}
	// Every plan supports a quantity; PayPal takes 1 when none is sent.
	q := 1
	if body.Quantity != "" {
		var err error
		if q, err = strconv.Atoi(body.Quantity); err != nil || q < 1 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"name": "UNPROCESSABLE_ENTITY"})
			return
		}
	}
	s.mu.Lock()
	s.next++
	sub := &Subscription{ID: fmt.Sprintf("I-%s%06d", s.prefix, s.next), PlanID: body.PlanID, CustomID: body.CustomID, Quantity: q, Status: domain.BillingApprovalPending}
	s.subscriptions[sub.ID] = sub
	view := s.view(sub)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) get(w http.ResponseWriter, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
		return
	}
	writeJSON(w, http.StatusOK, s.view(sub))
}

func (s *Server) cancel(w http.ResponseWriter, id string) {
	s.change(w, id, "cancel", func(sub *Subscription) bool {
		if sub.Status != domain.BillingActive && sub.Status != domain.BillingSuspended {
			return false
		}
		if !s.IgnoreCancel {
			sub.Status, sub.NextBillingTime, sub.resumes = domain.BillingCancelled, nil, nil
		}
		return true
	})
}

func (s *Server) suspend(w http.ResponseWriter, id string) {
	s.change(w, id, "suspend", func(sub *Subscription) bool {
		if sub.Status != domain.BillingActive {
			return false
		}
		if !s.IgnoreSuspend {
			sub.Status, sub.NextBillingTime, sub.resumes = domain.BillingSuspended, nil, sub.NextBillingTime
		}
		return true
	})
}

// activate gives a suspended subscription the next billing time it had, or,
// when that has passed, the next one of its plan, as PayPal's sandbox did in
// December 2026: a payment that fell due while it was suspended is skipped.
// ActivatedNextBilling overrides it.
func (s *Server) activate(w http.ResponseWriter, id string) {
	s.change(w, id, "activate", func(sub *Subscription) bool {
		if sub.Status != domain.BillingSuspended {
			return false
		}
		if sub.resumes != nil {
			next := *sub.resumes
			for now := time.Now(); !next.After(now); {
				next = nextBilling(sub.PlanID, next)
			}
			sub.resumes = &next
		}
		sub.Status, sub.NextBillingTime, sub.resumes = domain.BillingActive, sub.resumes, nil
		if s.ActivatedNextBilling != nil {
			next := s.ActivatedNextBilling.UTC().Truncate(time.Second)
			sub.NextBillingTime = &next
		}
		return true
	})
}

// change does one change of a subscription's status; do answers false when
// its status does not allow it.
func (s *Server) change(w http.ResponseWriter, id, name string, do func(*Subscription) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
		return
	}
	if !do(sub) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"name": "UNPROCESSABLE_ENTITY", "details": []map[string]any{{"issue": "SUBSCRIPTION_STATUS_INVALID"}}})
		return
	}
	if s.LoseAnswers[name] {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"name": "SERVICE_UNAVAILABLE"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) revise(w http.ResponseWriter, id string, raw []byte) {
	var body struct {
		Quantity string `json:"quantity"`
		PlanID   string `json:"plan_id"`
	}
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
		return
	}
	if sub.Status != domain.BillingActive {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"name": "UNPROCESSABLE_ENTITY"})
		return
	}
	q, err := strconv.Atoi(body.Quantity)
	if err != nil || q < 1 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"name": "UNPROCESSABLE_ENTITY"})
		return
	}
	sub.PendingQuantity, sub.PendingPlanID = q, body.PlanID
	plan := sub.PlanID
	if body.PlanID != "" {
		plan = body.PlanID
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan_id": plan, "quantity": body.Quantity, "plan_overridden": false,
		"links": []map[string]any{{"rel": "approve", "href": "https://www.sandbox.paypal.com/webapps/billing/subscriptions/update?ba_token=BA-R-" + id, "method": "GET"}}})
}

func cycleJSON(trial bool, sequence int, unit string, total int, price domain.BillingCyclePrice) map[string]any {
	tenure := "REGULAR"
	if trial {
		tenure = "TRIAL"
	}
	c := map[string]any{"tenure_type": tenure, "sequence": sequence, "total_cycles": total, "frequency": map[string]any{"interval_unit": unit, "interval_count": 1}}
	money := func(cents int64) map[string]any {
		return map[string]any{"value": fmt.Sprintf("%d.%02d", cents/100, cents%100), "currency_code": "USD"}
	}
	switch {
	case price.Free:
	case len(price.Tiers) > 0:
		var tiers []map[string]any
		for _, t := range price.Tiers {
			tier := map[string]any{"starting_quantity": strconv.Itoa(t.First), "amount": money(t.Cents)}
			if t.Last > 0 {
				tier["ending_quantity"] = strconv.Itoa(t.Last)
			}
			tiers = append(tiers, tier)
		}
		c["pricing_scheme"] = map[string]any{"pricing_model": "TIERED", "tiers": tiers}
	default:
		c["pricing_scheme"] = map[string]any{"fixed_price": money(price.FixedCents)}
	}
	return c
}

func (s *Server) plan(w http.ResponseWriter, id string) {
	for _, key := range domain.BillingPlanKeys() {
		if PlanID(key) != id {
			continue
		}
		unit := "MONTH"
		if key.Interval == domain.BillingAnnual {
			unit = "YEAR"
		}
		schedule := key.Schedule()
		s.mu.Lock()
		if price, ok := s.PlanPrices[id]; ok {
			schedule.Regular = price
		}
		quantity := !s.FixedPlans[id]
		s.mu.Unlock()
		var cycles []map[string]any
		sequence := 1
		if schedule.Trial != nil {
			cycles = append(cycles, cycleJSON(true, 1, unit, 1, *schedule.Trial))
			sequence = 2
		}
		cycles = append(cycles, cycleJSON(false, sequence, unit, 0, schedule.Regular))
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "product_id": "PROD-TEST", "status": "ACTIVE", "quantity_supported": quantity, "billing_cycles": cycles})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
}

func (s *Server) verify(w http.ResponseWriter, raw []byte) {
	var body struct {
		TransmissionID  string          `json:"transmission_id"`
		TransmissionSig string          `json:"transmission_sig"`
		WebhookID       string          `json:"webhook_id"`
		WebhookEvent    json.RawMessage `json:"webhook_event"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"name": "INVALID_REQUEST"})
		return
	}
	status := "FAILURE"
	if body.WebhookID == WebhookID && body.TransmissionSig == signature(body.TransmissionID, body.WebhookEvent) {
		status = "SUCCESS"
	}
	writeJSON(w, http.StatusOK, map[string]any{"verification_status": status})
}

func (s *Server) transactions(w http.ResponseWriter, id string, query map[string][]string) {
	start, err1 := time.Parse(time.RFC3339, first(query["start_time"]))
	end, err2 := time.Parse(time.RFC3339, first(query["end_time"]))
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"name": "INVALID_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subscriptions[id]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
		return
	}
	list := []map[string]any{}
	for _, p := range s.payments[id] {
		if p.Time.Before(start) || p.Time.After(end) {
			continue
		}
		list = append(list, map[string]any{"id": p.ID, "status": "COMPLETED", "time": p.Time.Format(time.RFC3339),
			"amount_with_breakdown": map[string]any{"gross_amount": map[string]string{"currency_code": "USD", "value": fmt.Sprintf("%d.%02d", p.Cents/100, p.Cents%100)}},
			// Payer details are part of PayPal's answer; the server must
			// drop them.
			"payer_email": "buyer@example.test"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"transactions": list})
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (s *Server) refund(w http.ResponseWriter, paymentID, requestID string, raw []byte) {
	var body struct {
		Amount struct {
			Value        string `json:"value"`
			CurrencyCode string `json:"currency_code"`
		} `json:"amount"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.Amount.CurrencyCode != "USD" || requestID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"name": "INVALID_REQUEST"})
		return
	}
	whole, frac, _ := strings.Cut(body.Amount.Value, ".")
	w64, err1 := strconv.ParseInt(whole, 10, 64)
	f64, err2 := strconv.ParseInt((frac + "00")[:2], 10, 64)
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"name": "INVALID_REQUEST"})
		return
	}
	cents := w64*100 + f64
	s.mu.Lock()
	defer s.mu.Unlock()
	if done, ok := s.refundsByRequest[requestID]; ok {
		writeJSON(w, http.StatusCreated, map[string]any{"id": done.ID, "status": "COMPLETED"})
		return
	}
	var paid int64 = -1
	for _, list := range s.payments {
		for _, p := range list {
			if p.ID == paymentID {
				paid = p.Cents
			}
		}
	}
	if paid < 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"name": "RESOURCE_NOT_FOUND"})
		return
	}
	refunded := int64(0)
	for _, r := range s.Refunds[paymentID] {
		refunded += r.Cents
	}
	if s.RefuseRefunds[paymentID] || refunded+cents > paid {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"name": "UNPROCESSABLE_ENTITY", "details": []map[string]string{{"issue": "REFUND_TIME_LIMIT_EXCEEDED"}}})
		return
	}
	s.next++
	done := Refund{ID: fmt.Sprintf("REF-%s-%d", s.prefix, s.next), Cents: cents}
	s.Refunds[paymentID] = append(s.Refunds[paymentID], done)
	s.refundsByRequest[requestID] = done
	writeJSON(w, http.StatusCreated, map[string]any{"id": done.ID, "status": "COMPLETED"})
}
