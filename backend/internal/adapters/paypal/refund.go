package paypal

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type transactionsAnswer struct {
	Transactions []struct {
		ID                  string `json:"id"`
		Status              string `json:"status"`
		Time                string `json:"time"`
		AmountWithBreakdown struct {
			GrossAmount money `json:"gross_amount"`
		} `json:"amount_with_breakdown"`
	} `json:"transactions"`
}

// LastPayment reads a subscription's transactions since a time and answers
// the latest completed one.
func (c *Client) LastPayment(ctx context.Context, id string, since time.Time) (outbound.BillingProviderPayment, error) {
	if !providerID.MatchString(id) {
		return outbound.BillingProviderPayment{}, domain.ErrNotFound
	}
	query := url.Values{}
	query.Set("start_time", since.UTC().Format(time.RFC3339))
	query.Set("end_time", time.Now().UTC().Add(time.Minute).Format(time.RFC3339))
	var answer transactionsAnswer
	status, _, err := c.call(ctx, http.MethodGet, "/v1/billing/subscriptions/"+id+"/transactions?"+query.Encode(), nil, "", &answer)
	if err != nil {
		return outbound.BillingProviderPayment{}, err
	}
	if status == http.StatusNotFound {
		return outbound.BillingProviderPayment{}, domain.ErrNotFound
	}
	if status != http.StatusOK {
		return outbound.BillingProviderPayment{}, failure("transactions read " + strconv.Itoa(status))
	}
	var last outbound.BillingProviderPayment
	for _, tx := range answer.Transactions {
		if tx.Status != "COMPLETED" {
			continue
		}
		at, err := time.Parse(time.RFC3339, tx.Time)
		if err != nil || !providerID.MatchString(tx.ID) {
			return outbound.BillingProviderPayment{}, failure("answered a malformed transaction")
		}
		amount, err := cents(tx.AmountWithBreakdown.GrossAmount)
		if err != nil {
			return outbound.BillingProviderPayment{}, failure("answered a malformed payment amount")
		}
		if last.ID == "" || at.After(last.Time) {
			last = outbound.BillingProviderPayment{ID: tx.ID, Cents: amount, Currency: tx.AmountWithBreakdown.GrossAmount.CurrencyCode, Time: at.UTC()}
		}
	}
	if last.ID == "" {
		return last, domain.ErrNotFound
	}
	return last, nil
}

// RefundPayment refunds part of a captured payment. PayPal refunds a
// payment for 180 days, and never more than what is left of it: a payment it
// will not refund answers domain.ErrBillingRefundUnavailable.
func (c *Client) RefundPayment(ctx context.Context, r outbound.BillingRefundRequest) (string, error) {
	if !providerID.MatchString(r.PaymentID) || r.Cents <= 0 || r.Currency != "USD" || r.RequestID == "" {
		return "", domain.ErrValidation
	}
	body := map[string]any{
		"amount":        map[string]string{"value": fmt.Sprintf("%d.%02d", r.Cents/100, r.Cents%100), "currency_code": r.Currency},
		"note_to_payer": r.Note,
	}
	var answer struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	status, pe, err := c.call(ctx, http.MethodPost, "/v2/payments/captures/"+r.PaymentID+"/refund", body, r.RequestID, &answer)
	if err != nil {
		return "", err
	}
	switch {
	case status == http.StatusCreated || status == http.StatusOK:
		if !providerID.MatchString(answer.ID) || (answer.Status != "COMPLETED" && answer.Status != "PENDING") {
			return "", failure("answered a malformed refund")
		}
		return answer.ID, nil
	case status == http.StatusNotFound || status == http.StatusUnprocessableEntity:
		issue := pe.Name
		if len(pe.Details) > 0 {
			issue = pe.Details[0].Issue
		}
		return "", fmt.Errorf("%w: %s", domain.ErrBillingRefundUnavailable, issue)
	}
	return "", failure("refund " + strconv.Itoa(status))
}
