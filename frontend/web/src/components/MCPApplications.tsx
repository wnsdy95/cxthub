import {useMutation,useQuery,useQueryClient} from '@tanstack/react-query';
import {api} from '../api';
import {useT} from '../i18n';
import {mcpServerUrl} from '../urls';
import {ErrorText,useDateFormat} from './SpaceParts';
import {errorCategory,track} from '../telemetry/events';
export function MCPApplications(){
 const t=useT();const qc=useQueryClient();const {dateTime}=useDateFormat();const apps=useQuery({queryKey:['mcpApplications'],queryFn:api.mcpApplications});
 const audit=useQuery({queryKey:['accountAudit'],queryFn:api.accountAudit});
 const revoke=useMutation({mutationFn:api.revokeMCPApplication,onError:error=>track('mcp_app_changed',{action:'revoked',result:'failure',error_category:errorCategory(error)}),onSuccess:async()=>{track('mcp_app_changed',{action:'revoked',result:'success'});await Promise.all([qc.invalidateQueries({queryKey:['mcpApplications']}),qc.invalidateQueries({queryKey:['accountAudit']})]);}});
 const error=apps.error??audit.error??revoke.error;
 return <section className="account-card" aria-labelledby="account-mcp-title"><div className="account-card-toolbar"><div><h3 id="account-mcp-title">{t('mcpApplications.title')}</h3><p className="hint">{t('mcpApplications.hint')}</p></div>
  <button type="button" className="ghost mini" disabled={apps.isFetching} onClick={()=>void apps.refetch()}>{t('mcpApplications.refresh')}</button></div>
  <ErrorText error={error} />
  {apps.data?.length===0&&<p className="account-empty-state">{t('mcpApplications.empty',{url:mcpServerUrl(location.origin)})}</p>}
  <ul className="management-rows">{apps.data?.map(app=><li key={app.client_id}><span title={app.client_id}><strong>{app.name}</strong><small>{app.scope==='mcp:read'?t('mcpApplications.readOnly'):app.scope}</small></span><button type="button" className="ghost mini" disabled={revoke.isPending} onClick={()=>{if(confirm(t('mcpApplications.revokeConfirm',{name:app.name})))revoke.mutate(app.client_id);}}>{t('mcpApplications.revoke')}</button></li>)}</ul>
  <details><summary>{t('mcpApplications.audit')}</summary><ul className="management-rows">{audit.data?.filter(event=>event.action.startsWith('mcp.')).map(event=><li key={event.id}><span>{event.action}<small>{event.client_id}</small></span><time>{dateTime(event.created_at)}</time></li>)}</ul></details>
 </section>;
}
