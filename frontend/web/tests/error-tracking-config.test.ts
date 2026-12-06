import assert from 'node:assert/strict';
import { errorTrackingConfig, reportRenderError, startErrorTracking } from '../src/telemetry/errorTracking';

// Without a DSN, error tracking is off, whatever else is set.
assert.equal(errorTrackingConfig({}), null);
assert.equal(errorTrackingConfig({ VITE_SENTRY_DSN: '' }), null);
assert.equal(errorTrackingConfig({ VITE_SENTRY_DSN: '   ', VITE_SENTRY_ENVIRONMENT: 'production', VITE_SENTRY_RELEASE: 'abc' }), null);

const dsn = 'https://<key>@o<org>.ingest.us.sentry.io/<project>';
assert.deepEqual(errorTrackingConfig({ VITE_SENTRY_DSN: dsn }), { dsn, environment: 'development', release: undefined, tracesSampleRate: 1.0 });
assert.deepEqual(errorTrackingConfig({ VITE_SENTRY_DSN: ` ${dsn} `, VITE_SENTRY_ENVIRONMENT: 'production', VITE_SENTRY_RELEASE: 'abc1234' }),
  { dsn, environment: 'production', release: 'abc1234', tracesSampleRate: 0.1 });
assert.equal(errorTrackingConfig({ VITE_SENTRY_DSN: dsn, VITE_SENTRY_ENVIRONMENT: 'Production' })?.tracesSampleRate, 0.1);
assert.equal(errorTrackingConfig({ VITE_SENTRY_DSN: dsn, VITE_SENTRY_ENVIRONMENT: 'staging' })?.tracesSampleRate, 1.0);
assert.equal(errorTrackingConfig({ VITE_SENTRY_DSN: dsn, VITE_SENTRY_RELEASE: '  ' })?.release, undefined);

// With no DSN in the build, starting and reporting do nothing and never throw (the test build defines no env).
assert.doesNotThrow(() => startErrorTracking());
assert.doesNotThrow(() => reportRenderError(new Error('boom'), '\n    at Page'));
console.log('error tracking config: ok');
