import type { EnterpriseAccessRefusal } from '../api';
import { useT } from '../i18n';
import { useUiStore } from '../store';
import { AppLink } from './AppLink';
import { Note } from './Form';

/** Announces the last repository request an Enterprise's Require SSO policy refused, with the page to verify on. */
export function EnterpriseAccessBanner() {
 const refusal = useUiStore((state) => state.enterpriseAccess);
 const dismiss = useUiStore((state) => state.setEnterpriseAccess);
 return refusal ? <EnterpriseAccessNotice refusal={refusal} onDismiss={() => dismiss(null)} /> : null;
}

export function EnterpriseAccessNotice({ refusal, onDismiss }: { refusal: EnterpriseAccessRefusal; onDismiss: () => void }) {
 const t = useT();
 return <Note word={t('common.noAccess')} role="alert" className="enterprise-access-banner">
  <p>{t(refusal.reason === 'mfa' ? 'enterpriseAccess.refusedMFA' : 'enterpriseAccess.refusedSSO', { enterprise: refusal.enterprise })}</p>
  <div className="ds-row"><AppLink className="ds-btn ds-btn-s" href={refusal.verifyPath} onClick={onDismiss}>{t('enterpriseAccess.verify')}</AppLink>
  <button type="button" className="ds-btn ds-btn-s" onClick={onDismiss}>{t('enterpriseAccess.dismiss')}</button></div>
 </Note>;
}
