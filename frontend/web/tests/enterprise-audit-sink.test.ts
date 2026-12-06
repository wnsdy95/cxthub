import assert from 'node:assert/strict';
import { test } from 'node:test';
import { auditSinkNeedsHeaderValue, auditSinkOrigin, auditSinkPending } from '../src/enterpriseAuditSink';

test('the origin of an audit sink URL is its scheme, host and port beyond 443', () => {
  assert.equal(auditSinkOrigin('https://SIEM.example.test/services/collector?token=x'), 'https://siem.example.test');
  assert.equal(auditSinkOrigin('https://siem.example.test:443/a'), 'https://siem.example.test');
  assert.equal(auditSinkOrigin('https://siem.example.test:8443/a'), 'https://siem.example.test:8443');
  assert.equal(auditSinkOrigin('http://siem.example.test/a'), '');
  assert.equal(auditSinkOrigin('not a url'), '');
});

test('a kept header needs its value again when the endpoint leaves its origin', () => {
  const view = { configured: true, origin: 'https://siem.example.test', header_name: 'Authorization' };
  assert.equal(auditSinkNeedsHeaderValue(view, { url: '', header_name: 'Authorization' }), false);
  assert.equal(auditSinkNeedsHeaderValue(view, { url: 'https://siem.example.test/v2', header_name: 'Authorization' }), false);
  assert.equal(auditSinkNeedsHeaderValue(view, { url: 'https://attacker.example.net/intake', header_name: 'Authorization' }), true);
  assert.equal(auditSinkNeedsHeaderValue(view, { url: 'https://siem.example.test:8443/v2', header_name: 'Authorization' }), true);
  assert.equal(auditSinkNeedsHeaderValue(view, { url: 'https://attacker.example.net/intake', header_name: '' }), false);
  assert.equal(auditSinkNeedsHeaderValue({ configured: false }, { url: 'https://siem.example.test', header_name: 'Authorization' }), false);
});

test('the waiting count shows its bound', () => {
  assert.equal(auditSinkPending({ pending: 3 }), '3');
  assert.equal(auditSinkPending({ pending: 1000, pending_more: true }), '1000+');
});
