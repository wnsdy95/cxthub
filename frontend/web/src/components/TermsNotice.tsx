import { useState } from 'react';
import { LEGAL_LINKS } from '../billing';
import { useLocale, useT } from '../i18n';
import { DELETION_EFFECTIVE_DATE, LEGAL_PATHS, legalVars } from '../legal';
import { closeTermsNotice, closedTermsNotice, termsNoticeShown } from '../termsNotice';
import { AppLink } from './AppLink';

/** Tells people who are signed in about a change of the terms (termsNotice.ts). */
export function TermsNotice({ terms = LEGAL_LINKS.terms }: { terms?: string }) {
  const t = useT();
  const [locale] = useLocale();
  const [closed, setClosed] = useState(closedTermsNotice);
  if (!termsNoticeShown(terms, closed)) return null;
  const vars = legalVars(t, locale);
  return (
    <section className="terms-notice" aria-labelledby="terms-notice-title">
      <p><strong id="terms-notice-title">{t('legal.noticeTitle', vars)}</strong> {t('legal.noticeBody')}</p>
      <p className="terms-notice-actions">
        <AppLink href={LEGAL_PATHS.terms}>{t('pricing.legalTerms')}</AppLink>
        <AppLink href={LEGAL_PATHS.refund}>{t('pricing.legalRefund')}</AppLink>
        <button type="button" onClick={() => { closeTermsNotice(); setClosed(DELETION_EFFECTIVE_DATE); }}>{t('legal.noticeClose')}</button>
      </p>
    </section>
  );
}
