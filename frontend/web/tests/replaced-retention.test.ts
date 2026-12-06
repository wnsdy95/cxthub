import assert from 'node:assert/strict';
import { MAX_RETENTION_DAYS, parseRetentionDays, retentionDaysText, retentionShortens } from '../src/retention';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

// An empty field keeps replaced session reports with no time limit; otherwise the period is a whole number of days
// from 1 to 3650, as the server takes it.
assert.equal(MAX_RETENTION_DAYS, 3650);
assert.equal(parseRetentionDays(''), 0);
assert.equal(parseRetentionDays('   '), 0);
assert.equal(parseRetentionDays('1'), 1);
assert.equal(parseRetentionDays(' 30 '), 30);
assert.equal(parseRetentionDays('3650'), 3650);
for (const invalid of ['0', '3651', '-1', '1.5', '1e3', 'ten', '30 days']) {
  assert.equal(parseRetentionDays(invalid), null, invalid);
}
assert.equal(retentionDaysText(undefined), '');
assert.equal(retentionDaysText(0), '');
assert.equal(retentionDaysText(45), '45');

// Saving asks first when it can delete kept reports: a period set where there was none, or a shorter one.
assert.equal(retentionShortens(0, 30), true);
assert.equal(retentionShortens(30, 10), true);
assert.equal(retentionShortens(30, 30), false);
assert.equal(retentionShortens(30, 60), false);
assert.equal(retentionShortens(30, 0), false);
assert.equal(retentionShortens(0, 0), false);

// Both languages explain the setting, and the error names the limit.
for (const locale of [en, ko]) {
  const settings = locale.settings as Record<string, string>;
  for (const key of ['replacedRetention', 'replacedRetentionHint', 'replacedRetentionNone', 'replacedRetentionInvalid', 'replacedRetentionConfirm']) {
    assert.ok(settings[key], key);
  }
  assert.ok(settings.replacedRetentionInvalid.includes('{max}'));
  assert.ok(settings.replacedRetentionConfirm.includes('{days}'));
}
console.log('replaced report retention: empty keeps with no time limit, else 1 to 3650 days');
