package main

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// billingKeys are the environment variables of billing besides the plans.
var billingKeys = []string{"PAYPAL_ENV", "PAYPAL_CLIENT_ID", "PAYPAL_CLIENT_SECRET", "PAYPAL_WEBHOOK_ID"}

// configureBilling reads billing's configuration. Billing is on only with
// every required variable set and the PostgreSQL store; otherwise it is off,
// every billing route answers 503, and nothing else changes. A partial
// configuration is reported by the names of the missing variables, never a
// value, and does not stop the server. Basic's plans are optional: without
// them billing is on and only Basic is not sold.
func configureBilling(st store.Store, publicURL string) *app.BillingService {
	var missing []string
	present := 0
	for _, key := range billingKeys {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			missing = append(missing, key)
		} else {
			present++
		}
	}
	plans := map[domain.BillingPlanKey]string{}
	var optional []string
	for _, key := range domain.BillingPlanKeys() {
		value := strings.TrimSpace(os.Getenv(key.EnvName()))
		switch {
		case value == "" && key.Optional():
			optional = append(optional, key.EnvName())
		case value == "":
			missing = append(missing, key.EnvName())
		default:
			present++
		}
		plans[key] = value
	}
	if present == 0 {
		return nil
	}
	if len(missing) > 0 {
		log.Printf("billing: off: set %s", strings.Join(missing, ", "))
		return nil
	}
	if len(optional) > 0 {
		log.Printf("billing: Basic is not sold until %s are set", strings.Join(optional, ", "))
	}
	service, err := newBilling(st, publicURL, plans)
	if err != nil {
		log.Printf("billing: off: %v", err)
		return nil
	}
	log.Printf("billing: on (PayPal %s)", strings.TrimSpace(os.Getenv("PAYPAL_ENV")))
	return service
}

func newBilling(st store.Store, publicURL string, plans map[domain.BillingPlanKey]string) (*app.BillingService, error) {
	billingStore, ok := st.(outbound.BillingStore)
	if !ok {
		return nil, fmt.Errorf("billing needs the PostgreSQL store")
	}
	promotion := domain.BillingPromotion{Until: domain.DefaultBillingPromotionUntil}
	if raw := strings.TrimSpace(os.Getenv("BILLING_PROMO_UNTIL")); raw != "" {
		until, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, fmt.Errorf("BILLING_PROMO_UNTIL must be an RFC 3339 time")
		}
		promotion.Until = until.UTC()
	}
	grace := app.DefaultEnterpriseGrace
	if raw := strings.TrimSpace(os.Getenv("BILLING_ENTERPRISE_GRACE_DAYS")); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 0 || days > 365 {
			return nil, fmt.Errorf("BILLING_ENTERPRISE_GRACE_DAYS must be a number of days from 0 to 365")
		}
		grace = time.Duration(days) * 24 * time.Hour
	}
	client, err := paypal.New(paypal.Config{
		Environment:  paypal.Environment(strings.TrimSpace(os.Getenv("PAYPAL_ENV"))),
		ClientID:     os.Getenv("PAYPAL_CLIENT_ID"),
		ClientSecret: os.Getenv("PAYPAL_CLIENT_SECRET"),
		WebhookID:    os.Getenv("PAYPAL_WEBHOOK_ID"),
	})
	if err != nil {
		return nil, err
	}
	origin := strings.TrimRight(strings.TrimSpace(os.Getenv("CXT_WEB_URL")), "/")
	if origin == "" {
		origin = publicURL
	}
	return app.NewBillingService(client, billingStore, app.BillingConfig{Plans: plans, Promotion: promotion, ReturnURL: origin + "/settings/billing", EnterpriseGrace: grace,
		Environment: strings.TrimSpace(os.Getenv("PAYPAL_ENV")), TrialsFrom: trialsFrom()})
}

// trialsFrom reads when free trials open (BILLING_TRIALS_FROM), which is
// domain.DefaultBillingTrialsFrom without it. "off" closes them, and so does a
// value that cannot be read: it never turns billing off.
func trialsFrom() time.Time {
	raw := strings.TrimSpace(os.Getenv("BILLING_TRIALS_FROM"))
	if raw == "off" {
		log.Print("billing: trials are closed")
		return time.Time{}
	}
	from := domain.DefaultBillingTrialsFrom
	if raw != "" {
		var err error
		if from, err = time.Parse(time.RFC3339, raw); err != nil {
			log.Print("billing: trials are closed: BILLING_TRIALS_FROM must be an RFC 3339 time or off")
			return time.Time{}
		}
	}
	log.Printf("billing: trials open from %s", from.UTC().Format(time.RFC3339))
	return from.UTC()
}
