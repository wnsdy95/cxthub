// The words the entry pages (device approval, MCP consent, invitations) show
// for an error. The server's own message is English, so the cases a person
// meets there (an expired or unknown code, request or invitation) get a
// translated sentence. Any other error keeps the server's message.
import { ApiError } from './api';
import type { MsgKey } from './i18n';

export type EntryPage = 'device' | 'oauth' | 'invitation';

const GONE: Record<EntryPage, MsgKey> = {
  device: 'device.expired',
  oauth: 'oauth.requestExpired',
  invitation: 'invitations.notFound',
};

/** Whether the server said that what the address names is gone or never was. */
export function isGone(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false;
  return error.status === 404 || error.status === 410 || error.code === 'not_found' || error.code === 'expired';
}

export function entryErrorMessage(error: unknown, page: EntryPage, t: (key: MsgKey) => string): string {
  if (isGone(error)) return t(GONE[page]);
  return error instanceof Error ? error.message : String(error);
}
