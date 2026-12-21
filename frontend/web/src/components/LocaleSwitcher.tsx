// UI language switcher (ko/en). Immediate application + localStorage storage, sync to account (PATCH /me) if logged in.
import { useLocale, useT, type Locale } from '../i18n';
import { en } from '../i18n/locales/en';
import { ko } from '../i18n/locales/ko';
import { useMe, useUpdateMe } from '../hooks';
import { track } from '../telemetry/events';

export function LocaleSwitcher({ className }: { className?: string }) {
  const [locale, setLocale] = useLocale();
  const t = useT();
  const me = useMe().data;
  const updateMe = useUpdateMe();

  function change(next: Locale) {
    if (next === locale) return;
    track('locale_changed', { locale_to: next === 'ko' ? 'ko' : 'en', signed_in: !!me });
    setLocale(next); // Immediate application locally (including non-logged-in users)
    if (me) updateMe.mutate({ locale: next }); // Sync to account if logged in (local remains unchanged on failure)
  }

  return (
    <select
      className={className ? `locale-switch ${className}` : 'locale-switch'}
      value={locale}
      onChange={(e) => change(e.target.value as Locale)}
      aria-label={t('common.language')}
    >
      {/* Each language is named in itself, so a reader finds their own. */}
      <option value="ko" lang="ko">{ko.common.languageName}</option>
      <option value="en" lang="en">{en.common.languageName}</option>
    </select>
  );
}
