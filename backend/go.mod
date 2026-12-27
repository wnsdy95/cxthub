// Module cxt-backend: server-only Go module for cxt (binaries cxtd and cxt-mcp).
//
// Complete-separation principle (the module boundary): the CLI and backend share no Go module.
// Each side owns its domain types (intentional duplication); schemas/ is the contract source of truth.
// External dependencies cover PostgreSQL, compression, maintained OIDC/JOSE and SAML/XML-signature verification,
// and Sentry error tracking (internal/telemetry), which stays off unless SENTRY_DSN is set.
module github.com/wnsdy95/cxthub/backend

go 1.26.12

require (
	github.com/beevik/etree v1.8.1
	github.com/coreos/go-oidc/v3 v3.22.0
	github.com/crewjam/saml v0.6.5
	github.com/getsentry/sentry-go v0.50.1
	github.com/jackc/pgx/v5 v5.13.0
	github.com/klauspost/compress v1.21.0
	github.com/mattermost/xml-roundtrip-validator v0.1.0
	github.com/russellhaering/goxmldsig v1.6.1
	golang.org/x/oauth2 v0.38.0
)

require (
	code.dny.dev/ssrf v0.3.0 // indirect
	github.com/go-jose/go-jose/v4 v4.1.8 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/jonboulle/clockwork v0.5.0 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
