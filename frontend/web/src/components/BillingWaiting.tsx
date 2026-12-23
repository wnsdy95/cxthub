import type { ReactNode } from 'react';
import { useT } from '../i18n';

/** In the place of the plans while their page, and then what it shows, is read. */
export function BillingWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  return children ? <>{children}</> : <div aria-busy="true"><p role="status">{t('billing.loading')}</p><div className="ds-sk" aria-hidden="true"><i /><i /><i /></div></div>;
}
