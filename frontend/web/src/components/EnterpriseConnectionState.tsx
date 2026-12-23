import { useT } from '../i18n';
import { Said } from './Skeleton';
import { useDateFormat } from './SpaceParts';

/** Whether an identity provider is connected, which one, and until when this browser is verified with it. */
export function ConnectionState({ issuer, verifiedUntil }: { issuer?: string; verifiedUntil?: string }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  if (!issuer) return <p className="ds-soft">{t('enterpriseIdentity.empty')}</p>;
  return (
    <div className="ds-stack ds-stack-s">
      <p className="ds-any">{t('enterpriseIdentity.provider')} <code><Said>{issuer}</Said></code></p>
      <p className="ds-small"><Said>{verifiedUntil ? <>{t('enterpriseIdentity.verified')} <time dateTime={verifiedUntil}>{dateTime(verifiedUntil)}</time></> : t('enterpriseIdentity.unverified')}</Said></p>
    </div>
  );
}
