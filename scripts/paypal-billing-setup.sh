#!/usr/bin/env bash
# Create what CXTHub billing needs in one PayPal environment: the catalog
# product, the twelve subscription plans (Basic, Pro, Enterprise x monthly,
# annual x launch promotion, regular) and the webhook, and print the
# variables to set on the API service. See docs/PRICING.md and
# deploy/RENDER.md.
#
#   scripts/paypal-billing-setup.sh sandbox|live OUT_DIR [WEBHOOK_URL]
#
# TIERS (default "BASIC PRO ENTERPRISE") names the tiers whose plans are
# created: TIERS=BASIC creates the four Basic plans only, for an environment
# whose Pro and Enterprise plans exist (the server runs without Basic's plans
# and refuses only Basic's checkout until they are set). PRODUCT_ID reuses an existing catalog product
# instead of creating one. The webhook already registered for the URL is
# reused. WEBHOOK_URL defaults to the API's own domain, so PayPal's
# deliveries, which carry the subscriber's name and email, reach the API
# without passing through the web host's /api rewrite.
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
WEBHOOK_URL=${3:-https://api.cxthub.io/api/v1/billing/paypal/webhook}
RUN_TAG=${RUN_TAG:-$(date -u +%Y%m%d)}
TIERS=${TIERS:-BASIC PRO ENTERPRISE}
PRODUCT_ID=${PRODUCT_ID:-}
for tier in $TIERS; do
	case "$tier" in
	BASIC | PRO | ENTERPRISE) ;;
	*)
		echo "TIERS names BASIC, PRO and ENTERPRISE only" >&2
		exit 2
		;;
	esac
done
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

if [ -n "$PRODUCT_ID" ]; then
	pp GET "/v1/catalogs/products/$PRODUCT_ID"
	[ "$LAST_STATUS" = 200 ] || {
		echo "PayPal does not know product $PRODUCT_ID (HTTP $LAST_STATUS)" >&2
		exit 1
	}
else
	pp POST /v1/catalogs/products \
		'{"name":"CXTHub","type":"SERVICE","category":"SOFTWARE","description":"CXTHub subscriptions: Basic, Pro, Enterprise"}' \
		"cxthub-$ENVIRONMENT-$RUN_TAG-product"
	PRODUCT_ID=$(jq -r '.id // empty' <<<"$LAST_BODY")
fi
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
# Every plan is priced for each unit of its quantity: a seat for Basic and
# Pro, a bundle of ten people for Enterprise.
plan() { # KEY NAME CYCLES
	local key=$1 name=$2 cycles=$3 body id
	body=$(jq -cn --arg pid "$PRODUCT_ID" --arg name "$name" --argjson cycles "$cycles" '{
	  product_id:$pid,name:$name,description:$name,status:"ACTIVE",quantity_supported:true,billing_cycles:$cycles,
	  payment_preferences:{auto_bill_outstanding:true,setup_fee:{value:"0",currency_code:"USD"},
	    setup_fee_failure_action:"CONTINUE",payment_failure_threshold:3}}')
	pp POST /v1/billing/plans "$body" "cxthub-$ENVIRONMENT-$RUN_TAG-seats-$key"
	id=$(jq -r '.id // empty' <<<"$LAST_BODY")
	putpath ".plans[\"$key\"]" "$(jq -c --arg s "$LAST_STATUS" '{http:$s,id,status,error:(if .id then null else . end)}' <<<"$LAST_BODY")"
	if [ -z "$id" ]; then
		log "plan $key FAILED (HTTP $LAST_STATUS): $(jq -c '{name,message,details}' <<<"$LAST_BODY")"
		return 1
	fi
	log "plan $key $id"
}

# Monthly plans start with a free month during the launch promotion; annual
# ones with a discounted first year.
wanted=0
case " $TIERS " in *" BASIC "*)
	# Basic: one repository; the quantity is the seats, one for each person
	# with write access to it ($6 a seat a month, $60 a year; 30% off the
	# first year). 10 GiB for the repository whatever the seats.
	plan BASIC_MONTHLY_PROMO "CXTHub Basic, monthly per seat, first month free" "[$(free_trial MONTH),$(fixed REGULAR 2 MONTH 0 6)]"
	plan BASIC_MONTHLY_REGULAR "CXTHub Basic, monthly per seat" "[$(fixed REGULAR 1 MONTH 0 6)]"
	plan BASIC_ANNUAL_PROMO "CXTHub Basic, annual per seat, first year 30% off" "[$(fixed TRIAL 1 YEAR 1 42),$(fixed REGULAR 2 YEAR 0 60)]"
	plan BASIC_ANNUAL_REGULAR "CXTHub Basic, annual per seat" "[$(fixed REGULAR 1 YEAR 0 60)]"
	wanted=$((wanted + 4))
	;;
esac
case " $TIERS " in *" PRO "*)
	# Pro: the quantity is the seats, one for each person with write access
	# ($8 a seat a month, $80 a year; 30% off the first year).
	plan PRO_MONTHLY_PROMO "CXTHub Pro, monthly per seat, first month free" "[$(free_trial MONTH),$(fixed REGULAR 2 MONTH 0 8)]"
	plan PRO_MONTHLY_REGULAR "CXTHub Pro, monthly per seat" "[$(fixed REGULAR 1 MONTH 0 8)]"
	plan PRO_ANNUAL_PROMO "CXTHub Pro, annual per seat, first year 30% off" "[$(fixed TRIAL 1 YEAR 1 56),$(fixed REGULAR 2 YEAR 0 80)]"
	plan PRO_ANNUAL_REGULAR "CXTHub Pro, annual per seat" "[$(fixed REGULAR 1 YEAR 0 80)]"
	wanted=$((wanted + 4))
	;;
esac
case " $TIERS " in *" ENTERPRISE "*)
	# Enterprise: the quantity is the number of 10-person bundles, a fixed
	# price for each ($19 a person a month; 40% off the first year).
	plan ENTERPRISE_MONTHLY_PROMO "CXTHub Enterprise, monthly per 10 people, first month free" "[$(free_trial MONTH),$(fixed REGULAR 2 MONTH 0 190)]"
	plan ENTERPRISE_MONTHLY_REGULAR "CXTHub Enterprise, monthly per 10 people" "[$(fixed REGULAR 1 MONTH 0 190)]"
	plan ENTERPRISE_ANNUAL_PROMO "CXTHub Enterprise, annual per 10 people, first year 40% off" "[$(fixed TRIAL 1 YEAR 1 1140),$(fixed REGULAR 2 YEAR 0 1900)]"
	plan ENTERPRISE_ANNUAL_REGULAR "CXTHub Enterprise, annual per 10 people" "[$(fixed REGULAR 1 YEAR 0 1900)]"
	wanted=$((wanted + 4))
	;;
esac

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
if [ "$(jq '[.plans[]? | select(.id)] | length' "$RESULTS")" != "$wanted" ] || [ -z "$WEBHOOK_ID" ]; then
	echo "Not every plan, or no webhook, was created; see $RESULTS" >&2
	exit 1
fi
