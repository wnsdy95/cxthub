import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { AUDIT_ACTIONS, auditActionLabel } from '../src/accountText';
import { AUDIT_SINK_REASONS, auditSinkReason } from '../src/enterpriseAuditSink';
import { translate, type MsgKey, type Vars } from '../src/i18n';

// Every action the server can write into the audit log of an organization or an enterprise has a text in both
// languages. The actions are read from the server's source, so one that is added there without a text fails here.

// The frontend's own export holds no backend/: there these checks are skipped, and the monorepo's run makes them.
const backend = resolve(process.cwd(), '../../backend/internal');
const noBackend = existsSync(backend) ? false : 'backend/ is not part of the component export';

function goSource(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = resolve(directory, entry.name);
    if (entry.isDirectory()) return goSource(path);
    return entry.name.endsWith('.go') && !entry.name.endsWith('_test.go') ? [readFileSync(path, 'utf8')] : [];
  });
}

const JOIN_ENDS = ['requested', 'accepted', 'declined', 'cancelled'].map((end) => `join.${end}`);
/** Names the server puts together: the part that is written out, and every end it can have. */
const BUILT: Record<string, string[]> = {
  'enterprise.access_policy.': ['sso_denied', 'mfa_denied'],
  'enterprise.group.mapping_': ['created', 'removed'],
  'enterprise.organization.': JOIN_ENDS,
  'enterprise.organization.joined_as_': ['member', 'owner'],
  'enterprise.saml.signing.': ['prepare', 'activate', 'cancel', 'rollback', 'retire'],
  'github.': ['disconnect', 'refresh', 'bind', 'unbind', 'map-team', 'unmap-team'],
  'invitation.': ['created', 'accept', 'decline', 'revoke', 'resend'],
  'organization.enterprise.': JOIN_ENDS,
  'organization.group_mapping.': ['created', 'removed'],
  'organization.member.': ['updated', 'removed'],
  'team.member.': ['updated', 'removed'],
};
/** Written as a kind of space and one of these (auditDeletion). */
const DELETION_ENDS = ['restored', 'deleted_for_good', 'holds_released'];
/** Names of the same form that are no entry of a log: a website, the end of a name above, the line of a test batch. */
const NO_ENTRY = ['github.com', 'join.requested', 'enterprise.audit_sink.test'];
const NAME = /"((?:organization|repository|team|enterprise|invitation|join|github|anchored_[a-z]+|branch_ledger|collector|context|remote_git|worktrees)\.[a-z_.-]*)"(\s*\+)?/g;

const says = (locale: 'en' | 'ko', action: string) => auditActionLabel((key: MsgKey, vars?: Vars) => translate(locale, key, vars), action);

test('every audit action the server can write has a text in both languages', { skip: noBackend }, () => {
  const written = new Set<string>();
  const files = goSource(backend);
  for (const source of files) {
    for (const [, name, built] of source.matchAll(NAME)) {
      if (!built) { if (!NO_ENTRY.includes(name)) written.add(name); continue; }
      if (name === 'join.') continue; // The end of the two names of a join, above.
      assert.ok(BUILT[name], `the server puts together names that start with ${name}: say here how they end`);
      for (const end of BUILT[name]) written.add(name + end);
    }
    // A write of a repository names its action here, whatever the first word is.
    for (const [, name] of source.matchAll(/auditOperation\(ctx, "([^"]+)"/g)) written.add(name);
    for (const [, end] of source.matchAll(/\.auditDeletion\([^"\n]*"([a-z_]+)"/g)) {
      assert.ok(DELETION_ENDS.includes(end), `a deletion's entry can end with ${end}: say so here`);
      for (const kind of ['repository', 'organization', 'enterprise']) written.add(`${kind}.${end}`);
    }
  }
  assert.ok(written.size > 140, `only ${written.size} actions were found: the server names them in another way now`);
  const raw = [...written].filter((action) => says('en', action) === action || says('ko', action) === action);
  assert.deepEqual(raw, [], 'these actions would be shown as the server writes them');
  const gone = AUDIT_ACTIONS.filter((action) => !written.has(action));
  assert.deepEqual(gone, [], 'the server writes none of these any more');
});

test('every reason for a batch that was not taken is a sentence, and an unknown code is not shown', () => {
  for (const locale of ['en', 'ko'] as const) {
    const t = (key: MsgKey, vars?: Vars) => translate(locale, key, vars);
    for (const reason of [...AUDIT_SINK_REASONS, 'something_new', undefined]) {
      const text = auditSinkReason(t, reason, 503);
      assert.doesNotMatch(text, /_|enterpriseAuditSink|\{/, `${locale} ${reason}`);
    }
    assert.match(auditSinkReason(t, 'http_error', 503), /503/);
  }
});

test('the reasons are the ones the server gives', { skip: noBackend }, () => {
  const app = readFileSync(resolve(backend, 'app/enterprise_audit_sink.go'), 'utf8');
  const deliver = app.slice(app.indexOf('func deliverAuditBatch'), app.indexOf('\n}\n', app.indexOf('func deliverAuditBatch')));
  const sender = readFileSync(resolve(backend, 'adapters/webhookdelivery/audit_sink.go'), 'utf8');
  const given = [...deliver.matchAll(/(?:, |return )"([a-z]+_[a-z_]+)"/g), ...sender.matchAll(/Reason: "([a-z_]+)"/g)].map(([, reason]) => reason);
  assert.deepEqual([...new Set(given)].sort(), [...AUDIT_SINK_REASONS].sort());
});
