import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { accountPath } from '../route';
import { usageLabel, type RepositoryStorage } from '../billing';
import { AppLink } from './AppLink';
import { useDateFormat } from './SpaceParts';

/**
 * A repository's storage in its settings: what counts against its limit,
 * the limit and the plan it comes from, and whether the limit is the
 * repository's own (Free, Basic) or shared by its space's repositories (Pro,
 * or a plan the operator provisioned).
 */
export function RepositoryStorageUsage({ repositoryId }: { repositoryId: string }) {
  const t = useT();
  const usage = useQuery({ queryKey: ['repository-storage', repositoryId], queryFn: ({ signal }) => api.repositoryStorage(repositoryId, signal), retry: false });
  return <section className="settings-upload repository-storage" aria-label={t('repositoryStorage.title')}>
    <span className="label">{t('repositoryStorage.title')}</span>
    {usage.isPending ? <p className="hint" aria-live="polite">{t('repositoryStorage.loading')}</p>
      : usage.isError ? <p className="hint">{t('repositoryStorage.unavailable')}</p>
        : <RepositoryStorageView storage={usage.data} />}
  </section>;
}

const PLAN_NAMES = {
  free: 'storage.plan_free', basic: 'storage.plan_basic', pro: 'storage.plan_pro', team: 'storage.plan_team',
  enterprise: 'storage.plan_enterprise', enterprise_pool: 'storage.plan_enterprise_pool',
} as const;

export function RepositoryStorageView({ storage }: { storage: RepositoryStorage }) {
  const t = useT();
  const { date } = useDateFormat();
  const limited = storage.limit_bytes > 0;
  const planKey = PLAN_NAMES[storage.plan as keyof typeof PLAN_NAMES];
  const plan = planKey ? t(planKey) : '';
  const share = limited ? Math.min(1, storage.current_bytes / storage.limit_bytes) : 0;
  const shared = storage.scope === 'space';
  return <div className={`repository-storage-usage ${storage.state}`}>
    <p className="repository-storage-line">
      <strong>{limited
        ? t('repositoryStorage.used', { used: usageLabel(storage.current_bytes), limit: usageLabel(storage.limit_bytes) })
        : t('repositoryStorage.usedNoLimit', { used: usageLabel(storage.current_bytes) })}</strong>
      {plan && <> · {t('repositoryStorage.plan', { plan })}</>}
    </p>
    {limited && <div className="billing-bar" role="meter" aria-valuemin={0} aria-valuemax={storage.limit_bytes}
      aria-valuenow={Math.min(storage.current_bytes, storage.limit_bytes)} aria-label={t('repositoryStorage.title')}>
      <span style={{ width: `${Math.round(share * 1000) / 10}%` }} />
    </div>}
    <p className="hint">{storage.scope === 'repository' ? t('repositoryStorage.own')
      : shared ? t('repositoryStorage.shared', { repository: usageLabel(storage.repository_bytes) })
        : storage.plan === 'enterprise' ? t('repositoryStorage.enterprise') : t('repositoryStorage.none')}</p>
    {limited && storage.state === 'metering' && <p className="hint">{t('repositoryStorage.metering')}</p>}
    {storage.state === 'warning' && <p className="hint">{t('repositoryStorage.warning')}</p>}
    {storage.grace_until && storage.grace_limit_bytes
      ? <p className="hint">{t('repositoryStorage.grace', { date: date(storage.grace_until), limit: usageLabel(storage.grace_limit_bytes) })}</p> : null}
    {storage.state === 'read_only' && <p className="warn-red">{t(shared ? 'repositoryStorage.fullSpace' : 'repositoryStorage.full')}</p>}
    {(storage.plan === 'free' || storage.plan === 'basic' || storage.plan === 'pro') && <p className="hint">
      {t(storage.plan === 'free' ? 'repositoryStorage.moreFree' : storage.plan === 'basic' ? 'repositoryStorage.moreBasic' : 'repositoryStorage.morePro')}{' '}
      <AppLink href={accountPath('billing')}>{t('billing.title')}</AppLink>
    </p>}
  </div>;
}

/**
 * The notice on a repository's page, to its owners, while the repository (or
 * the space whose limit it shares) is past its limit: during its grace, until
 * when it still takes uploads and up to how much; after it, that it takes no
 * new upload until it holds less. Nothing otherwise.
 */
export function RepositoryStorageBanner({ repositoryId }: { repositoryId: string }) {
  const usage = useQuery({ queryKey: ['repository-storage', repositoryId], queryFn: ({ signal }) => api.repositoryStorage(repositoryId, signal), retry: false });
  return usage.data ? <RepositoryStorageNotice storage={usage.data} /> : null;
}

export function RepositoryStorageNotice({ storage }: { storage: RepositoryStorage }) {
  const t = useT();
  const { date } = useDateFormat();
  const inGrace = storage.state === 'grace' && storage.grace_until && storage.grace_limit_bytes;
  if (!inGrace && storage.state !== 'read_only') return null;
  const planKey = PLAN_NAMES[storage.plan as keyof typeof PLAN_NAMES];
  const vars = { used: usageLabel(storage.current_bytes), limit: usageLabel(storage.limit_bytes), plan: planKey ? t(planKey) : '' };
  const shared = storage.scope === 'space';
  return <div className={`storage-notice ${inGrace ? 'grace' : 'read_only'}`} role="status">
    <p>{inGrace
      ? t(shared ? 'repositoryStorage.noticeGraceSpace' : 'repositoryStorage.noticeGrace',
        { ...vars, date: date(storage.grace_until ?? undefined), grace: usageLabel(storage.grace_limit_bytes ?? 0) })
      : t(shared ? 'repositoryStorage.noticeFullSpace' : 'repositoryStorage.noticeFull', vars)}</p>
    <p className="hint">{t('repositoryStorage.noticeKept')} <AppLink href={accountPath('billing')}>{t('billing.title')}</AppLink></p>
  </div>;
}
