import type { MsgKey, Vars } from './i18n';

type Translate = (key: MsgKey, vars?: Vars) => string;

/** An enterprise's audit sink and how its delivery goes, as the server answers it. */
export interface AuditSinkView {
  available: boolean;
  configured: boolean;
  revision?: string;
  /** The endpoint's scheme, host and port. The URL itself is never returned. */
  origin?: string;
  /** For owners only: a masked hint of the URL's path (/services/…?…). */
  url_hint?: string;
  header_name?: string;
  state?: 'ok' | 'retrying' | 'failing' | 'suspended';
  failures?: number;
  /** Events still to deliver, counted up to 1000; pending_more says there are more. */
  pending: number;
  pending_more?: boolean;
  next_attempt?: string;
  failing_since?: string;
  suspended_at?: string;
  last_attempt_at?: string;
  last_status?: number;
  last_error?: string;
  last_delivered_at?: string;
  /** Until then the replaced signing key signs along with the new one. */
  previous_key_until?: string;
  updated_at?: string;
  /** The HMAC signing key, in the answer that generated it only. */
  signing_secret?: string;
}
/** An empty url keeps the endpoint; an empty header_value keeps the stored one, on the same origin only. */
export interface AuditSinkInput { url: string; header_name: string; header_value: string; rotate_secret: boolean; revision: string }
export interface AuditSinkTest { delivered: boolean; status?: number; error?: string }

/**
 * The origin an https URL connects to, as the server compares it: scheme, host in
 * lower case, and the port when it is not 443. '' for anything else.
 */
export function auditSinkOrigin(raw: string): string {
  try {
    const url = new URL(raw.trim());
    return url.protocol === 'https:' && url.hostname ? `https://${url.host.toLowerCase()}` : '';
  } catch {
    return '';
  }
}

/**
 * Why saving the form needs the header's value, as the server would refuse it
 * without: a header named on a new sink ('new'), a header name other than the
 * stored one ('name'), or a typed URL that leaves the stored origin ('host').
 * '' when the stored value may be kept, or there is no header.
 */
export function auditSinkHeaderValueNeeded(view: Pick<AuditSinkView, 'configured' | 'origin' | 'header_name'> | undefined, form: { url: string; header_name: string }): '' | 'new' | 'name' | 'host' {
  if (!form.header_name) return '';
  if (!view?.configured) return 'new';
  if (form.header_name !== (view.header_name ?? '')) return 'name';
  if (form.url.trim() && auditSinkOrigin(form.url) !== view.origin) return 'host';
  return '';
}

/** The number of waiting events as the page shows it: 1000+ past the count's bound. */
export function auditSinkPending(view: Pick<AuditSinkView, 'pending' | 'pending_more'>): string {
  return view.pending_more ? `${view.pending}+` : String(view.pending);
}

/** The reasons the server gives for a batch that was not taken: backend/internal/app/enterprise_audit_sink.go and its sender. */
export const AUDIT_SINK_REASONS = ['secret_unreadable', 'invalid_destination', 'blocked_destination', 'encoding_failed', 'transport_failed', 'http_error'] as const;

/** Why a batch was not taken, as a sentence. The server's code is never the sentence. */
export function auditSinkReason(t: Translate, code: string | undefined, status: number | undefined): string {
  const reason = AUDIT_SINK_REASONS.find((known) => known === code);
  return t(reason ? `enterpriseAuditSink.reason_${reason}` : 'enterpriseAuditSink.reason_other', { status: String(status || '\u2014') });
}
