import { useState } from 'react';
import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { invitePath, navigate } from '../route';
import { entryErrorMessage, isGone } from '../entryErrors';
import { invitedSomeoneElse, spaceRoleLabel } from '../accountText';
import type { CollaborationInvitation, OrganizationRole } from '../types';
import { AppLink } from './AppLink';
import { ErrorText, LoadingNote, useDateFormat } from './SpaceParts';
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
 const error = query.error ?? create.error ?? action.error;
 return <section className="collaboration-invitations"><h3>{t('invitations.title')}</h3>
  <p className="hint">{t('invitations.note')}</p>
  <form className="management-form" onSubmit={event=>{event.preventDefault();create.mutate();}}>
   <label>{t('invitations.recipient')}<input required maxLength={254} value={recipient} onChange={event=>setRecipient(event.target.value)} placeholder="alice@example.com" /></label>
   <label>{t('invitations.role')}<select value={role} onChange={event=>setRole(event.target.value as OrganizationRole)}>{(owner ? ['member','admin','owner'] : ['member']).map(item=><option key={item} value={item}>{spaceRoleLabel(t,item)}</option>)}</select></label>
   <button disabled={create.isPending || !recipient.trim()}>{t('invitations.create')}</button>
  </form>
  <ErrorText error={error} />
  <button className="ghost mini" onClick={()=>void Promise.all([query.refetch(), qc.invalidateQueries({queryKey: [kind === 'organization' ? 'organization-members' : 'enterpriseMembers', spaceId]})])} disabled={query.isFetching}>{t('invitations.refresh')}</button>
  <ul className="management-rows">{query.data?.map(invite=><li key={invite.id}>
   <InvitationDescription invite={invite} audience="inviter" />
   {invite.status === 'pending' && <CopyInvitation invite={invite} />}
   {(invite.status === 'pending' || invite.status === 'expired') && (owner || invite.role === 'member') && <>
    <button className="ghost mini" disabled={action.isPending} onClick={()=>action.mutate({id:invite.id,action:'resend',scope:kind})}>{t('invitations.resend')}</button>
    <button className="ghost mini" disabled={action.isPending} onClick={()=>action.mutate({id:invite.id,action:'revoke',scope:kind})}>{t('invitations.revoke')}</button>
   </>}
  </li>)}</ul>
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
 const status = <>{t(`invitations.${invite.status}`)}{invite.status === 'pending' && <> · {t('invitations.expires',{date:dateTime(invite.expires_at)})}</>}</>;
 if (audience === 'recipient') {
  // Once answered, the invitation is no longer an invitation: say what it became.
  const line = invite.status === 'pending' ? 'invitations.inviteLine' : invite.status === 'accepted' ? 'invitations.joinedLine' : 'invitations.closedLine';
  return <span><strong>{t(line,{kind:t(`invitations.kind_${invite.kind}`),space:invite.space_name,role})}</strong>{invite.status !== 'accepted' && <small>{status}</small>}</span>;
 }
 return <span><strong>{invite.email}</strong> · {role}<small>{status}</small>{invite.email_status && <small className="invitation-email-status" title={invite.email_status === 'attention' ? invite.email_reason : undefined}>{emailStatus(t, invite)}</small>}</span>;
}
function CopyInvitation({invite}:{invite:CollaborationInvitation}) {
 const t=useT(); const [copied,setCopied]=useState(false); const [error,setError]=useState('');
 return <span><button className="ghost mini" onClick={async()=>{try {await navigator.clipboard.writeText(new URL(invitePath(invite.id),location.origin).href);setCopied(true);setError('');} catch(e) {setError(String(e));}}}>{t(copied?'invitations.copied':'invitations.copy')}</button>{error && <small role="alert">{error}</small>}</span>;
}
/** The signed-in person's invitations; the profile asks it as soon as it knows the page is the person's own. */
export const invitationInboxQuery = queryOptions({ queryKey: ['invitations', 'inbox'], queryFn: api.invitationInbox, refetchOnWindowFocus: true });
/** Invitations waiting for this person. Nothing is drawn when there are none. */
export function InvitationInbox() {
 const t=useT();
 const query=useQuery(invitationInboxQuery);
 if (!query.error && !query.data?.length) return null;
 return <section className="profile-section-block"><div className="profile-section-head"><h2 className="profile-section">{t('invitations.inbox')}</h2><button className="ghost mini" disabled={query.isFetching} onClick={()=>void query.refetch()}>{t('invitations.refresh')}</button></div>
  <ErrorText error={query.error} />
  <ul className="management-rows">{query.data?.map(invite=><li key={invite.id}><InvitationDescription invite={invite} audience="recipient"/><button onClick={()=>navigate(invitePath(invite.id))}>{t('invitations.view')}</button></li>)}</ul>
 </section>;
}
export function InvitationPage({id}:{id:string}) {
 const t=useT(); const me=useMe().data; const query=useQuery({queryKey:['invitation',id],queryFn:()=>api.getCollaborationInvitation(id)});
 const action=useInvitationAction(); const invite=query.data;
 // After a 409 the invitation is read again (see useInvitationAction): Accept and Decline go, and the page says it
 // is closed unless it now reads as accepted, which says so itself.
 const closed = isClosed(action.error);
 const open = invite?.status === 'pending' && !closed;
 const error=query.error??(closed ? null : action.error);
 const decline = () => { if (invite && confirm(t('invitations.declineConfirm',{space:invite.space_name}))) action.mutate({id,action:'decline',scope:invite.kind}); };
 return <main className="invitation-page"><h1>{t('invitations.title')}</h1>
  {query.error && isGone(query.error) ? <p className="err" role="alert">{entryErrorMessage(query.error, 'invitation', t)}</p> : <ErrorText error={error} />}
  {closed && invite?.status !== 'accepted' && <p className="err" role="alert">{t('invitations.notOpen')} {t('invitations.askAgain')}</p>}
  {query.error && <p className="invitation-next"><span className="hint">{t('invitations.askAgain')}</span> <AppLink className="account-secondary-button" href={me ? `/${encodeURIComponent(me.username)}` : '/'}>{t('common.home')}</AppLink></p>}
  {query.isLoading && <LoadingNote />}
  {invite && <><InvitationDescription invite={invite} audience="recipient"/>
   {open && <p>{t(`invitations.pendingIntro_${invite.kind}`,{space:invite.space_name})}</p>}
   {open && me && invitedSomeoneElse(invite, me) && <p className="warn-red">{t('invitations.otherAccount',{me:me.email || `@${me.username}`,email:invite.email})}</p>}
   {open && <div className="management-form"><button className="primary" disabled={action.isPending} onClick={()=>action.mutate({id,action:'accept',scope:invite?.kind})}>{t('invitations.accept')}</button><button className="ghost" disabled={action.isPending} onClick={decline}>{t('invitations.decline')}</button></div>}
   {invite.status==='accepted' && <p className="invitation-next" role="status"><span className="hint">{t('invitations.joined')}</span> <button onClick={()=>navigate(invite.space_path)}>{t('invitations.open')}</button></p>}
  </>}
 </main>;
}
