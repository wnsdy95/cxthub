// Package paypal is billing's PayPal REST client: OAuth client credentials,
// subscriptions, plans and webhook signature verification. It never logs,
// returns or wraps a credential, an access token, a webhook signature, a
// provider response body or a subscriber's details; a failure is a fixed
// reason, so that the server's error log can carry it.
package paypal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.BillingProvider = (*Client)(nil)

const (
	sandboxAPI = "https://api-m.sandbox.paypal.com"
	liveAPI    = "https://api-m.paypal.com"
	// responseLimit bounds what is read of any answer.
	responseLimit = 1 << 20
)

// Environment names a PayPal environment: sandbox or live.
type Environment string

const (
	Sandbox Environment = "sandbox"
	Live    Environment = "live"
)

// Config is what the client needs. The secret is kept only in memory.
type Config struct {
	Environment  Environment
	ClientID     string
	ClientSecret string
	WebhookID    string
	// APIBase replaces the environment's API for tests (paypaltest). Only a
	// loopback http URL is taken.
	APIBase string
}

type Client struct {
	api       string
	id        string
	secret    string
	webhookID string
	http      *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// New validates a configuration; its error names a field, never a value.
func New(cfg Config) (*Client, error) {
	api := ""
	switch cfg.Environment {
	case Sandbox:
		api = sandboxAPI
	case Live:
		api = liveAPI
	default:
		return nil, errors.New("PAYPAL_ENV must be sandbox or live")
	}
	if cfg.APIBase != "" {
		u, err := url.Parse(cfg.APIBase)
		if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.Path != "" {
			return nil, errors.New("a PayPal API base is taken only on loopback, for tests")
		}
		api = cfg.APIBase
	}
	id, secret, webhook := strings.TrimSpace(cfg.ClientID), strings.TrimSpace(cfg.ClientSecret), strings.TrimSpace(cfg.WebhookID)
	switch {
	case id == "":
		return nil, errors.New("PAYPAL_CLIENT_ID is required")
	case secret == "":
		return nil, errors.New("PAYPAL_CLIENT_SECRET is required")
	case !providerID.MatchString(webhook):
		return nil, errors.New("PAYPAL_WEBHOOK_ID must be a PayPal webhook ID")
	}
	return &Client{api: api, id: id, secret: secret, webhookID: webhook, http: &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// providerID is the shape of PayPal's subscription, plan, webhook and event
// IDs; nothing else is put into a request path.
var providerID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// payerID is a PayPal payer ID (13 characters in practice).
var payerID = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// failure is a provider failure with a fixed reason; it wraps
// domain.ErrBillingProvider and carries nothing PayPal answered.
func failure(reason string) error {
	return fmt.Errorf("%w: paypal %s", domain.ErrBillingProvider, reason)
}

type tokenAnswer struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (c *Client) accessToken(ctx context.Context, renew bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !renew && c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+"/v1/oauth2/token", strings.NewReader("grant_type=client_credentials"))
	if err != nil {
		return "", failure("token request")
	}
	req.SetBasicAuth(c.id, c.secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", failure("token transport")
	}
	defer resp.Body.Close()
	var answer tokenAnswer
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, responseLimit)).Decode(&answer)
	if resp.StatusCode == http.StatusUnauthorized {
		return "", failure("rejected the client credentials")
	}
	if resp.StatusCode != http.StatusOK || decodeErr != nil || answer.AccessToken == "" {
		return "", failure("token " + strconv.Itoa(resp.StatusCode))
	}
	// Renew a minute early so a request never starts with a token that
	// expires on the way.
	lifetime := time.Duration(max(answer.ExpiresIn-60, 30)) * time.Second
	c.token, c.expires = answer.AccessToken, time.Now().Add(lifetime)
	return c.token, nil
}

type providerError struct {
	Name    string `json:"name"`
	Details []struct {
		Issue string `json:"issue"`
	} `json:"details"`
}

// call sends one JSON request and decodes a 2xx answer into out. A 401 with
// a cached token renews it once. The status of a non-2xx answer is returned
// with PayPal's error name, which is a fixed identifier.
func (c *Client) call(ctx context.Context, method, path string, body any, requestID string, out any) (int, providerError, error) {
	var raw []byte
	if encoded, ok := body.(rawBody); ok {
		raw = encoded
	} else if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return 0, providerError{}, failure("request encoding")
		}
	}
	for attempt := 0; ; attempt++ {
		token, err := c.accessToken(ctx, attempt > 0)
		if err != nil {
			return 0, providerError{}, err
		}
		req, err := http.NewRequestWithContext(ctx, method, c.api+path, bytes.NewReader(raw))
		if err != nil {
			return 0, providerError{}, failure("request")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if requestID != "" {
			req.Header.Set("PayPal-Request-Id", requestID)
		}
		req.Header.Set("Prefer", "return=representation")
		resp, err := c.http.Do(req)
		if err != nil {
			return 0, providerError{}, failure("transport")
		}
		answer, readErr := io.ReadAll(io.LimitReader(resp.Body, responseLimit))
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		if readErr != nil {
			return resp.StatusCode, providerError{}, failure("answer read")
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			var pe providerError
			_ = json.Unmarshal(answer, &pe)
			return resp.StatusCode, pe, nil
		}
		if out != nil && len(bytes.TrimSpace(answer)) > 0 {
			if err := json.Unmarshal(answer, out); err != nil {
				return resp.StatusCode, providerError{}, failure("answer decoding")
			}
		}
		return resp.StatusCode, providerError{}, nil
	}
}

// rawBody is a request body sent exactly as it is.
type rawBody []byte

type link struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

func approveLink(links []link) string {
	for _, l := range links {
		if l.Rel == "approve" {
			if u, err := url.Parse(l.Href); err == nil && u.Scheme == "https" && (u.Host == "www.paypal.com" || u.Host == "www.sandbox.paypal.com") {
				return l.Href
			}
		}
	}
	return ""
}

type subscriptionAnswer struct {
	ID          string `json:"id"`
	PlanID      string `json:"plan_id"`
	CustomID    string `json:"custom_id"`
	Status      string `json:"status"`
	StatusTime  string `json:"status_update_time"`
	Quantity    string `json:"quantity"`
	BillingInfo *struct {
		NextBillingTime string `json:"next_billing_time"`
	} `json:"billing_info"`
	// Only the payer's ID is read of the subscriber's details.
	Subscriber *struct {
		PayerID string `json:"payer_id"`
	} `json:"subscriber"`
	Links []link `json:"links"`
}

func (a subscriptionAnswer) subscription() (outbound.BillingProviderSubscription, error) {
	s := outbound.BillingProviderSubscription{ID: a.ID, PlanID: a.PlanID, CustomID: a.CustomID, Status: domain.BillingStatus(a.Status), ApproveURL: approveLink(a.Links)}
	if !providerID.MatchString(s.ID) || !providerID.MatchString(s.PlanID) || !s.Status.Valid() {
		return s, failure("answered a malformed subscription")
	}
	s.Quantity = 1
	if a.Quantity != "" {
		q, err := strconv.Atoi(a.Quantity)
		if err != nil || q < 1 {
			return s, failure("answered a malformed quantity")
		}
		s.Quantity = q
	}
	if a.Subscriber != nil && a.Subscriber.PayerID != "" {
		if !payerID.MatchString(a.Subscriber.PayerID) {
			return s, failure("answered a malformed payer")
		}
		s.PayerID = a.Subscriber.PayerID
	}
	if a.StatusTime != "" {
		t, err := time.Parse(time.RFC3339, a.StatusTime)
		if err != nil {
			return s, failure("answered a malformed status time")
		}
		t = t.UTC()
		s.StatusUpdateTime = &t
	}
	if a.BillingInfo != nil && a.BillingInfo.NextBillingTime != "" {
		t, err := time.Parse(time.RFC3339, a.BillingInfo.NextBillingTime)
		if err != nil {
			return s, failure("answered a malformed billing time")
		}
		t = t.UTC()
		s.NextBillingTime = &t
	}
	return s, nil
}

func (c *Client) CreateSubscription(ctx context.Context, r outbound.BillingSubscriptionRequest) (outbound.BillingProviderSubscription, error) {
	if !providerID.MatchString(r.PlanID) || r.Quantity < 1 || r.CustomID == "" || len(r.CustomID) > 127 {
		return outbound.BillingProviderSubscription{}, domain.ErrValidation
	}
	body := map[string]any{
		"plan_id":   r.PlanID,
		"quantity":  strconv.Itoa(r.Quantity),
		"custom_id": r.CustomID,
		"application_context": map[string]any{
			"brand_name":          "CXTHub",
			"user_action":         "SUBSCRIBE_NOW",
			"shipping_preference": "NO_SHIPPING",
			"return_url":          r.ReturnURL,
			"cancel_url":          r.CancelURL,
		},
	}
	var answer subscriptionAnswer
	status, _, err := c.call(ctx, http.MethodPost, "/v1/billing/subscriptions", body, r.RequestID, &answer)
	if err != nil {
		return outbound.BillingProviderSubscription{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return outbound.BillingProviderSubscription{}, failure("refused the subscription " + strconv.Itoa(status))
	}
	s, err := answer.subscription()
	if err == nil && s.ApproveURL == "" {
		err = failure("answered no approval link")
	}
	return s, err
}

func (c *Client) GetSubscription(ctx context.Context, id string) (outbound.BillingProviderSubscription, error) {
	if !providerID.MatchString(id) {
		return outbound.BillingProviderSubscription{}, domain.ErrNotFound
	}
	var answer subscriptionAnswer
	status, _, err := c.call(ctx, http.MethodGet, "/v1/billing/subscriptions/"+id, nil, "", &answer)
	if err != nil {
		return outbound.BillingProviderSubscription{}, err
	}
	if status == http.StatusNotFound {
		return outbound.BillingProviderSubscription{}, domain.ErrNotFound
	}
	if status != http.StatusOK {
		return outbound.BillingProviderSubscription{}, failure("subscription read " + strconv.Itoa(status))
	}
	return answer.subscription()
}

func (c *Client) CancelSubscription(ctx context.Context, id, reason string) error {
	return c.changeStatus(ctx, id, "cancel", reason)
}

func (c *Client) SuspendSubscription(ctx context.Context, id, reason string) error {
	return c.changeStatus(ctx, id, "suspend", reason)
}

func (c *Client) ActivateSubscription(ctx context.Context, id, reason string) error {
	return c.changeStatus(ctx, id, "activate", reason)
}

// changeStatus asks for one of a subscription's changes of status: cancel,
// suspend or activate.
func (c *Client) changeStatus(ctx context.Context, id, change, reason string) error {
	if !providerID.MatchString(id) {
		return domain.ErrNotFound
	}
	status, _, err := c.call(ctx, http.MethodPost, "/v1/billing/subscriptions/"+id+"/"+change, map[string]string{"reason": reason}, "", nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return domain.ErrNotFound
	case http.StatusUnprocessableEntity:
		// SUBSCRIPTION_STATUS_INVALID: for a cancellation, already
		// cancelled, expired or never approved.
		return fmt.Errorf("%w: paypal cannot %s the subscription in its state", domain.ErrConflict, change)
	}
	return failure(change + " " + strconv.Itoa(status))
}

type reviseAnswer struct {
	PlanID   string `json:"plan_id"`
	Quantity string `json:"quantity"`
	Links    []link `json:"links"`
}

func (c *Client) ReviseQuantity(ctx context.Context, r outbound.BillingRevision) (outbound.BillingProviderRevision, error) {
	if !providerID.MatchString(r.SubscriptionID) || r.Quantity < 1 || (r.PlanID != "" && !providerID.MatchString(r.PlanID)) {
		return outbound.BillingProviderRevision{}, domain.ErrValidation
	}
	body := map[string]any{
		"quantity": strconv.Itoa(r.Quantity),
		"application_context": map[string]any{
			"brand_name":          "CXTHub",
			"shipping_preference": "NO_SHIPPING",
			"return_url":          r.ReturnURL,
			"cancel_url":          r.CancelURL,
		},
	}
	if r.PlanID != "" {
		body["plan_id"] = r.PlanID
	}
	var answer reviseAnswer
	status, _, err := c.call(ctx, http.MethodPost, "/v1/billing/subscriptions/"+r.SubscriptionID+"/revise", body, "", &answer)
	if err != nil {
		return outbound.BillingProviderRevision{}, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return outbound.BillingProviderRevision{}, domain.ErrNotFound
	case http.StatusUnprocessableEntity:
		return outbound.BillingProviderRevision{}, fmt.Errorf("%w: the subscription cannot be changed in its state", domain.ErrConflict)
	default:
		return outbound.BillingProviderRevision{}, failure("revision " + strconv.Itoa(status))
	}
	out := outbound.BillingProviderRevision{PlanID: answer.PlanID, Quantity: r.Quantity, ApproveURL: approveLink(answer.Links)}
	if out.PlanID == "" {
		out.PlanID = r.PlanID
	}
	if answer.Quantity != "" {
		if q, err := strconv.Atoi(answer.Quantity); err == nil && q >= 1 {
			out.Quantity = q
		}
	}
	return out, nil
}

type money struct {
	Value        string `json:"value"`
	CurrencyCode string `json:"currency_code"`
}

type planAnswer struct {
	ID                string `json:"id"`
	Status            string `json:"status"`
	QuantitySupported bool   `json:"quantity_supported"`
	BillingCycles     []struct {
		TenureType  string `json:"tenure_type"`
		Sequence    int    `json:"sequence"`
		TotalCycles int    `json:"total_cycles"`
		Frequency   struct {
			IntervalUnit  string `json:"interval_unit"`
			IntervalCount int    `json:"interval_count"`
		} `json:"frequency"`
		PricingScheme *struct {
			FixedPrice   *money `json:"fixed_price"`
			PricingModel string `json:"pricing_model"`
			Tiers        []struct {
				StartingQuantity string `json:"starting_quantity"`
				EndingQuantity   string `json:"ending_quantity"`
				Amount           money  `json:"amount"`
			} `json:"tiers"`
		} `json:"pricing_scheme"`
	} `json:"billing_cycles"`
}

// cents reads a USD amount such as "12", "12.5" or "12.00".
func cents(m money) (int64, error) {
	if m.CurrencyCode != "USD" {
		return 0, errors.New("currency")
	}
	whole, frac, _ := strings.Cut(m.Value, ".")
	if whole == "" || len(frac) > 2 || strings.Trim(whole, "0123456789") != "" || strings.Trim(frac, "0123456789") != "" {
		return 0, errors.New("amount")
	}
	frac = (frac + "00")[:2]
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1_000_000 {
		return 0, errors.New("amount")
	}
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*100 + f, nil
}

func (c *Client) GetPlan(ctx context.Context, id string) (outbound.BillingProviderPlan, error) {
	if !providerID.MatchString(id) {
		return outbound.BillingProviderPlan{}, domain.ErrNotFound
	}
	var answer planAnswer
	status, _, err := c.call(ctx, http.MethodGet, "/v1/billing/plans/"+id, nil, "", &answer)
	if err != nil {
		return outbound.BillingProviderPlan{}, err
	}
	if status == http.StatusNotFound {
		return outbound.BillingProviderPlan{}, domain.ErrNotFound
	}
	if status != http.StatusOK {
		return outbound.BillingProviderPlan{}, failure("plan read " + strconv.Itoa(status))
	}
	plan := outbound.BillingProviderPlan{ID: answer.ID, Status: answer.Status, QuantitySupported: answer.QuantitySupported}
	for _, cycle := range answer.BillingCycles {
		out := outbound.BillingProviderCycle{Trial: cycle.TenureType == "TRIAL", Sequence: cycle.Sequence, TotalCycles: cycle.TotalCycles, Unit: cycle.Frequency.IntervalUnit, Count: cycle.Frequency.IntervalCount}
		scheme := cycle.PricingScheme
		switch {
		case scheme == nil || (scheme.FixedPrice == nil && len(scheme.Tiers) == 0):
			out.Price.Free = true
		case len(scheme.Tiers) > 0:
			for _, tier := range scheme.Tiers {
				first, err := strconv.Atoi(tier.StartingQuantity)
				if err != nil {
					return plan, failure("answered a malformed tier")
				}
				last := 0
				if tier.EndingQuantity != "" {
					if last, err = strconv.Atoi(tier.EndingQuantity); err != nil {
						return plan, failure("answered a malformed tier")
					}
				}
				amount, err := cents(tier.Amount)
				if err != nil {
					return plan, failure("answered a tier price the server cannot read")
				}
				out.Price.Tiers = append(out.Price.Tiers, domain.BillingPriceTier{First: first, Last: last, Cents: amount})
			}
		default:
			amount, err := cents(*scheme.FixedPrice)
			if err != nil {
				return plan, failure("answered a price the server cannot read")
			}
			if amount == 0 {
				out.Price.Free = true
			} else {
				out.Price.FixedCents = amount
			}
		}
		plan.Cycles = append(plan.Cycles, out)
	}
	return plan, nil
}

func (c *Client) VerifyWebhook(ctx context.Context, d outbound.BillingWebhookDelivery) (bool, error) {
	if d.AuthAlgo == "" || d.CertURL == "" || d.TransmissionID == "" || d.TransmissionSig == "" || d.TransmissionTime == "" || !json.Valid(d.Body) {
		return false, nil
	}
	head, err := json.Marshal(map[string]string{
		"auth_algo":         d.AuthAlgo,
		"cert_url":          d.CertURL,
		"transmission_id":   d.TransmissionID,
		"transmission_sig":  d.TransmissionSig,
		"transmission_time": d.TransmissionTime,
		"webhook_id":        c.webhookID,
	})
	if err != nil {
		return false, failure("request encoding")
	}
	// The event goes exactly as it arrived, not re-encoded: PayPal checks the
	// signature over these bytes, and encoding/json would compact them.
	body := append(append(append(head[:len(head)-1:len(head)-1], `,"webhook_event":`...), d.Body...), '}')
	var answer struct {
		VerificationStatus string `json:"verification_status"`
	}
	status, _, err := c.call(ctx, http.MethodPost, "/v1/notifications/verify-webhook-signature", rawBody(body), "", &answer)
	if err != nil {
		return false, err
	}
	if status == http.StatusBadRequest {
		return false, nil
	}
	if status != http.StatusOK {
		return false, failure("webhook verification " + strconv.Itoa(status))
	}
	return answer.VerificationStatus == "SUCCESS", nil
}
