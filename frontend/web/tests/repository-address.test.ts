import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addressInUse, api, ApiError } from '../src/api';

// The web reaches a repository by the ID the server gave it, so a repository
// whose first address another repository took over stays reachable.
test('every request says its repository ID came from the server', async () => {
  const originalFetch = globalThis.fetch;
  const requests: [string, RequestInit][] = [];
  globalThis.fetch = async (url, options) => {
    requests.push([String(url), options!]);
    return new Response('{}');
  };
  try {
    await api.anchoredSessions(`sha256:${'a'.repeat(64)}`);
    await api.createRepository('api');
    await api.createRepository('api', true);
    await api.createOrganizationRepository('ent_1', 'api', true);
    assert.equal(requests.every(([, options]) => new Headers(options.headers).get('X-Cxt-Repo-Id-Source') === 'server'), true);
    const bodies = requests.slice(1).map(([, options]) => JSON.parse(String(options.body)));
    assert.deepEqual(bodies, [{ name: 'api' }, { name: 'api', take_over_address: true }, { name: 'api', take_over_address: true }]);
  } finally { globalThis.fetch = originalFetch; }
});

test('only the old address of a moved repository asks to take it over', () => {
  assert.equal(addressInUse(new ApiError('old address', 'repository_address_in_use', 409)), true);
  assert.equal(addressInUse(new ApiError('taken', 'conflict', 409)), false);
  assert.equal(addressInUse(new Error('repository_address_in_use')), false);
  assert.equal(addressInUse(undefined), false);
});
