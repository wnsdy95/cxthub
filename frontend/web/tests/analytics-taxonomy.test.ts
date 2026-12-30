import assert from 'node:assert/strict';
import { firebaseErrorCategory } from '../src/auth';
import { ANALYTICS_EVENTS, AUTH_SOURCES, COPIED_COMMANDS, allowedValue, copiedCommand, copiedSetup, setAnalyticsSink } from '../src/telemetry/events';

// A Firebase sign-in error is reported by the category of its code, never the code or its message.
assert.equal(firebaseErrorCategory({ code: 'auth/popup-closed-by-user' }), 'cancelled');
assert.equal(firebaseErrorCategory({ code: 'auth/cancelled-popup-request' }), 'cancelled');
assert.equal(firebaseErrorCategory({ code: 'auth/invalid-credential' }), 'refused');
assert.equal(firebaseErrorCategory({ code: 'auth/popup-blocked' }), 'refused');
assert.equal(firebaseErrorCategory({ code: 'auth/network-request-failed' }), 'network');
assert.equal(firebaseErrorCategory({ code: 'auth/weak-password' }), 'client');
assert.equal(firebaseErrorCategory(new Error('alice@example.com')), 'unknown');

// The copy handlers count what was copied and whether the browser copied it, and nothing else.
const sent: [string, Record<string, unknown>][] = [];
setAnalyticsSink((event, properties) => sent.push([event, properties]));
copiedCommand('install_windows')('selected');
copiedSetup('github_setup_again')('copied');
setAnalyticsSink(null);
assert.deepEqual(sent, [
  ['command_copied', { command: 'install_windows', result: 'selected', locale: 'en' }],
  ['setup_command_copied', { surface: 'github_setup_again', result: 'copied', locale: 'en' }],
]);

// Every new value is one the scrubber lets through; anything else is dropped.
for (const command of COPIED_COMMANDS) assert.equal(allowedValue('command_copied', 'command', command), true);
for (const source of AUTH_SOURCES) assert.equal(allowedValue('auth_opened', 'source', source), true);
assert.equal(allowedValue('command_copied', 'command', 'cxt login secret-token'), false);
assert.equal(allowedValue('github_repository_paired', 'action', 'unpaired'), true);
assert.equal(allowedValue('plan_selected', 'plan', 'free'), true);
assert.equal(allowedValue('profile_changed', 'field', 'email'), false);
assert.equal(allowedValue('plan_selected', 'plan', 'gold'), false);
assert.deepEqual([allowedValue('trial_started', 'subject_type', 'space'), allowedValue('trial_started', 'plan', 'enterprise')], [true, false], 'an Enterprise plan is not tried');
assert.deepEqual([Object.keys(ANALYTICS_EVENTS.trial_started), Object.keys(ANALYTICS_EVENTS.trial_failed)], [['plan', 'subject_type'], ['plan', 'error_category']], 'no answer of the form is a property');
assert.equal('locale_changed' in ANALYTICS_EVENTS, false, 'there is no language to switch');
assert.ok('token_changed' in ANALYTICS_EVENTS && 'mcp_app_changed' in ANALYTICS_EVENTS);
console.log('analytics taxonomy: ok');
