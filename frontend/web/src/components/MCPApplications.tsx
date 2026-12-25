import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import { mcpServerUrl } from '../urls';
import { errorCategory, track } from '../telemetry/events';
import { AskRow } from './AskRow';
import { Section } from './Form';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Read } from './Skeleton';

/** The agents this person let read their repositories, and what was done with those permissions. */
export function MCPApplications() {
  const t = useT();
  const qc = useQueryClient();
  const { dateTime } = useDateFormat();
  const apps = useQuery({ queryKey: ['mcpApplications'], queryFn: api.mcpApplications });
  const audit = useQuery({ queryKey: ['accountAudit'], queryFn: api.accountAudit });
  const revoke = useMutation({
    mutationFn: api.revokeMCPApplication,
    onError: (error) => track('mcp_app_changed', { action: 'revoked', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: async () => {
      track('mcp_app_changed', { action: 'revoked', result: 'success' });
      await Promise.all([qc.invalidateQueries({ queryKey: ['mcpApplications'] }), qc.invalidateQueries({ queryKey: ['accountAudit'] })]);
    },
  });
  const events = (audit.data ?? []).filter((event) => event.action.startsWith('mcp.'));
  return (
    <Section anchor="mcp" title={t('mcpApplications.title')} lead={t('mcpApplications.hint')}>
      <div className="ds-stack ds-wide">
        <ErrorText error={apps.error ?? audit.error ?? revoke.error} />
        <Read keep pending={apps.isPending} shape={<RowsShape name="Coding assistant" badge={t('mcpApplications.readOnly')} acts={<ButtonShape>{t('mcpApplications.revoke')}</ButtonShape>} />}>{apps.data?.length === 0 && <p className="ds-soft ds-read">{t('mcpApplications.empty', { url: mcpServerUrl(location.origin) })}</p>}
        {Boolean(apps.data?.length) && <ul className="ds-rows">
          {apps.data!.map((app) => (
            <AskRow key={app.client_id} action={t('mcpApplications.revoke')} name={app.name} question={t('mcpApplications.revokeConfirm', { name: app.name })} keep={t('github.keepConnected')} busy={revoke.isPending} onDo={() => revoke.mutate(app.client_id)}>
              <div><p className="ds-row"><span className="ds-name" title={app.client_id}>{app.name}</span><span className="ds-b">{app.scope === 'mcp:read' ? t('mcpApplications.readOnly') : app.scope}</span></p></div>
            </AskRow>
          ))}
        </ul>}</Read>
        <p><button type="button" className="ds-btn ds-btn-s" disabled={apps.isFetching} onClick={() => void apps.refetch()}>{t('mcpApplications.refresh')}</button></p>
        {events.length > 0 && <details className="ds-stack-details">
          <summary>{t('mcpApplications.audit')}</summary>
          <ul className="ds-rows">{events.map((event) => (
            <li key={event.id}><div><p className="ds-mono ds-any">{event.action}</p><p className="ds-meta ds-any">{event.client_id}</p></div><time className="ds-mono ds-soft" dateTime={event.created_at}>{dateTime(event.created_at)}</time></li>
          ))}</ul>
        </details>}
      </div>
    </Section>
  );
}
