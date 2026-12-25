import { useState } from 'react';
import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { invitePath } from '../route';
import { entryErrorMessage, isGone } from '../entryErrors';
import { invitedSomeoneElse, spaceRoleLabel } from '../accountText';
import type { CollaborationInvitation, OrganizationRole } from '../types';
import { AppLink } from './AppLink';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { Field, Note, Select } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';
import { LoadingNote } from './Skeleton';
import { trackedOutcome } from '../telemetry/events';

function useInvitationAction() {
 const qc = useQueryClient();
 return useMutation({ mutationFn: ({ id, action }: { id: string; action: 'accept' | 'decline' | 'revoke' | 'resend'; scope?: 'organization' | 'enterprise' }) => api.actOnCollaborationInvitation(id, action),
  ...trackedOutcome('invitation_changed', (v: { action: 'accept' | 'decline' | 'revoke' | 'resend'; scope?: 'organization' | 'enterprise' }) => v.scope ? { scope: v.scope, action: INVITATION_ACTIONS[v.action] } : null),
  onSuccess: async () => { await Promise.all(['invitations', 'invitation', 'organizations', 'enterprises', 'repositories', 'organization-members', 'enterpriseMembers', 'organization-audit', 'enterpriseAudit', 'publicNamespace'].map(key => qc.invalidateQueries({queryKey:[key]}))); },
  // A 409: the invitation was answered, cancelled or expired meanwhile. Read it again, so what is shown is what it is now.
  onError: async (error) => { if (isClosed(error)) await Promise.all(['invitations', 'invitation'].map(key => qc.invalidateQueries({queryKey:[key]}))); },
 });
}
/** The invitation actions as product analytics names them. */
const INVITATION_ACTIONS = { accept: 'accepted', decline: 'declined', revoke: 'cancelled', resend: 'resent' } as const;

/** The server's answer when an invitation is no longer open to the action asked. */
function isClosed(error: unknown): boolean {
 return error instanceof ApiError && error.status === 409;
}

export function InvitationManager({ kind, spaceId, owner }: { kind: 'organization' | 'enterprise'; spaceId: string; owner: boolean }) {
 const t = useT(); const qc = useQueryClient();
 const query = useQuery({queryKey:['invitations',kind,spaceId],queryFn:()=>api.listCollaborationInvitations(kind,spaceId)});
 const [recipient,setRecipient] = useState(''); const [role,setRole] = useState<OrganizationRole>('member');
 const create = useMutation({mutationFn:()=>api.createCollaborationInvitation(kind,spaceId,recipient,role),...trackedOutcome('invitation_changed',{scope:kind,action:'created'}),onSuccess:async()=>{setRecipient('');await qc.invalidateQueries({queryKey:['invitations',kind,spaceId]});}});
 const action = useInvitationAction();
 const [ask, sheet] = useAsk();
 // A 409: it was answered or cancelled a moment before. The list has been read again, so what became of it can be said.
 const closed = isClosed(action.error) ? query.data?.find(invite => invite.id === action.variables?.id) : undefined;
 const error = query.error ?? create.error ?? (closed ? null : action.error);
 return <section className="ds-stack ds-wide" aria-labelledby={`${kind}-invitations`}><h3 id={`${kind}-invitations`}>{t('invitations.title')}</h3>
  <p className="ds-meta ds-read">{t('invitations.note')}</p>
  <form className="ds-form" onSubmit={event=>{event.preventDefault();create.mutate();}}>
   <Field label={t('invitations.recipient')}>{control=><input {...control} className="ds-input" required maxLength={254} value={recipient} onChange={event=>setRecipient(event.target.value)} placeholder="alice@example.com" />}</Field>
   <Field label={t('invitations.role')} narrow>{control=><Select {...control} value={role} onChange={event=>setRole(event.target.value as OrganizationRole)}>{(owner ? ['member','admin','owner'] : ['member']).map(item=><option key={item} value={item}>{spaceRoleLabel(t,item)}</option>)}</Select>}</Field>
   <button className="ds-btn ds-btn-1" disabled={create.isPending || !recipient.trim()}>{t('invitations.create')}</button>
  </form>
  <ErrorText error={error} />
  {closed && <Failure message={closed.status === 'accepted' ? t('invitations.alreadyJoined', { email: closed.email }) : t('invitations.notOpen')} error={action.error} />}
  <p><button type="button" className="ds-btn ds-btn-s" onClick={()=>void Promise.all([query.refetch(), qc.invalidateQueries({queryKey: [kind === 'organization' ? 'organization-members' : 'enterpriseMembers', spaceId]})])} disabled={query.isFetching}>{t('invitations.refresh')}</button></p>
  {Boolean(query.data?.length) && <ul className="ds-rows">{query.data!.map(invite=><li key={invite.id}>
   <InvitationDescription invite={invite} audience="inviter" />
   <div className="ds-acts">
    {invite.status === 'pending' && <CopyInvitation invite={invite} />}
    {(invite.status === 'pending' || invite.status === 'expired') && (owner || invite.role === 'member') && <>
     <button type="button" className="ds-btn ds-btn-s" disabled={action.isPending} onClick={()=>action.mutate({id:invite.id,action:'resend',scope:kind})}>{t('invitations.resend')}<span className="ds-vh"> {invite.email}</span></button>
     <button type="button" className="ds-btn ds-btn-s" disabled={action.isPending} onClick={()=>ask({text:t('invitations.revokeConfirm',{email:invite.email}),action:t('invitations.revoke'),keep:t('invitations.revokeKeep'),run:()=>action.mutate({id:invite.id,action:'revoke',scope:kind})})}>{t('invitations.revoke')}<span className="ds-vh"> {invite.email}</span></button>
    </>}
   </div>
  </li>)}</ul>}
  {sheet}
 </section>;
}

/** The email line an inviter reads: whether the invitation email went out, in plain words. */
function emailStatus(t: ReturnType<typeof useT>, invite: CollaborationInvitation): string {
 const status = t(`invitations.email_${invite.email_status!}`);
 return !invite.email_enabled && ['queued','sending','retrying'].includes(invite.email_status!) ? `${status} · ${t('invitations.email_paused')}` : status;
}

/**
 * One invitation. The person invited reads what they are invited to and as what; the person who
 * invited reads whom they invited and whether the email went out.
 */
function InvitationDescription({invite, audience}:{invite:CollaborationInvitation; audience:'recipient'|'inviter'}) {
 const t=useT(); const { dateTime } = useDateFormat();
 const role = spaceRoleLabel(t, invite.role);
 const badge = <span className={`ds-b${STATUS_LEVEL[invite.status] ?? ''}`}>{t(`invitations.${invite.status}`)}</span>;
 const expires = invite.status === 'pending' && t('invitations.expires',{date:dateTime(invite.expires_at)});
 if (audience === 'recipient') {
  // Once answered, the invitation is no longer an invitation: say what it became.
  const line = invite.status === 'pending' ? 'invitations.inviteLine' : invite.status === 'accepted' ? 'invitations.joinedLine' : 'invitations.closedLine';
  return <div className="ds-stack ds-stack-s"><p className="ds-name">{t(line,{kind:t(`invitations.kind_${invite.kind}`),space:invite.space_name,role})}</p>{invite.status !== 'accepted' && <p className="ds-meta">{badge}{expires && <> {expires}</>}</p>}</div>;
 }
 return <div><p className="ds-row"><span className="ds-name">{invite.email}</span>{badge}</p>
  <p className="ds-meta">{role}{expires && <> · {expires}</>}</p>
  {/* Once it is closed there is no link to copy and nothing to send. */}
  {invite.status === 'pending' && invite.email_status && <p className="ds-meta invitation-email-status" title={invite.email_status === 'attention' ? invite.email_reason : undefined}>{emailStatus(t, invite)}</p>}</div>;
}
/** How an invitation's state is colored; the word is always there. */
const STATUS_LEVEL: Record<string, string> = { pending: ' ds-b-info', accepted: ' ds-b-ok', expired: ' ds-b-warn' };

function CopyInvitation({invite}:{invite:CollaborationInvitation}) {
 const t=useT(); const [state,setState]=useState<'idle'|'copied'|'failed'>('idle');
 return <><button type="button" className="ds-btn ds-btn-s" onClick={async()=>{try {await navigator.clipboard.writeText(new URL(invitePath(invite.id),location.origin).href);setState('copied');} catch {setState('failed');}}}>{t(state==='copied'?'invitations.copied':'invitations.copy')}<span className="ds-vh"> {invite.email}</span></button>{state==='failed' && <span className="ds-err" role="alert">{t('invitations.copyFailed')} <code className="ds-any">{new URL(invitePath(invite.id),location.origin).href}</code></span>}</>;
}
/** The signed-in person's invitations; the profile asks it as soon as it knows the page is the person's own. */
export const invitationInboxQuery = queryOptions({ queryKey: ['invitations', 'inbox'], queryFn: api.invitationInbox, refetchOnWindowFocus: true });
/** Invitations waiting for this person. Nothing is drawn when there are none. Each is answered on its own page. */
export function InvitationInbox() {
 const t=useT();
 const query=useQuery(invitationInboxQuery);
 if (!query.error && !query.data?.length) return null;
 return <section className="ds-stack ds-wide" aria-labelledby="invitation-inbox"><div className="ds-row ds-row-end"><h2 id="invitation-inbox">{t('invitations.inbox')}</h2><button type="button" className="ds-btn ds-btn-s" disabled={query.isFetching} onClick={()=>void query.refetch()}>{t('invitations.refresh')}</button></div>
  <ErrorText error={query.error} />
  {Boolean(query.data?.length) && <ul className="ds-rows">{query.data!.map(invite=><li key={invite.id}><InvitationDescription invite={invite} audience="recipient"/><div className="ds-acts"><AppLink className="ds-btn ds-btn-1 ds-btn-s" href={invitePath(invite.id)}>{t('invitations.view')}</AppLink></div></li>)}</ul>}
 </section>;
}
export function InvitationPage({id}:{id:string}) {
 const t=useT(); const me=useMe().data; const query=useQuery({queryKey:['invitation',id],queryFn:()=>api.getCollaborationInvitation(id)});
 const action=useInvitationAction(); const invite=query.data;
 const [ask, sheet] = useAsk();
 // After a 409 the invitation is read again (see useInvitationAction): Accept and Decline go, and the page says it
 // is closed unless it now reads as accepted, which says so itself.
 const closed = isClosed(action.error);
 const open = invite?.status === 'pending' && !closed;
 const error=query.error??(closed ? null : action.error);
 return <EntryCard title={t('invitations.title')}>
  {query.error && isGone(query.error) ? <Failure message={entryErrorMessage(query.error, 'invitation', t)} error={query.error} /> : <ErrorText error={error} />}
  {closed && invite?.status !== 'accepted' && <Failure message={`${t('invitations.notOpen')} ${t('invitations.askAgain')}`} error={action.error} />}
  {query.error && <><p className="ds-small ds-soft">{t('invitations.askAgain')}</p><AppLink className="ds-btn" href={me ? `/${encodeURIComponent(me.username)}` : '/'}>{t('common.home')}</AppLink></>}
  {query.isLoading && <LoadingNote />}
  {invite && <><InvitationDescription invite={invite} audience="recipient"/>
   {open && <p>{t(`invitations.pendingIntro_${invite.kind}`,{space:invite.space_name})}</p>}
   {open && me && invitedSomeoneElse(invite, me) && <Note level="warn" word={t('common.noteWord')}><p>{t('invitations.otherAccount',{me:me.email || `@${me.username}`,email:invite.email})}</p></Note>}
   {open && <div className="ds-two"><button type="button" className="ds-btn ds-btn-1" disabled={action.isPending} onClick={()=>action.mutate({id,action:'accept',scope:invite.kind})}>{t('invitations.accept')}</button><button type="button" className="ds-btn" disabled={action.isPending} onClick={() => ask({ text: t('invitations.declineConfirm',{space:invite.space_name}), action: t('invitations.decline'), keep: t('invitations.revokeKeep'), run: () => action.mutate({id,action:'decline',scope:invite.kind}) })}>{t('invitations.decline')}</button></div>}
   {invite.status==='accepted' && <><p role="status">{t('invitations.joined')}</p><AppLink className="ds-btn ds-btn-1" href={invite.space_path}>{t('invitations.open')}</AppLink></>}
  </>}
  {sheet}
 </EntryCard>;
}
