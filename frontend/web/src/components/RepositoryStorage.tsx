import { useQuery } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useT } from '../i18n';
import { accountPath } from '../route';
import { usageLabel, type RepositoryStorage } from '../billing';
import { AppLink } from './AppLink';
import { Failure } from './Failure';
import { Note } from './Form';
import { Line, Read } from './Skeleton';
import { useDateFormat } from './SpaceParts';

/**
 * A repository's storage in its settings: what counts against its limit,
 * the limit and the plan it comes from, and whether the limit is the
 * repository's own (Free, Basic) or shared by its space's repositories (Pro,
 * or a plan the operator provisioned). A public repository is free, with
 * unlimited storage (fair use).
 */
export function RepositoryStorageUsage({ repositoryId, isPublic = false }: { repositoryId: string; isPublic?: boolean }) {
  const t = useT();
  const usage = useQuery({ queryKey: ['repository-storage', repositoryId], queryFn: ({ signal }) => api.repositoryStorage(repositoryId, signal), retry: false });
  return <div className="ds-stack ds-wide">
    {usage.isPending ? <Read pending shape={<><p><strong><Line>{t('repositoryStorage.used', { used: '4.1 GiB', limit: '10 GiB' })}</Line></strong></p>{!isPublic && <div className="ds-meter" />}<p className="ds-meta"><Line w="70%" /></p></>} />
      : usage.isError ? <RepositoryStorageError error={usage.error} retry={() => void usage.refetch()} />
        : <RepositoryStorageView storage={usage.data} isPublic={isPublic} />}
  </div>;
}

/** A server that reports no storage (503) says so; any other failure is a load that can be tried again. */
export function RepositoryStorageError({ error, retry }: { error: unknown; retry?: () => void }) {
  const t = useT();
  if (error instanceof ApiError && error.status === 503) return <p className="ds-soft">{t('repositoryStorage.unavailable')}</p>;
  return <Failure message={t('repositoryStorage.failed')} error={error} retry={retry} />;
}

const PLAN_NAMES = {
  free: 'storage.plan_free', basic: 'storage.plan_basic', pro: 'storage.plan_pro', team: 'storage.plan_team',
  enterprise: 'storage.plan_enterprise', enterprise_pool: 'storage.plan_enterprise_pool',
} as const;

export function RepositoryStorageView({ storage, isPublic = false }: { storage: RepositoryStorage; isPublic?: boolean }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const shared = storage.scope === 'space';
  // A repository's owner who may not read the space's storage is told only
  // that the limit is shared, the plan, the state and what the repository holds.
  const hidden = shared && !storage.space_visible;
  const limited = storage.limit_bytes > 0;
  const planKey = PLAN_NAMES[storage.plan as keyof typeof PLAN_NAMES];
  const plan = planKey ? t(planKey) : '';
  const share = limited ? Math.min(1, storage.current_bytes / storage.limit_bytes) : 0;
  const repository = usageLabel(storage.repository_bytes);
  return <div className="ds-stack ds-wide">
    <p>
      <strong>{hidden ? t('repositoryStorage.holds', { repository })
        : limited ? t('repositoryStorage.used', { used: usageLabel(storage.current_bytes), limit: usageLabel(storage.limit_bytes) })
          : t('repositoryStorage.usedNoLimit', { used: usageLabel(storage.current_bytes) })}</strong>
      {plan && <span className="ds-soft"> · {t('repositoryStorage.plan', { plan })}</span>}
    </p>
    {limited && <div className="ds-meter" role="meter" aria-valuemin={0} aria-valuemax={storage.limit_bytes}
      aria-valuenow={Math.min(storage.current_bytes, storage.limit_bytes)} aria-label={t('repositoryStorage.title')}
      aria-valuetext={t('repositoryStorage.used', { used: usageLabel(storage.current_bytes), limit: usageLabel(storage.limit_bytes) })}>
      <i style={{ width: `${Math.round(share * 1000) / 10}%` }} />
    </div>}
    <p className="ds-meta ds-read">{storage.scope === 'repository' ? t('repositoryStorage.own')
      : hidden ? t(storage.plan === 'enterprise' ? 'repositoryStorage.enterpriseHidden' : 'repositoryStorage.sharedHidden')
        : shared && storage.plan === 'enterprise' ? t('repositoryStorage.enterprise', { repository })
          : shared ? t('repositoryStorage.shared', { repository })
            : isPublic ? t('repositoryStorage.publicFree')
              : t('repositoryStorage.none')}</p>
    {limited && storage.state === 'metering' && <p>{t('repositoryStorage.metering')}</p>}
    {storage.state === 'warning' && <Note level="warn" word={t('repositoryStorage.nearWord')} role="status"><p>{t('repositoryStorage.warning')}</p></Note>}
    {storage.grace_until && storage.grace_limit_bytes
      ? <Note level="warn" word={t('repositoryStorage.graceWord')} role="status"><p>{t('repositoryStorage.grace', { date: dateTime(storage.grace_until), limit: usageLabel(storage.grace_limit_bytes) })}</p></Note>
      : hidden && storage.state === 'grace' ? <Note level="warn" word={t('repositoryStorage.graceWord')} role="status"><p>{t('repositoryStorage.graceHidden')}</p></Note> : null}
    {storage.state === 'read_only' && <Note level="warn" word={t('repositoryStorage.fullWord')} role="status"><p>{t(shared ? 'repositoryStorage.fullSpace' : 'repositoryStorage.full')}</p></Note>}
    {storage.can_upgrade && (storage.plan === 'free' || storage.plan === 'basic' || storage.plan === 'pro') && <p className="ds-small">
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
  const { dateTime } = useDateFormat();
  const shared = storage.scope === 'space';
  // An owner who may not read the space's storage is told that the space is
  // past its limit, not by how much, nor its limit or the grace's end.
  const hidden = shared && !storage.space_visible;
  const inGrace = storage.state === 'grace' && (hidden || (storage.grace_until && storage.grace_limit_bytes));
  if (!inGrace && storage.state !== 'read_only') return null;
  const planKey = PLAN_NAMES[storage.plan as keyof typeof PLAN_NAMES];
  const vars = { used: usageLabel(storage.current_bytes), limit: usageLabel(storage.limit_bytes), plan: planKey ? t(planKey) : '' };
  const text = hidden ? t(inGrace ? 'repositoryStorage.noticeGraceSpaceHidden' : 'repositoryStorage.noticeFullSpaceHidden')
    : inGrace ? t(shared ? 'repositoryStorage.noticeGraceSpace' : 'repositoryStorage.noticeGrace',
      { ...vars, date: dateTime(storage.grace_until ?? undefined), grace: usageLabel(storage.grace_limit_bytes ?? 0) })
      : t(shared ? 'repositoryStorage.noticeFullSpace' : 'repositoryStorage.noticeFull', vars);
  return <Note level="warn" word={t(inGrace ? 'repositoryStorage.graceWord' : 'repositoryStorage.fullWord')} role="status" className="storage-notice">
    <p>{text}</p>
    <p className="ds-small">{t(storage.can_upgrade ? 'repositoryStorage.noticeKept' : 'repositoryStorage.noticeKeptAsk')}
      {storage.can_upgrade && <>{' '}<AppLink href={accountPath('billing')}>{t('billing.title')}</AppLink></>}</p>
  </Note>;
}
