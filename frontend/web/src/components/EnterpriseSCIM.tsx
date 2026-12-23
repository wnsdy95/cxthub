import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { spaceRoleLabel } from '../accountText';
import { trackedOutcome } from '../telemetry/events';
import { SCIM_ACTIVE_TOKENS, scimActiveTokens, scimRemainingAccess } from '../enterpriseSCIM';
import { AskRow } from './AskRow';
import { CopyField, Details, Field, Section } from './Form';
import { ShownOnce } from './ShownOnce';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Line, Read, Word } from './Skeleton';
import { WideTable } from './WideTable';

/**
 * SCIM provisioning of an enterprise, in its settings. Owners create and revoke the
 * identity provider's tokens; owners and admins see the provisioned identities and
 * whether an account is linked. A new token is shown once, in component memory only.
 */
export function EnterpriseSCIM({ id, owner }: { id: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient(); const { dateTime } = useDateFormat();
 const key = ['enterpriseSCIM', id];
 const view = useQuery({ queryKey: key, queryFn: () => api.enterpriseSCIM(id) });
 // Before the first token: whom GitHub teams gave access already, and what a token changes for them.
 const groups = useQuery({ queryKey: ['enterpriseGroups', id], queryFn: () => api.enterpriseGroups(id) });
 const [name, setName] = useState('');
 const [secret, setSecret] = useState('');
 const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: key }), qc.invalidateQueries({ queryKey: ['enterpriseAudit', id] })]);
 const create = useMutation({ mutationFn: () => api.createEnterpriseSCIMToken(id, name.trim()), onSuccess: (created) => { setSecret(created.token); setName(''); }, ...trackedOutcome('enterprise_setting_changed', { setting: 'scim', action: 'configured' }, refresh) });
 const revoke = useMutation({ mutationFn: (token: string) => api.revokeEnterpriseSCIMToken(id, token), ...trackedOutcome('enterprise_setting_changed', { setting: 'scim', action: 'revoked' }, refresh) });
 const data = view.data;
 const busy = create.isPending || revoke.isPending;
 const error = create.error || revoke.error || view.error;
 if (data && !data.available) return <Section anchor="scim" title={t('enterpriseSCIM.title')}><p className="ds-soft">{t('enterpriseSCIM.unavailable')}</p></Section>;
 const full = scimActiveTokens(data) >= SCIM_ACTIVE_TOKENS;
 const people = t('enterpriseSCIM.identities', { count: String(data?.total ?? 12) });
 const head = <thead><tr><th scope="col">{t('enterpriseSCIM.userName')}</th><th scope="col">{t('enterpriseSCIM.state')}</th><th scope="col">{t('enterpriseSCIM.account')}</th><th scope="col">{t('enterpriseSCIM.updated')}</th></tr></thead>;
 return <Section anchor="scim" title={t('enterpriseSCIM.title')} lead={t('enterpriseSCIM.note')} className="enterprise-scim"><div className="ds-stack ds-stack-l ds-wide">
  <Details title={t('enterpriseSCIM.details')}><p>{t('enterpriseSCIM.detailsLink')}</p><p>{t('enterpriseSCIM.detailsKept')}</p></Details>
  <Read pending={view.isPending} shape={<div className="ds-form"><CopyField label={t('enterpriseSCIM.baseURL')} value="" /><CopyField label={t('enterpriseSCIM.joinURL')} value="" hint={t('enterpriseSCIM.joinNote')} /></div>}>{(data?.base_url || data?.join_url) && <div className="ds-form">
   {data.base_url && <CopyField label={t('enterpriseSCIM.baseURL')} value={data.base_url} />}
   {data.join_url && <CopyField label={t('enterpriseSCIM.joinURL')} value={data.join_url} hint={t('enterpriseSCIM.joinNote')} />}
  </div>}</Read>
  <div className="ds-stack ds-wide">
  <h3>{t('enterpriseSCIM.tokens')}</h3>
  <Read keep pending={view.isPending} shape={<RowsShape name="Okta" badge={t('enterpriseSCIM.active')} lines={[`${t('enterpriseSCIM.created')} Dec 22, 2026 · ${t('enterpriseSCIM.neverUsed')}`]} acts={owner && <ButtonShape>{t('enterpriseSCIM.revoke')}</ButtonShape>} />}>{data && data.tokens.length === 0 && <p className="ds-soft">{t('enterpriseSCIM.noTokens')}</p>}
  {Boolean(data?.tokens.length) && <ul className="ds-rows">{data!.tokens.map((token) => {
   const about = <div>
    <p className="ds-row"><span className="ds-name">{token.name}</span><span className={`ds-b${token.revoked_at ? '' : ' ds-b-ok'}`}>{t(token.revoked_at ? 'enterpriseSCIM.revoked' : 'enterpriseSCIM.active')}</span></p>
    <p className="ds-meta">{t('enterpriseSCIM.created')} <time dateTime={token.created_at}>{dateTime(token.created_at)}</time>{' · '}
     {token.last_used_at ? <>{t('enterpriseSCIM.lastUsed')} <time dateTime={token.last_used_at}>{dateTime(token.last_used_at)}</time></> : t('enterpriseSCIM.neverUsed')}
     {token.revoked_at && <>{' · '}{t('enterpriseSCIM.revokedAt')} <time dateTime={token.revoked_at}>{dateTime(token.revoked_at)}</time></>}</p>
   </div>;
   return owner && !token.revoked_at
    ? <AskRow key={token.id} action={t('enterpriseSCIM.revoke')} name={token.name} question={t('enterpriseSCIM.revokeConfirm', { name: token.name })} keep={t('settings.keepToken')} busy={busy} onDo={() => revoke.mutate(token.id)}>{about}</AskRow>
    : <li key={token.id}>{about}</li>;
  })}</ul>}</Read>
  {secret && <ShownOnce title={t('enterpriseSCIM.secret')} note={t('enterpriseSCIM.secretOnce')} done={t('enterpriseSCIM.secretSaved')} onDone={() => setSecret('')}><CopyField label={t('enterpriseSCIM.secret')} value={secret} /></ShownOnce>}
  {owner && data && groups.isPending && scimActiveTokens(data) === 0 && <Read pending shape={<p className="ds-small ds-read"><Line>{t('enterpriseSCIM.beforeToken')}</Line></p>} />}
  {owner && data && groups.data?.sources && scimActiveTokens(data) === 0 && <p className="ds-small ds-read">{groups.data.unprovisioned_total ? t('enterpriseSCIM.beforeTokenPeople', { count: String(groups.data.unprovisioned_total) }) : t('enterpriseSCIM.beforeToken')}</p>}
  {owner && <form className="ds-wide" onSubmit={(event) => { event.preventDefault(); create.mutate(); }}>
   <Field label={t('enterpriseSCIM.tokenName')} hint={full && t('enterpriseSCIM.full', { count: String(SCIM_ACTIVE_TOKENS) })}>{control => <div className="ds-with-btn">
    <input {...control} className="ds-input" value={name} onChange={(event) => setName(event.target.value)} maxLength={100} placeholder="Okta" required disabled={busy || full} />
    <button className="ds-btn" disabled={busy || full || !name.trim()}>{t('enterpriseSCIM.create')}</button>
   </div>}</Field>
  </form>}
  <ErrorText error={error} />
  </div>
  {!view.isError && <div className="ds-stack ds-wide">
  <h3>{data ? people : <Word>{people}</Word>}</h3>
  <Read pending={!data} shape={<WideTable name={people}><table className="ds-tbl enterprise-scim-identities">{head}<tbody>{[1, 2, 3].map((row) => <tr key={row}><th scope="row"><Line>alex@acme.example</Line></th><td><span className="ds-b">{t('enterpriseSCIM.state_linked')}</span></td><td><Line>@alex-park</Line></td><td><Line>Dec 22, 2026, 9:12 AM</Line></td></tr>)}</tbody></table></WideTable>}>{data && data.identities.length === 0 && <p className="ds-soft">{t('enterpriseSCIM.noIdentities')}</p>}
  {data && data.identities.length > 0 && <WideTable name={people}><table className="ds-tbl enterprise-scim-identities">
   <caption className="ds-vh">{people}</caption>
   {head}
   <tbody>{data.identities.map((identity) => <tr key={identity.id}>
    <th scope="row">{identity.user_name}{identity.display_name ? <span className="ds-soft"> · {identity.display_name}</span> : null}</th>
    <td><span className="ds-b">{t(`enterpriseSCIM.state_${identity.state}`)}</span>
     {(identity.remaining_access ?? []).map((entry) => { const { key: said, values } = scimRemainingAccess(entry); return <p className="ds-small" key={entry}>{t(said, 'role' in values ? { ...values, role: spaceRoleLabel(t, values.role).toLowerCase() } : values)}</p>; })}</td>
    <td>{identity.linked_user ? `@${identity.linked_user.username}` : t('enterpriseSCIM.notLinked')}</td>
    <td><time dateTime={identity.updated_at}>{dateTime(identity.updated_at)}</time></td>
   </tr>)}</tbody>
  </table></WideTable>}
  {data && data.total > data.identities.length && <p className="ds-meta">{t('enterpriseSCIM.more', { shown: String(data.identities.length), total: String(data.total) })}</p>}</Read>
  </div>}
 </div></Section>;
}
