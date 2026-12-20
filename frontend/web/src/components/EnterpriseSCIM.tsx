import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { SCIM_ACTIVE_TOKENS, scimActiveTokens, scimRemainingAccess } from '../enterpriseSCIM';
import { useDateFormat } from './SpaceParts';

/**
 * SCIM provisioning of an enterprise, in its settings. Owners create and revoke the
 * identity provider's tokens; owners and admins see the provisioned identities and
 * whether an account is linked. A new token is shown once, in component memory only.
 */
export function EnterpriseSCIM({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['enterpriseSCIM', id];
 const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseSCIM(id) });
 const [name, setName] = useState('');
 const [secret, setSecret] = useState('');
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const create = useMutation({ mutationFn: () => api.createEnterpriseSCIMToken(id, name.trim()), onSuccess: (created) => { setSecret(created.token); setName(''); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'scim', action: 'configured' }, refresh) });
 const revoke = useMutation({ mutationFn: (token: string) => api.revokeEnterpriseSCIMToken(id, token), ...trackedOutcome('enterprise_setting_changed', { setting: 'scim', action: 'revoked' }, refresh) });
 const data = view.data;
 const busy = create.isPending || revoke.isPending;
 const error = create.error || revoke.error || view.error;
 if (data && !data.available) return <section className="management-policy" aria-label={t('enterpriseSCIM.title')}>
  <h2>{t('enterpriseSCIM.title')}</h2><p className="hint">{t('enterpriseSCIM.unavailable')}</p>
 </section>;
 const full = scimActiveTokens(data) >= SCIM_ACTIVE_TOKENS;
 return <section className="management-policy enterprise-scim" aria-label={t('enterpriseSCIM.title')}>
  <h2>{t('enterpriseSCIM.title')}</h2>
  <p className="hint">{t('enterpriseSCIM.note')}</p>
  {view.isPending && <p className="hint">{t('common.loading')}</p>}
  {data?.base_url && <label>{t('enterpriseSCIM.baseURL')}<input readOnly value={data.base_url} onFocus={(event) => event.currentTarget.select()} /></label>}
  {data?.join_url && <label>{t('enterpriseSCIM.joinURL')}<input readOnly value={data.join_url} onFocus={(event) => event.currentTarget.select()} /></label>}
  {data?.join_url && <p className="hint">{t('enterpriseSCIM.joinNote')}</p>}
  <h3>{t('enterpriseSCIM.tokens')}</h3>
  {data && data.tokens.length === 0 && <p className="hint">{t('enterpriseSCIM.noTokens')}</p>}
  {data?.tokens.map((token) => <article className="enterprise-domain-card" key={token.id}>
   <p><strong>{token.name}</strong> <span className="role">{t(token.revoked_at ? 'enterpriseSCIM.revoked' : 'enterpriseSCIM.active')}</span></p>
   <p className="hint">{t('enterpriseSCIM.created')} <time>{dateTime(token.created_at)}</time>{' · '}
    {token.last_used_at ? <>{t('enterpriseSCIM.lastUsed')} <time>{dateTime(token.last_used_at)}</time></> : t('enterpriseSCIM.neverUsed')}
    {token.revoked_at && <>{' · '}{t('enterpriseSCIM.revokedAt')} <time>{dateTime(token.revoked_at)}</time></>}</p>
   {owner && !token.revoked_at && <button type="button" className="ghost danger" disabled={busy}
    onClick={() => { if (window.confirm(t('enterpriseSCIM.revokeConfirm', { name: token.name }))) revoke.mutate(token.id); }}>{t('enterpriseSCIM.revoke')}</button>}
  </article>)}
  {secret && <div className="enterprise-domain-card" role="status">
   <p>{t('enterpriseSCIM.secretOnce')}</p>
   <label>{t('enterpriseSCIM.secret')}<input readOnly value={secret} onFocus={(event) => event.currentTarget.select()} /></label>
   <button type="button" className="ghost" onClick={() => setSecret('')}>{t('enterpriseSCIM.secretSaved')}</button>
  </div>}
  {owner && <form className="management-form" onSubmit={(event) => { event.preventDefault(); create.mutate(); }}>
   <label>{t('enterpriseSCIM.tokenName')}<input value={name} onChange={(event) => setName(event.target.value)} maxLength={100} placeholder="Okta" required disabled={busy || full} /></label>
   <button disabled={busy || full || !name.trim()}>{t('enterpriseSCIM.create')}</button>
   {full && <p className="hint">{t('enterpriseSCIM.full', { count: String(SCIM_ACTIVE_TOKENS) })}</p>}
  </form>}
  <h3>{t('enterpriseSCIM.identities', { count: String(data?.total ?? 0) })}</h3>
  {data && data.identities.length === 0 && <p className="hint">{t('enterpriseSCIM.noIdentities')}</p>}
  {data && data.identities.length > 0 && <table className="enterprise-scim-identities">
   <thead><tr><th scope="col">{t('enterpriseSCIM.userName')}</th><th scope="col">{t('enterpriseSCIM.state')}</th><th scope="col">{t('enterpriseSCIM.account')}</th><th scope="col">{t('enterpriseSCIM.updated')}</th></tr></thead>
   <tbody>{data.identities.map((identity) => <tr key={identity.id}>
    <td>{identity.user_name}{identity.display_name ? <span className="hint"> · {identity.display_name}</span> : null}</td>
    <td><span className="role">{t(`enterpriseSCIM.state_${identity.state}`)}</span>
     {(identity.remaining_access ?? []).map((entry) => { const item = scimRemainingAccess(entry); return <p className="warn-red" key={entry}>{t(item.key, item.values)}</p>; })}</td>
    <td>{identity.linked_user ? `@${identity.linked_user.username}` : t('enterpriseSCIM.notLinked')}</td>
    <td><time>{dateTime(identity.updated_at)}</time></td>
   </tr>)}</tbody>
  </table>}
  {data && data.total > data.identities.length && <p className="hint">{t('enterpriseSCIM.more', { shown: String(data.identities.length), total: String(data.total) })}</p>}
  {error && <p className="err" role="alert">{error.message}</p>}
 </section>;
}
