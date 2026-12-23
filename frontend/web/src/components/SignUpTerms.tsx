// What signing up means, beside each way to do it: the terms, the age, and where the privacy policy is.
import { LEGAL_LINKS } from '../billing';
import { useT } from '../i18n';
import { LEGAL_PATHS, ownTermsPage } from '../legal';
import { OutMark } from './OutMark';

/**
 * Nothing in a build that does not publish this operator's terms. `provider`: beside the Google and GitHub buttons, with
 * which a first sign-in creates the account. The links open a new tab, so what was typed into the form stays.
 */
export function SignUpTerms({ provider = false, terms = LEGAL_LINKS.terms }: { provider?: boolean; terms?: string }) {
  const t = useT();
  if (!ownTermsPage(terms)) return null;
  return (
    <p className="ds-small">
      {t(provider ? 'auth.termsProvider' : 'auth.termsSignUp')}{' '}
      <a href={LEGAL_PATHS.terms} target="_blank" rel="noopener noreferrer">{t('pricing.legalTerms')} <OutMark /></a>
      {' · '}
      <a href={LEGAL_PATHS.privacy} target="_blank" rel="noopener noreferrer">{t('pricing.legalPrivacy')} <OutMark /></a>
    </p>
  );
}
