import type { ReactNode } from 'react';
import { useT } from '../i18n';
import { Line, Read } from './Skeleton';

/** In the place of the plans while their page, and then what it shows, is read: the next payment and one subscription. */
export function BillingWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  if (children) return <>{children}</>;
  return <Read page pending className="bill" shape={<>
    <section className="bill-total">
      <div><h2 className="ds-lbl">{t('billing.nextTitle')}</h2><p className="bill-due"><Line w="auto">$48</Line></p><p><Line>January 14, 2027</Line></p></div>
      <div><h3 className="ds-lbl">{t('billing.nextFor')}</h3><p><Line>{`Acme Labs: ${t('pricing.name_pro')}`}</Line></p><p className="ds-meta"><Line>{`${t('billing.count_seats', { count: 6 })} · ${t('billing.interval_monthly')}`}</Line></p></div>
      <div><h3 className="ds-lbl">{t('billing.nextWith')}</h3><p><Line>PayPal</Line></p></div>
      <div><h3 className="ds-lbl">{t('billing.nextReceipts')}</h3><p>{t('billing.nextReceiptsBody')}</p></div>
    </section>
    <section className="bill-space">
      <header><p className="ds-meta"><Line>{`${t('billing.kind_organization')} · acme-labs`}</Line></p><h2><Line>{`Acme Labs: ${t('pricing.name_pro')}`}</Line></h2><p className="ds-row ds-small"><span className="ds-b">{t('billing.status_ACTIVE')}</span><Line>{t('billing.interval_monthly')}</Line></p></header>
      <p className="bill-sum"><b><Line>{t('billing.nextBilling', { date: 'January 14, 2027' })}</Line></b><span className="ds-mono"><Line>6 × $8.00 = $48.00</Line></span></p>
      <div className="bill-row"><h3>{t('billing.seats')}</h3><div><p><Line>{t('billing.count_seats', { count: 6 })}</Line></p></div></div>
      <div className="bill-row"><h3>{t('billing.storage')}</h3><div><div className="bill-storage"><p><Line>21.4 GiB / 60 GiB</Line></p><div className="ds-meter" /></div></div></div>
    </section>
  </>} />;
}
