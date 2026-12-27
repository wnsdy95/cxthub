import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { useEnterpriseRefresh } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { OIDCInput, OIDCView } from '../federation';
import { EnterpriseSAML } from './EnterpriseSAML';
import { EnterpriseCredentialAssurances } from './EnterpriseCredentialAssurances';
import { EnterpriseOwnerRecovery } from './EnterpriseOwnerRecovery';
import { EnterpriseAccessPolicy, useAskToVerifyAgain, useSsoAtStake } from './EnterpriseAccessPolicy';
import { ConnectionState } from './EnterpriseConnectionState';
import { CopyField, Field, SecretInput, Section, Select, useLeaveGuard } from './Form';
import { useAsk } from './Sheet';
import { ErrorText } from './SpaceParts';
import { Read, Said } from './Skeleton';

export function EnterpriseIdentity({ id, owner, admin = owner }: { id: string; owner: boolean; admin?: boolean }) {
 return <div className="ds-wide"><IdentityIntro /><OIDCIdentity id={id} owner={owner} /><EnterpriseSAML id={id} owner={owner} /><EnterpriseCredentialAssurances id={id} owner={owner} />{admin && <EnterpriseAccessPolicy key={`access-${id}`} id={id} owner={owner} />}{owner && <EnterpriseOwnerRecovery key={id} id={id} />}</div>;
}
/** What the Identity tab is for, said once above its parts. */
function IdentityIntro() {
 const t = useT();
 return <p className="ds-read enterprise-identity-intro">{t('enterpriseIdentity.intro')}</p>;
}
/** What the section holds while it is only a shape. */
const UNREAD: OIDCView = { available: true, configured: true, linked: false, callback_uri: '', connection: { enterprise_id: '', domain: '', issuer: 'https://id.acme.example', client_id: '', auth_method: 'client_secret_basic', revision: '' } };

function OIDCIdentity({ id, owner }: { id: string; owner: boolean }) {
 const t = useT();
 const key = ['enterpriseOIDC', id];
 const query = useQuery({ queryKey: key, queryFn: () => api.oidcView(id) });
 const refresh = useEnterpriseRefresh(id, key);
 const verify = useMutation({ mutationFn: () => api.oidcAuthorize(id), onSuccess: ({ url }) => { window.location.assign(url); } });
 const disable = useMutation({ mutationFn: (revision: string) => api.oidcDisable(id, revision), ...trackedOutcome('enterprise_setting_changed', { setting: 'oidc', action: 'disabled' }, refresh) });
 const [ask, sheet] = useAsk(); const { atStake } = useSsoAtStake(id, owner);
 const error = query.error || verify.error || disable.error;
 const view = query.data;
 return <Section title={t('enterpriseIdentity.title')}><div className="ds-stack ds-wide">
  <ErrorText error={error} />
  {view && !view.available && <p className="ds-soft">{t('enterpriseIdentity.unavailable')}</p>}
  <Read pending={query.isPending} shape={body(UNREAD)}>{view?.available && body(view)}</Read>
  {sheet}
 </div></Section>;

 function body(view: OIDCView) { return <>
   <ConnectionState issuer={view.configured ? view.connection?.issuer : undefined} verifiedUntil={view.verified_until} />
   {(view.configured || view.connection) && <div className="ds-row">
    {view.configured && <button type="button" className="ds-btn ds-btn-1" disabled={verify.isPending} onClick={() => verify.mutate()}>{t('enterpriseIdentity.verify')}</button>}
    {owner && view.connection && <button type="button" className="ds-btn" disabled={disable.isPending} onClick={() => ask({ text: t(atStake ? 'enterpriseIdentity.disableConfirmSso' : 'enterpriseIdentity.disableConfirm'), about: `${t('enterpriseIdentity.title')} \u00b7 ${view.connection!.issuer}`, action: t('enterpriseIdentity.disable'), keep: t('enterpriseIdentity.disableKeep'), run: () => disable.mutate(view.connection!.revision) })}>{t('enterpriseIdentity.disable')}</button>}
   </div>}
   {owner && <OIDCEditor key={view.connection?.revision ?? 'new'} id={id} view={view} onSaved={refresh} />}
  </>; }
}

function OIDCEditor({ id, view, onSaved }: { id: string; view: OIDCView; onSaved: () => Promise<unknown> }) {
 const t = useT();
 const [form, setForm] = useState<OIDCInput>({ domain: view.connection?.domain ?? '', issuer: view.connection?.issuer ?? '', client_id: view.connection?.client_id ?? '', client_secret: '', auth_method: view.connection?.auth_method ?? 'client_secret_basic', revision: view.connection?.revision ?? '' });
 const mutation = useMutation({ mutationFn: () => api.oidcConfigure(id, form), ...trackedOutcome('enterprise_setting_changed', { setting: 'oidc', action: 'configured' }), onSuccess: async () => { setForm((f) => ({ ...f, client_secret: '' })); await onSaved(); } });
 const stored = Boolean(view.connection); const [again, againSheet] = useAskToVerifyAgain(id, 'connection');
 const save = () => mutation.mutate();
 const leaving = useLeaveGuard(form.client_secret !== '' || (['domain', 'issuer', 'client_id'] as const).some((field) => form[field] !== (view.connection?.[field] ?? '')) || form.auth_method !== (view.connection?.auth_method ?? 'client_secret_basic'));
 return <details className="ds-stack-details"><summary>{t('enterpriseIdentity.configure')}</summary><form className="ds-form" onSubmit={(e) => { e.preventDefault(); if (stored) again(t('enterpriseIdentity.save'), save); else save(); }}>
  <p className="ds-small ds-read">{t('enterpriseIdentity.setupNote')}</p>
  <CopyField label={t('enterpriseIdentity.callback')} value={view.callback_uri} />
  {(['domain', 'issuer', 'client_id'] as const).map((field) => <Field key={field} label={t(`enterpriseIdentity.${field}`)}>{control => <input {...control} className="ds-input" type="text" autoComplete="off" spellCheck={false} value={form[field]} onChange={(e) => setForm({ ...form, [field]: e.target.value })} required maxLength={512} disabled={mutation.isPending} />}</Field>)}
  <Field label={t('enterpriseIdentity.client_secret')} hint={stored ? <Said>{t('enterpriseIdentity.secretAgain')}</Said> : undefined}>{control => <SecretInput {...control} name={t('enterpriseIdentity.client_secret')} autoComplete="new-password" value={form.client_secret} onChange={(e) => setForm({ ...form, client_secret: e.target.value })} required maxLength={4096} disabled={mutation.isPending} />}</Field>
  <Field label={t('enterpriseIdentity.method')}>{control => <Select {...control} value={form.auth_method} onChange={(e) => setForm({ ...form, auth_method: e.target.value as OIDCInput['auth_method'] })}><option value="client_secret_basic">client_secret_basic</option><option value="client_secret_post">client_secret_post</option></Select>}</Field>
  <button className="ds-btn ds-btn-1" disabled={mutation.isPending} aria-busy={mutation.isPending || undefined}>{t('enterpriseIdentity.save')}</button>
  <ErrorText error={mutation.error} />
  {leaving}{againSheet}
 </form></details>;
}
