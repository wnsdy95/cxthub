import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError } from '../src/api';
import { errorText } from '../src/accountText';
import { formatAllowlist, networkRefusal, parseAllowlist, singleAddressNetwork } from '../src/enterpriseIPAllowlist';

test('the allowlist form reads one network per line, with an optional description', () => {
  assert.deepEqual(parseAllowlist('203.0.113.0/24 Head office\n\n  # a comment\n2001:db8::/32\r\n198.51.100.7  VPN  exit '), [
    { cidr: '203.0.113.0/24', label: 'Head office' },
    { cidr: '2001:db8::/32' },
    { cidr: '198.51.100.7', label: 'VPN exit' },
  ]);
  assert.deepEqual(parseAllowlist('  \n'), []);
  const entries = [{ cidr: '203.0.113.0/24', label: 'HQ' }, { cidr: '2001:db8::/32' }];
  assert.deepEqual(parseAllowlist(formatAllowlist(entries)), entries);
});

test('a single address becomes a /32 or /128 network', () => {
  assert.equal(singleAddressNetwork('203.0.113.7'), '203.0.113.7/32');
  assert.equal(singleAddressNetwork('2001:db8::7'), '2001:db8::7/128');
});

test('a refusal by an IP allowlist is told apart from other errors, with the address the server saw', () => {
  const refused = new ApiError("this repository's enterprise accepts connections only from its approved networks; your address 192.0.2.1 is not on its IP allowlist — connect from an approved network, or ask an enterprise owner to add it", 'enterprise_ip_not_allowed', 403);
  assert.deepEqual(networkRefusal(refused), { address: '192.0.2.1' });
  assert.deepEqual(networkRefusal(new ApiError('… your address unknown is not on its IP allowlist', 'enterprise_ip_not_allowed', 403)), { address: '' });
  assert.equal(networkRefusal(new ApiError('insufficient role permissions', 'forbidden', 403)), null);
  assert.equal(networkRefusal(new Error('enterprise_ip_not_allowed')), null);
  const t = (key: string, vars?: Record<string, string>) => `${key}${vars ? JSON.stringify(vars) : ''}`;
  assert.equal(errorText(t as never, refused), 'accountErrors.networkNotAllowed{"address":"192.0.2.1"}');
  assert.equal(errorText(t as never, new ApiError('no', 'forbidden', 403)), 'accountErrors.forbidden');
});
