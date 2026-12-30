import { useState } from 'react';
import { LEGAL_LINKS } from '../billing';
import { useLocale, useT } from '../i18n';
import { LEGAL_DOCUMENTS, LEGAL_PATHS, legalVars } from '../legal';
import { TERMS_NOTICE, closeTermsNotice, closedTermsNotice, termsChanges } from '../termsNotice';
import { AppLink } from './AppLink';

/** Tells people who are signed in about the changes of the terms (termsNotice.ts), the newest first. */
export function TermsNotice({ terms = LEGAL_LINKS.terms }: { terms?: string }) {
  const t = useT();
  const locale = useLocale();
  const [closed, setClosed] = useState(closedTermsNotice);
  const changes = termsChanges(terms, closed);
  if (!changes.length) return null;
  const vars = legalVars(t, locale);
  return (
    <section className="ds terms-notice" aria-labelledby="terms-notice-title">
      {changes.map(({ id, title, body }, at) => <p key={id}><b id={at ? undefined : 'terms-notice-title'}>{t(title, vars)}</b> {t(body)}</p>)}
      <p className="ds-row">
        <AppLink href={LEGAL_PATHS.terms}>{t('pricing.legalTerms')}</AppLink>
        <AppLink href={LEGAL_PATHS.refund}>{t('pricing.legalRefund')}</AppLink>
        <AppLink href={LEGAL_PATHS.privacy}>{t(LEGAL_DOCUMENTS.privacy.title)}</AppLink>
        <button type="button" className="ds-btn ds-btn-s" onClick={() => { closeTermsNotice(); setClosed(TERMS_NOTICE); }}>{t('legal.noticeClose')}</button>
      </p>
    </section>
  );
}
