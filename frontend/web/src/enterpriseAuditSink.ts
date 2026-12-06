/** An enterprise's audit sink and how its delivery goes, as the server answers it. */
export interface AuditSinkView {
  available: boolean;
  configured: boolean;
  revision?: string;
  url?: string;
  header_name?: string;
  state?: 'ok' | 'retrying' | 'failing';
  failures?: number;
  pending: number;
  next_attempt?: string;
  last_attempt_at?: string;
  last_status?: number;
  last_error?: string;
  last_delivered_at?: string;
  updated_at?: string;
  /** The HMAC signing key, in the answer that generated it only. */
  signing_secret?: string;
}
export interface AuditSinkInput { url: string; header_name: string; header_value: string; rotate_secret: boolean; revision: string }
export interface AuditSinkTest { delivered: boolean; status?: number; error?: string }
