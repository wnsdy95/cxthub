import { useState } from 'react';
import { queryOptions, useMutation, useMutationState, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useMe, useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import { bytesLabel, GiB } from '../billing';
import { navigate, repositoryPath } from '../route';
import type { Repository, RepositoryTransfer } from '../types';
import { ErrorText, useDateFormat } from './SpaceParts';

export function RenameSpace({kind,id,slug}:{kind:'organization'|'enterprise';id:string;slug:string}) {
 const t=useT();const qc=useQueryClient();const [next,setNext]=useState(slug);const [confirmed,setConfirmed]=useState(false);
 const target=next.trim();const changed=target!==''&&target!==slug;
 const mutation=useMutation({mutationFn:()=>api.renameSpace(kind,id,slug,next),...trackedOutcome('space_renamed',{kind}),onSuccess:async result=>{await qc.invalidateQueries();navigate(result.path);}});
 return <section className="danger-zone"><h3>{t(`namespace.rename_${kind}`)}</h3><p className="hint">{t(`namespace.renameHint_${kind}`)}</p>
  <form className="management-form" onSubmit={event=>{event.preventDefault();mutation.mutate();}}>
   <label>{t('namespace.slug')}<input value={next} onChange={event=>{setNext(event.target.value);setConfirmed(false);}} pattern="[a-z0-9][a-z0-9-]*" maxLength={64} required /></label>
   {/* The confirmation names the new address, so it appears once there is one to name. */}
   {changed && <label className="check-row"><input type="checkbox" checked={confirmed} onChange={event=>setConfirmed(event.target.checked)} />{t('namespace.confirmRename',{slug,next:target})}</label>}
   <button disabled={!confirmed||!changed||mutation.isPending}>{t(`namespace.rename_${kind}`)}</button>
  </form><ErrorText error={mutation.error} />
 </section>;
}
const transferRequestKey = (repositoryId: string) => ['repository-transfer', repositoryId] as const;
/** The signed-in person's transfer requests: incoming ones to answer, outgoing ones to follow. */
export const repositoryTransfersQuery = queryOptions({ queryKey: ['repository-transfers'], queryFn: api.repositoryTransfers, refetchOnWindowFocus: true });
/** Both reads of transfer requests drawn again: the person's list and each repository's latest request. */
const refreshTransfers=(qc:QueryClient)=>Promise.all([qc.invalidateQueries({queryKey:repositoryTransfersQuery.queryKey}),qc.invalidateQueries({queryKey:['repository-transfer']})]);

/*
 * Sending a request and answering one are kept by the query client under these keys, not by the component that sent
 * them. A list drawn again while one is on its way (the person left the page and came back) still shows it waiting,
 * and a press before React has drawn the buttons disabled finds it there and sends nothing. Neither is ever sent again
 * by itself: accepting moves the repository and its storage in one transaction that can take minutes, and the page
 * waits for its answer however long that is.
 */
/** Asking a creator to take this repository. */
export const transferSendKey = (repositoryId: string) => ['repository-transfer-send', repositoryId] as const;
/** An answer to a transfer request: the destination accepts or declines it, the creator side cancels it. */
export type TransferAnswer = { id: string; action: 'accept' | 'decline' | 'cancel' };
/** Every answer, wherever it was given. One is sent at a time. */
export const transferAnswerKey = ['repository-transfer-answer'] as const;
/** Whether an answer is on its way. True as soon as `mutate` has been called, before anything is drawn. */
export const answerInFlight = (qc: QueryClient) => qc.isMutating({ mutationKey: transferAnswerKey }) > 0;

/**
 * Whether the server says the request was answered before this answer reached it: by an earlier answer from this
 * person whose response never came back (a reload, a dropped connection, a proxy that gave up on a long move), or by
 * another owner of the destination. Either way the request is finished, and so is this answer.
 */
export function answeredAlready(error: unknown): boolean {
 return error instanceof ApiError && error.status === 409 && /the transfer request was already answered/.test(error.message);
}

/** Sends an answer. `null` when the request had been answered already. */
export async function sendTransferAnswer({id,action}:TransferAnswer): Promise<Repository|RepositoryTransfer|null> {
 try { return action==='accept' ? await api.acceptRepositoryTransfer(id) : await api.answerRepositoryTransfer(id,action); }
 catch (error) { if (answeredAlready(error)) return null; throw error; }
}

/** Answering transfer requests, one at a time; `waiting` is the answer on its way, if any. */
function useTransferAnswer(answered:(result:Repository|RepositoryTransfer|null,answer:TransferAnswer)=>Promise<unknown>) {
 const qc=useQueryClient();
 const mutation=useMutation({mutationKey:transferAnswerKey,mutationFn:sendTransferAnswer,retry:false,onSuccess:answered,
  // A withdrawn request is not a transfer step, so it is not counted.
  ...trackedOutcome('repository_transferred',({action}:TransferAnswer)=>action==='cancel'?null:{to:'organization',action:action==='accept'?'accepted':'declined'}),
  // A request that can no longer be answered (it expired, say) leaves the list, and the error says why.
  onError:()=>refreshTransfers(qc)});
 const waiting=useMutationState({filters:{mutationKey:transferAnswerKey,status:'pending'},select:item=>item.state.variables as TransferAnswer})[0];
 const send=(answer:TransferAnswer)=>{if(!answerInFlight(qc))mutation.mutate(answer);};
 return {send,waiting,error:mutation.error};
}

/**
 * Asking another creator (a personal account or an organization) to take a
 * repository. Nothing moves until the destination accepts; while the request
 * is open the section shows it and lets the creator side withdraw it.
 */
export function TransferNamespace({repository}:{repository:Repository}) {
 const t=useT();const qc=useQueryClient();const me=useMe().data;const organizations=useOrganizations();const { date } = useDateFormat();
 const [destination,setDestination]=useState('');const [confirmed,setConfirmed]=useState(false);
 const source=organizations.data?.find(org=>org.namespace_id===repository.owner_namespace_id);
 const canTransfer=source?source.effective_role==='owner':me?.username===repository.owner_username;
 const current=useQuery({queryKey:transferRequestKey(repository.id),queryFn:()=>api.repositoryTransferRequest(repository.id),enabled:canTransfer});
 const refresh=async()=>{await qc.invalidateQueries({queryKey:transferRequestKey(repository.id)});await qc.invalidateQueries({queryKey:repositoryTransfersQuery.queryKey});};
 const sendKey=transferSendKey(repository.id);
 const request=useMutation({mutationKey:sendKey,mutationFn:(to:string)=>api.requestRepositoryTransfer(repository,to),retry:false,...trackedOutcome('repository_transferred',{to:'organization',action:'requested'}),onSuccess:async()=>{setDestination('');setConfirmed(false);await refresh();}});
 const sending=useMutationState({filters:{mutationKey:sendKey,status:'pending'}}).length>0;
 const send=()=>{if(qc.isMutating({mutationKey:sendKey})===0)request.mutate(destination.trim());};
 const cancel=useTransferAnswer(refresh);
 if(!canTransfer)return null;
 const latest=current.data?.request??null;
 const open=latest?.status==='pending'?latest:null;
 const target=destination.trim();
 // Suggestions only: any person or organization may be named.
 const choices=[...(me&&me.username!==repository.owner_username?[{slug:me.username,name:me.username}]:[]),...(organizations.data??[]).filter(org=>org.effective_role==='owner'&&org.namespace_id!==repository.owner_namespace_id)];
 const listId=`transfer-destinations-${repository.id}`;
 return <section className="danger-zone"><span className="warn-red-label">{t('namespace.transfer')}</span><p className="hint">{t('namespace.transferHint')}</p>
  {current.data?.repository_bytes!==undefined && <p className="hint">{t('namespace.sizeHint',{size:bytesLabel(current.data.repository_bytes)})}</p>}
  {open ? <div className="management-form" role="status" aria-busy={cancel.waiting?.id===open.id||undefined}>
   <p><strong>{t('namespace.pendingTitle',{destination:open.destination_slug})}</strong> <small>{t('namespace.pendingDetail',{date:date(open.expires_at)})}</small></p>
   {open.can_cancel && <button type="button" className="ghost" disabled={Boolean(cancel.waiting)} onClick={()=>cancel.send({id:open.id,action:'cancel'})}>{cancel.waiting?.id===open.id?t('namespace.cancelling'):t('namespace.cancelRequest')}</button>}
  </div> : <>
   {latest && latest.status!=='accepted' && <p className="hint" role="status">{t(`namespace.last_${latest.status as 'declined'|'cancelled'|'expired'}`,{destination:latest.destination_slug})}</p>}
   <div className="management-form" aria-busy={sending||undefined}>
    <label>{t('namespace.destination')}<input value={destination} list={listId} onChange={event=>{setDestination(event.target.value);setConfirmed(false);}} placeholder={t('namespace.destinationPlaceholder')} autoComplete="off" spellCheck={false} /></label>
    <datalist id={listId}>{choices.map(item=><option key={item.slug} value={item.slug}>{item.name}</option>)}</datalist>
    {target!=='' && <label className="check-row"><input type="checkbox" checked={confirmed} onChange={event=>setConfirmed(event.target.checked)}/>{t('namespace.confirmTransfer',{path:`${repository.owner_username}/${repository.slug}`,destination:target})}</label>}
    <button type="button" onClick={send} disabled={!target||!confirmed||sending}>{sending?t('namespace.sending'):t('namespace.sendRequest')}</button>
   </div>
  </>}
  <ErrorText error={request.error??cancel.error??current.error??organizations.error} />
 </section>;
}

/** One request as its recipient or its sender reads it. */
function TransferLine({transfer,audience}:{transfer:RepositoryTransfer;audience:'incoming'|'outgoing'}) {
 const t=useT();const { date } = useDateFormat();
 const path=`${transfer.source_slug}/${transfer.repository_slug}`;
 return <span><strong>{t(`namespace.line_${audience}`,{path,destination:transfer.destination_slug})}</strong>
  <small>{transfer.status==='pending'?t('namespace.expiresOn',{date:date(transfer.expires_at)}):t(`namespace.status_${transfer.status}`)}</small>
  {audience==='incoming' && transfer.status==='pending' && <TransferSize transfer={transfer}/>}</span>;
}

/** Before accepting: what the repository brings, against what this space holds and its limit. */
function TransferSize({transfer}:{transfer:RepositoryTransfer}) {
 const t=useT();
 const size=transfer.repository_bytes;
 if(size===undefined)return null;
 const used=transfer.destination_bytes;const limit=transfer.destination_limit_bytes;
 const tooBig=used!==undefined&&!!limit&&used+size>limit;
 return <span className="transfer-size">
  <small>{used===undefined?t('namespace.sizeHint',{size:bytesLabel(size)}):limit?t('namespace.incomingSizeLimit',{size:bytesLabel(size),used:bytesLabel(used),limit:bytesLabel(limit)}):t('namespace.incomingSize',{size:bytesLabel(size),used:bytesLabel(used)})}</small>
  {tooBig && <small className="warn-red" role="alert">{t('namespace.incomingTooBig',{limit:bytesLabel(limit!)})}</small>}
  {!tooBig && !limit && size>GiB && <small className="warn-red">{t('namespace.incomingOverFree')}</small>}
 </span>;
}

/**
 * Transfer requests waiting for the signed-in person: to its personal space,
 * or to an organization it owns. Accepting moves the repository; its old
 * address keeps working. Nothing is drawn when there is nothing to show.
 *
 * The pressed button says it is waiting and every answer button stays disabled
 * until the server answers. When it says the request was answered already, the
 * answer is done: the list is read again and the request leaves it.
 */
export function RepositoryTransferInbox() {
 const t=useT();const qc=useQueryClient();
 const query=useQuery(repositoryTransfersQuery);
 const answer=useTransferAnswer(async(result,{action})=>{
  await qc.invalidateQueries();
  if(action==='accept'&&result)navigate(repositoryPath(result as Repository,'settings'));
 });
 const incoming=(query.data?.incoming??[]).filter(item=>item.status==='pending');
 const outgoing=(query.data?.outgoing??[]).filter(item=>!incoming.some(other=>other.id===item.id));
 if(!query.error&&incoming.length===0&&outgoing.length===0)return null;
 const waiting=answer.waiting;
 const waitingOn=(item:RepositoryTransfer)=>waiting?.id===item.id?waiting.action:undefined;
 const confirmAccept=(item:RepositoryTransfer)=>{if(answerInFlight(qc))return;if(confirm(t('namespace.acceptConfirm',{path:`${item.source_slug}/${item.repository_slug}`,next:`${item.destination_slug}/${item.repository_slug}`})))answer.send({id:item.id,action:'accept'});};
 return <section className="profile-section-block" aria-live="polite"><div className="profile-section-head"><h2 className="profile-section">{t('namespace.inbox')}</h2><button className="ghost mini" disabled={query.isFetching} onClick={()=>void query.refetch()}>{t('namespace.refresh')}</button></div>
  <ErrorText error={query.error??answer.error} />
  {incoming.length>0 && <><p className="hint">{t('namespace.inboxHint')}</p><ul className="management-rows">{incoming.map(item=>{const action=waitingOn(item);return <li key={item.id} aria-busy={action?true:undefined}><TransferLine transfer={item} audience="incoming"/>
   {item.can_answer && <span><button className="primary" disabled={Boolean(waiting)} onClick={()=>confirmAccept(item)}>{action==='accept'?t('namespace.accepting'):t('namespace.accept')}</button><button className="ghost" disabled={Boolean(waiting)} onClick={()=>answer.send({id:item.id,action:'decline'})}>{action==='decline'?t('namespace.declining'):t('namespace.decline')}</button></span>}
   {action==='accept' && <small className="hint row-note">{t('namespace.acceptingHint')}</small>}
  </li>;})}</ul></>}
  {outgoing.length>0 && <><h3>{t('namespace.sent')}</h3><ul className="management-rows">{outgoing.map(item=>{const action=waitingOn(item);return <li key={item.id} aria-busy={action?true:undefined}><TransferLine transfer={item} audience="outgoing"/>
   {item.can_cancel && <button className="ghost" disabled={Boolean(waiting)} onClick={()=>answer.send({id:item.id,action:'cancel'})}>{action==='cancel'?t('namespace.cancelling'):t('namespace.cancelRequest')}</button>}
  </li>;})}</ul></>}
 </section>;
}
