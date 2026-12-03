import { useState } from 'react';
import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useMe, useOrganizations } from '../hooks';
import { useT } from '../i18n';
import { bytesLabel, GiB } from '../billing';
import { navigate, repositoryPath } from '../route';
import type { Repository, RepositoryTransfer } from '../types';
import { ErrorText, useDateFormat } from './SpaceParts';

export function RenameSpace({kind,id,slug}:{kind:'organization'|'enterprise';id:string;slug:string}) {
 const t=useT();const qc=useQueryClient();const [next,setNext]=useState(slug);const [confirmed,setConfirmed]=useState(false);
 const target=next.trim();const changed=target!==''&&target!==slug;
 const mutation=useMutation({mutationFn:()=>api.renameSpace(kind,id,slug,next),onSuccess:async result=>{await qc.invalidateQueries();navigate(result.path);}});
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
 const request=useMutation({mutationFn:()=>api.requestRepositoryTransfer(repository,destination.trim()),onSuccess:async()=>{setDestination('');setConfirmed(false);await refresh();}});
 const cancel=useMutation({mutationFn:(id:string)=>api.answerRepositoryTransfer(id,'cancel'),onSuccess:refresh});
 if(!canTransfer)return null;
 const latest=current.data?.request??null;
 const open=latest?.status==='pending'?latest:null;
 const target=destination.trim();
 // Suggestions only: any person or organization may be named.
 const choices=[...(me&&me.username!==repository.owner_username?[{slug:me.username,name:me.username}]:[]),...(organizations.data??[]).filter(org=>org.effective_role==='owner'&&org.namespace_id!==repository.owner_namespace_id)];
 const listId=`transfer-destinations-${repository.id}`;
 return <section className="danger-zone"><span className="warn-red-label">{t('namespace.transfer')}</span><p className="hint">{t('namespace.transferHint')}</p>
  {current.data?.repository_bytes!==undefined && <p className="hint">{t('namespace.sizeHint',{size:bytesLabel(current.data.repository_bytes)})}</p>}
  {open ? <div className="management-form" role="status">
   <p><strong>{t('namespace.pendingTitle',{destination:open.destination_slug})}</strong> <small>{t('namespace.pendingDetail',{date:date(open.expires_at)})}</small></p>
   {open.can_cancel && <button type="button" className="ghost" disabled={cancel.isPending} onClick={()=>cancel.mutate(open.id)}>{t('namespace.cancelRequest')}</button>}
  </div> : <>
   {latest && latest.status!=='accepted' && <p className="hint" role="status">{t(`namespace.last_${latest.status as 'declined'|'cancelled'|'expired'}`,{destination:latest.destination_slug})}</p>}
   <div className="management-form">
    <label>{t('namespace.destination')}<input value={destination} list={listId} onChange={event=>{setDestination(event.target.value);setConfirmed(false);}} placeholder={t('namespace.destinationPlaceholder')} autoComplete="off" spellCheck={false} /></label>
    <datalist id={listId}>{choices.map(item=><option key={item.slug} value={item.slug}>{item.name}</option>)}</datalist>
    {target!=='' && <label className="check-row"><input type="checkbox" checked={confirmed} onChange={event=>setConfirmed(event.target.checked)}/>{t('namespace.confirmTransfer',{path:`${repository.owner_username}/${repository.slug}`,destination:target})}</label>}
    <button type="button" onClick={()=>request.mutate()} disabled={!target||!confirmed||request.isPending}>{t('namespace.sendRequest')}</button>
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
 */
export function RepositoryTransferInbox() {
 const t=useT();const qc=useQueryClient();
 const query=useQuery(repositoryTransfersQuery);
 const done=async()=>{await qc.invalidateQueries();};
 const accept=useMutation({mutationFn:api.acceptRepositoryTransfer,onSuccess:async moved=>{await done();navigate(repositoryPath(moved,'settings'));}});
 const answer=useMutation({mutationFn:(v:{id:string;action:'decline'|'cancel'})=>api.answerRepositoryTransfer(v.id,v.action),onSuccess:done});
 const incoming=(query.data?.incoming??[]).filter(item=>item.status==='pending');
 const outgoing=(query.data?.outgoing??[]).filter(item=>!incoming.some(other=>other.id===item.id));
 if(!query.error&&incoming.length===0&&outgoing.length===0)return null;
 const confirmAccept=(item:RepositoryTransfer)=>{if(confirm(t('namespace.acceptConfirm',{path:`${item.source_slug}/${item.repository_slug}`,next:`${item.destination_slug}/${item.repository_slug}`})))accept.mutate(item.id);};
 return <section className="profile-section-block" aria-live="polite"><div className="profile-section-head"><h2 className="profile-section">{t('namespace.inbox')}</h2><button className="ghost mini" disabled={query.isFetching} onClick={()=>void query.refetch()}>{t('namespace.refresh')}</button></div>
  <ErrorText error={query.error??accept.error??answer.error} />
  {incoming.length>0 && <><p className="hint">{t('namespace.inboxHint')}</p><ul className="management-rows">{incoming.map(item=><li key={item.id}><TransferLine transfer={item} audience="incoming"/>
   {item.can_answer && <span><button className="primary" disabled={accept.isPending||answer.isPending} onClick={()=>confirmAccept(item)}>{t('namespace.accept')}</button><button className="ghost" disabled={accept.isPending||answer.isPending} onClick={()=>answer.mutate({id:item.id,action:'decline'})}>{t('namespace.decline')}</button></span>}
  </li>)}</ul></>}
  {outgoing.length>0 && <><h3>{t('namespace.sent')}</h3><ul className="management-rows">{outgoing.map(item=><li key={item.id}><TransferLine transfer={item} audience="outgoing"/>
   {item.can_cancel && <button className="ghost" disabled={answer.isPending} onClick={()=>answer.mutate({id:item.id,action:'cancel'})}>{t('namespace.cancelRequest')}</button>}
  </li>)}</ul></>}
 </section>;
}
