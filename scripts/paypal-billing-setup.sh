#!/usr/bin/env bash
# Create what CXTHub billing needs in one PayPal environment: the catalog
# product, the twelve subscription plans and the webhook, and print the
# variables to set on the API service. See docs/BILLING.md.
#
#   scripts/paypal-billing-setup.sh sandbox|live OUT_DIR [WEBHOOK_URL]
#
# The REST app's client ID and secret are read with `read -s` and kept in
# this process's shell variables only: curl gets them through a config read
# from a file descriptor, never on a command line, and nothing writes them.
# OUT_DIR receives plans.env (the plan and webhook IDs, no secret) and
# results.json (what PayPal answered, without credentials). Creation requests
# carry PayPal-Request-Id keys derived from RUN_TAG, so running it again with
# the same tag within PayPal's idempotency window returns the same objects.
set -euo pipefail

ENVIRONMENT=${1:?usage: paypal-billing-setup.sh sandbox|live OUT_DIR [WEBHOOK_URL]}
OUT_DIR=${2:?usage: paypal-billing-setup.sh sandbox|live OUT_DIR [WEBHOOK_URL]}
WEBHOOK_URL=${3:-https://cxthub.io/api/v1/billing/paypal/webhook}
RUN_TAG=${RUN_TAG:-$(date -u +%Y%m%d)}
case "$ENVIRONMENT" in
sandbox) API=https://api-m.sandbox.paypal.com ;;
live) API=https://api-m.paypal.com ;;
*)
	echo "environment must be sandbox or live" >&2
	exit 2
	;;
esac
command -v jq >/dev/null || {
	echo "jq is required" >&2
	exit 2
}
mkdir -p "$OUT_DIR"
chmod 700 "$OUT_DIR"
RESULTS="$OUT_DIR/results.json"
echo '{}' >"$RESULTS"

log() { printf '[%s] %s\n' "$(date -u +%H:%M:%S)" "$*"; }
putpath() { # putpath JQPATH JSON
	local tmp
	tmp=$(mktemp "$OUT_DIR/.r.XXXXXX")
	jq --argjson v "$2" "$1=\$v" "$RESULTS" >"$tmp" && mv "$tmp" "$RESULTS"
}

printf 'PayPal %s client ID (hidden): ' "$ENVIRONMENT"
read -rs PP_ID
echo
printf 'PayPal %s secret (hidden): ' "$ENVIRONMENT"
read -rs PP_SECRET
echo
if [ -z "$PP_ID" ] || [ -z "$PP_SECRET" ]; then
	echo "Client ID and secret are both required." >&2
	exit 1
fi
token_json=$(curl -sS -K <(printf 'user = "%s:%s"\n' "$PP_ID" "$PP_SECRET") \
	-d grant_type=client_credentials "$API/v1/oauth2/token")
TOKEN=$(jq -r '.access_token // empty' <<<"$token_json")
unset token_json PP_SECRET PP_ID
if [ -z "$TOKEN" ]; then
	echo "Could not get an access token: check the key and the environment." >&2
	exit 1
fi

LAST_STATUS=
LAST_BODY=
pp() { # pp METHOD PATH [BODY] [REQUEST_ID] -> LAST_STATUS, LAST_BODY
	local method=$1 path=$2 body=${3:-} rid=${4:-} out
	local args=(-sS -X "$method" -w $'\n%{http_code}' -H 'Content-Type: application/json' -H 'Prefer: return=representation')
	if [ -n "$rid" ]; then args+=(-H "PayPal-Request-Id: $rid"); fi
	if [ -n "$body" ]; then args+=(--data-binary "$body"); fi
	out=$(curl "${args[@]}" -K <(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN") "$API$path")
	LAST_STATUS=$(tail -n1 <<<"$out")
	LAST_BODY=$(sed '$d' <<<"$out")
	if [ -z "$LAST_BODY" ]; then LAST_BODY='{}'; fi
}

pp POST /v1/catalogs/products \
	'{"name":"CXTHub Pro","type":"SERVICE","category":"SOFTWARE","description":"CXTHub subscriptions: Basic, Pro, Unlimited"}' \
	"cxthub-$ENVIRONMENT-$RUN_TAG-product"
PRODUCT_ID=$(jq -r '.id // empty' <<<"$LAST_BODY")
putpath .product "$(jq -c --arg s "$LAST_STATUS" '{http:$s,id,name,error:(if .id then null else . end)}' <<<"$LAST_BODY")"
[ -n "$PRODUCT_ID" ] || {
	echo "Product creation failed (HTTP $LAST_STATUS); see $RESULTS" >&2
	exit 1
}
log "product $PRODUCT_ID"

free_trial() { # UNIT
	jq -cn --arg u "$1" '{tenure_type:"TRIAL",sequence:1,total_cycles:1,frequency:{interval_unit:$u,interval_count:1}}'
}
fixed() { # TENURE SEQ UNIT TOTAL PRICE
	jq -cn --arg t "$1" --argjson s "$2" --arg u "$3" --argjson n "$4" --arg p "$5" \
		'{tenure_type:$t,sequence:$s,total_cycles:$n,frequency:{interval_unit:$u,interval_count:1},pricing_scheme:{fixed_price:{value:$p,currency_code:"USD"}}}'
}
tiered() { # TENURE SEQ UNIT TOTAL TIERS
	jq -cn --arg t "$1" --argjson s "$2" --arg u "$3" --argjson n "$4" --argjson tiers "$5" \
		'{tenure_type:$t,sequence:$s,total_cycles:$n,frequency:{interval_unit:$u,interval_count:1},pricing_scheme:{pricing_model:"TIERED",tiers:$tiers}}'
}
two_tiers() { # FIRST_END FIRST_AMOUNT SECOND_END(empty = open) SECOND_AMOUNT
	jq -cn --arg e1 "$1" --arg a1 "$2" --arg e2 "$3" --arg a2 "$4" '
	  [{starting_quantity:"1",ending_quantity:$e1,amount:{value:$a1,currency_code:"USD"}},
	   ({starting_quantity:(($e1|tonumber)+1|tostring),amount:{value:$a2,currency_code:"USD"}}
	    + (if $e2=="" then {} else {ending_quantity:$e2} end))]'
}
flat_plan() { QUANTITY=false plan "$@"; }
plan() { # KEY NAME CYCLES
	local key=$1 name=$2 cycles=$3 body id
	body=$(jq -cn --arg pid "$PRODUCT_ID" --arg name "$name" --argjson cycles "$cycles" --argjson q "${QUANTITY:-true}" '{
	  product_id:$pid,name:$name,description:$name,status:"ACTIVE",quantity_supported:$q,billing_cycles:$cycles,
	  payment_preferences:{auto_bill_outstanding:true,setup_fee:{value:"0",currency_code:"USD"},
	    setup_fee_failure_action:"CONTINUE",payment_failure_threshold:3}}')
	pp POST /v1/billing/plans "$body" "cxthub-$ENVIRONMENT-$RUN_TAG-$key"
	id=$(jq -r '.id // empty' <<<"$LAST_BODY")
	putpath ".plans[\"$key\"]" "$(jq -c --arg s "$LAST_STATUS" '{http:$s,id,status,error:(if .id then null else . end)}' <<<"$LAST_BODY")"
	if [ -z "$id" ]; then
		log "plan $key FAILED (HTTP $LAST_STATUS): $(jq -c '{name,message,details}' <<<"$LAST_BODY")"
		return 1
	fi
	log "plan $key $id"
}

# Basic: the first person $12, persons two to five $8 each; annual x10.
# PayPal refuses a last tier with an end ("Tier(s) are missing for some
# quantities"), so the second tier is open and the server allows at most five
# people.
plan BASIC_MONTHLY_PROMO "CXTHub Basic, monthly, first month free" "[$(free_trial MONTH),$(tiered REGULAR 2 MONTH 0 "$(two_tiers 1 12 "" 8)")]"
plan BASIC_MONTHLY_REGULAR "CXTHub Basic, monthly" "[$(tiered REGULAR 1 MONTH 0 "$(two_tiers 1 12 "" 8)")]"
# PayPal takes no tiered price in a trial cycle, so the first-year offers of
# Basic and Pro are flat: a fixed price for the people the tier includes, and
# no quantity. Adding people moves a subscription to the regular annual plan.
flat_plan BASIC_ANNUAL_PROMO "CXTHub Basic, annual, first year 30% off (1 person)" "[$(fixed TRIAL 1 YEAR 1 84),$(fixed REGULAR 2 YEAR 0 120)]"
plan BASIC_ANNUAL_REGULAR "CXTHub Basic, annual" "[$(tiered REGULAR 1 YEAR 0 "$(two_tiers 1 120 "" 80)")]"
# Pro: persons one to three $8 each ($24), from the fourth $12 each; annual x10.
plan PRO_MONTHLY_PROMO "CXTHub Pro, monthly, first month free" "[$(free_trial MONTH),$(tiered REGULAR 2 MONTH 0 "$(two_tiers 3 8 "" 12)")]"
plan PRO_MONTHLY_REGULAR "CXTHub Pro, monthly" "[$(tiered REGULAR 1 MONTH 0 "$(two_tiers 3 8 "" 12)")]"
flat_plan PRO_ANNUAL_PROMO "CXTHub Pro, annual, first year 40% off (3 people)" "[$(fixed TRIAL 1 YEAR 1 144),$(fixed REGULAR 2 YEAR 0 240)]"
plan PRO_ANNUAL_REGULAR "CXTHub Pro, annual" "[$(tiered REGULAR 1 YEAR 0 "$(two_tiers 3 80 "" 120)")]"
# Unlimited: the quantity is the number of 10-person bundles.
plan UNLIMITED_MONTHLY_PROMO "CXTHub Unlimited, monthly per 10 people, first month free" "[$(free_trial MONTH),$(fixed REGULAR 2 MONTH 0 97)]"
plan UNLIMITED_MONTHLY_REGULAR "CXTHub Unlimited, monthly per 10 people" "[$(fixed REGULAR 1 MONTH 0 97)]"
plan UNLIMITED_ANNUAL_PROMO "CXTHub Unlimited, annual per 10 people, first year 40% off" "[$(fixed TRIAL 1 YEAR 1 582),$(fixed REGULAR 2 YEAR 0 970)]"
plan UNLIMITED_ANNUAL_REGULAR "CXTHub Unlimited, annual per 10 people" "[$(fixed REGULAR 1 YEAR 0 970)]"

# The webhook, or the one already registered for the URL.
events='[{"name":"BILLING.SUBSCRIPTION.ACTIVATED"},{"name":"BILLING.SUBSCRIPTION.CANCELLED"},{"name":"BILLING.SUBSCRIPTION.SUSPENDED"},{"name":"BILLING.SUBSCRIPTION.EXPIRED"},{"name":"BILLING.SUBSCRIPTION.PAYMENT.FAILED"},{"name":"BILLING.SUBSCRIPTION.UPDATED"},{"name":"BILLING.SUBSCRIPTION.RE-ACTIVATED"},{"name":"PAYMENT.SALE.COMPLETED"}]'
pp POST /v1/notifications/webhooks "$(jq -cn --arg url "$WEBHOOK_URL" --argjson e "$events" '{url:$url,event_types:$e}')"
WEBHOOK_ID=$(jq -r '.id // empty' <<<"$LAST_BODY")
if [ -z "$WEBHOOK_ID" ]; then
	pp GET /v1/notifications/webhooks
	WEBHOOK_ID=$(jq -r --arg url "$WEBHOOK_URL" '.webhooks[]? | select(.url==$url) | .id' <<<"$LAST_BODY" | head -n1)
fi
putpath .webhook "$(jq -cn --arg id "$WEBHOOK_ID" --arg url "$WEBHOOK_URL" '{id:$id,url:$url}')"
unset TOKEN

{
	echo "PAYPAL_ENV=$ENVIRONMENT"
	[ -n "$WEBHOOK_ID" ] && echo "PAYPAL_WEBHOOK_ID=$WEBHOOK_ID"
	jq -r '.plans | to_entries[] | select(.value.id) | "PAYPAL_PLAN_\(.key)=\(.value.id)"' "$RESULTS"
} >"$OUT_DIR/plans.env"
log "set these on the API service, with PAYPAL_CLIENT_ID and PAYPAL_CLIENT_SECRET:"
cat "$OUT_DIR/plans.env"
if [ "$(jq '[.plans[] | select(.id)] | length' "$RESULTS")" != 12 ] || [ -z "$WEBHOOK_ID" ]; then
	echo "Not every plan, or no webhook, was created; see $RESULTS" >&2
	exit 1
fi
