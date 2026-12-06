import assert from 'node:assert/strict';
import { analyticsConfig, startAnalytics } from '../src/telemetry/analytics';

// Both the key and the host are needed; either missing, analytics is off.
assert.equal(analyticsConfig({}), null);
assert.equal(analyticsConfig({ VITE_POSTHOG_KEY: 'phc_example' }), null);
assert.equal(analyticsConfig({ VITE_POSTHOG_HOST: 'https://us.i.posthog.com' }), null);
assert.equal(analyticsConfig({ VITE_POSTHOG_KEY: '  ', VITE_POSTHOG_HOST: 'https://us.i.posthog.com' }), null);
assert.equal(analyticsConfig({ VITE_POSTHOG_KEY: 'phc_example', VITE_POSTHOG_HOST: '' }), null);

assert.deepEqual(analyticsConfig({ VITE_POSTHOG_KEY: ' phc_example ', VITE_POSTHOG_HOST: ' https://eu.i.posthog.com/ ' }), { key: 'phc_example', host: 'https://eu.i.posthog.com' });
// The host is an origin: https, or http on this machine.
assert.deepEqual(analyticsConfig({ VITE_POSTHOG_KEY: 'k', VITE_POSTHOG_HOST: 'http://127.0.0.1:8000' }), { key: 'k', host: 'http://127.0.0.1:8000' });
assert.deepEqual(analyticsConfig({ VITE_POSTHOG_KEY: 'k', VITE_POSTHOG_HOST: 'http://localhost:8000' }), { key: 'k', host: 'http://localhost:8000' });
for (const host of [
  'http://us.i.posthog.com',
  'https://us.i.posthog.com/ingest',
  'https://us.i.posthog.com/?x=1',
  'https://us.i.posthog.com/#x',
  'https://user:pass@us.i.posthog.com',
  'us.i.posthog.com',
  'ftp://us.i.posthog.com',
  'not a url',
]) {
  assert.equal(analyticsConfig({ VITE_POSTHOG_KEY: 'k', VITE_POSTHOG_HOST: host }), null, `${host} is not a host`);
}

// With no key and host in the build, starting does nothing and never throws (the test build defines no env).
assert.doesNotThrow(() => startAnalytics());
console.log('analytics config: ok');
