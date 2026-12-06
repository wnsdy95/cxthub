// Package telemetry reports the errors and the performance of the server
// processes (cxtd, cxt-mcp, cxt-worker) to Sentry, and nothing else.
//
// It is off unless SENTRY_DSN is set: with no DSN, Init starts nothing, Handle
// returns its handler as it was, and no network call is made. A fork or a
// self-hosted server stays silent by leaving the variable unset.
//
// Nothing that identifies a person, a repository or a conversation may leave
// the process. What is sent is listed in docs/TELEMETRY.md and enforced by the
// hooks in scrub.go, which keep only what is known to be harmless.
package telemetry

import (
	"log"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/getsentry/sentry-go"
)

// flushTimeout is the longest a process waits for Sentry at shutdown or
// after a panic. A server that stops is not held up longer than this.
const flushTimeout = 2 * time.Second

// Config is what the environment says about reporting.
type Config struct {
	// DSN is SENTRY_DSN. Empty means reporting is off.
	DSN string
	// Environment is SENTRY_ENVIRONMENT, "development" when unset.
	Environment string
	// Release is RENDER_GIT_COMMIT when set. When empty the SDK derives it.
	Release string
	// Service is the process: cxtd, cxt-mcp or cxt-worker.
	Service string
	// TracesSampleRate is the share of requests that are traced: 0.1 in
	// production and 1.0 elsewhere, or SENTRY_TRACES_SAMPLE_RATE.
	TracesSampleRate float64
}

// ConfigFromEnv reads the configuration through getenv.
func ConfigFromEnv(service string, getenv func(string) string) Config {
	config := Config{
		DSN:         strings.TrimSpace(getenv("SENTRY_DSN")),
		Environment: strings.TrimSpace(getenv("SENTRY_ENVIRONMENT")),
		Release:     strings.TrimSpace(getenv("RENDER_GIT_COMMIT")),
		Service:     service,
	}
	if config.Environment == "" {
		config.Environment = "development"
	}
	config.TracesSampleRate = 1.0
	if strings.EqualFold(config.Environment, "production") {
		config.TracesSampleRate = 0.1
	}
	if raw := strings.TrimSpace(getenv("SENTRY_TRACES_SAMPLE_RATE")); raw != "" {
		if rate, err := strconv.ParseFloat(raw, 64); err == nil && rate >= 0 && rate <= 1 {
			config.TracesSampleRate = rate
		} else {
			// The value itself is not echoed.
			log.Print("telemetry: SENTRY_TRACES_SAMPLE_RATE must be a number from 0 to 1; using the default")
		}
	}
	return config
}

// clientOptions is the whole SDK configuration. Everything the owner left
// out (Session Replay, logs, profiling, the feedback widget, default PII) is
// out by not being set; the hooks drop what the SDK would add on its own.
func clientOptions(config Config, redactor *Redactor, transport sentry.Transport) sentry.ClientOptions {
	scrub := scrubber{service: config.Service, redactor: redactor}
	return sentry.ClientOptions{
		Dsn:         config.DSN,
		Environment: config.Environment,
		Release:     config.Release,
		// The host name of a Render instance names nothing useful; the service does.
		ServerName:     config.Service,
		SendDefaultPII: false,
		Tags:           map[string]string{"service": config.Service},
		// Tracing needs EnableTracing as well as a rate (a rate of 0 is no tracing).
		EnableTracing:         config.TracesSampleRate > 0,
		TracesSampleRate:      config.TracesSampleRate,
		BeforeSend:            scrub.beforeSend,
		BeforeSendTransaction: scrub.beforeSendTransaction,
		BeforeBreadcrumb: func(breadcrumb *sentry.Breadcrumb, _ *sentry.BreadcrumbHint) *sentry.Breadcrumb {
			return scrub.scrubBreadcrumb(breadcrumb)
		},
		Transport: transport,
	}
}

var enabled atomic.Bool

// Enabled says whether Init started reporting.
func Enabled() bool { return enabled.Load() }

// Init starts reporting for the named process if SENTRY_DSN is set, and says
// whether it did. Call it once, early, after the environment file is read.
// Pair it with Flush before the process exits.
func Init(service string) bool {
	return initialize(ConfigFromEnv(service, os.Getenv), nil)
}

func initialize(config Config, transport sentry.Transport) bool {
	if config.DSN == "" {
		return false
	}
	if err := sentry.Init(clientOptions(config, newEnvironmentRedactor(), transport)); err != nil {
		// The DSN is a credential; the SDK's message is not repeated.
		log.Print("telemetry: SENTRY_DSN is not valid; error tracking stays off")
		return false
	}
	enabled.Store(true)
	log.Printf("telemetry: error tracking is on for %s (environment %s, traces %g)", config.Service, config.Environment, config.TracesSampleRate)
	return true
}

// Flush sends what is still buffered, waiting a short while at most.
func Flush() {
	if Enabled() {
		sentry.Flush(flushTimeout)
	}
}

// CaptureException reports an error that ends the process or a worker. It
// does nothing while reporting is off.
func CaptureException(err error) {
	if err != nil && Enabled() {
		sentry.CaptureException(err)
	}
}

// Guard reports a panic and lets it go on. Defer it, directly, first thing in
// main and in every goroutine that runs long: a panic there ends the process,
// and without Guard Sentry would never hear of it.
//
//	defer telemetry.Guard()
func Guard() {
	if value := recover(); value != nil {
		if Enabled() {
			sentry.CurrentHub().Recover(value)
			sentry.Flush(flushTimeout)
		}
		panic(value)
	}
}
