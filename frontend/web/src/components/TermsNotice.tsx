import { useState } from 'react';
import { LEGAL_LINKS } from '../billing';
import { useLocale, useT } from '../i18n';
import { LEGAL_DOCUMENTS, LEGAL_PATHS, legalVars } from '../legal';
import { TERMS_NOTICE, closeTermsNotice, closedTermsNotice, termsNoticeShown } from '../termsNotice';
import { AppLink } from './AppLink';

/** Tells people who are signed in about a change of the terms (termsNotice.ts). */
export function TermsNotice({ terms = LEGAL_LINKS.terms }: { terms?: string }) {
  const t = useT();
  const locale = useLocale();
  const [closed, setClosed] = useState(closedTermsNotice);
  const shown = termsNoticeShown(terms, closed);
  if (!shown) return null;
  const vars = legalVars(t, locale);
  return (
    <section className="ds terms-notice" aria-labelledby="terms-notice-title">
      <p><b id="terms-notice-title">{t('legal.noticeTitle', vars)}</b> {t('legal.noticeBody')}</p>
      <p className="ds-row">
        <AppLink href={LEGAL_PATHS.terms}>{t('pricing.legalTerms')}</AppLink>
        <AppLink href={LEGAL_PATHS.refund}>{t('pricing.legalRefund')}</AppLink>
        <AppLink href={LEGAL_PATHS.privacy}>{t(LEGAL_DOCUMENTS.privacy.title)}</AppLink>
        <button type="button" className="ds-btn ds-btn-s" onClick={() => { closeTermsNotice(); setClosed(TERMS_NOTICE); }}>{t('legal.noticeClose')}</button>
      </p>
    </section>
  );
}
