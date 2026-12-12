import { ApiError } from './api';

/** One network of an enterprise's IP allowlist, in the server's canonical CIDR form. */
export interface IPAllowlistEntry { cidr: string; label?: string }

/** An enterprise's IP allowlist as the server answers it, with the address it sees for this browser. */
export interface IPAllowlistView {
  available: boolean;
  revision: string;
  enabled: boolean;
  entries: IPAllowlistEntry[];
  updated_by?: string;
  updated_at?: string;
  /** The address the server sees for this browser ('' when it could not tell). */
  current_address: string;
  /** Whether the list, as it is in force, lets this address in. */
  current_allowed: boolean;
  address_resolved: boolean;
  can_edit: boolean;
  /** The owner holds a saved recovery code, so a list without their address may be confirmed. */
  recovery_ready: boolean;
  /** Until then this browser may change the list from outside it (a redeemed recovery code). */
  repair_until?: string;
  max_entries: number;
}

export interface IPAllowlistInput {
  enabled: boolean;
  entries: IPAllowlistEntry[];
  revision: string;
  confirm_allow_all: boolean;
  confirm_lockout: boolean;
}

/** The list as the form shows it: one network per line, an optional description after it. */
export function formatAllowlist(entries: IPAllowlistEntry[]): string {
  return entries.map((entry) => (entry.label ? `${entry.cidr} ${entry.label}` : entry.cidr)).join('\n');
}

/**
 * Reads the form's lines: the first word of each is a network (CIDR or a single address), the rest its
 * description. Blank lines and lines starting with # are skipped. The server checks and normalizes
 * each network; this only splits the text.
 */
export function parseAllowlist(text: string): IPAllowlistEntry[] {
  return text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line && !line.startsWith('#')).map((line) => {
    const [cidr, ...rest] = line.split(/\s+/);
    const label = rest.join(' ');
    return label ? { cidr, label } : { cidr };
  });
}

/** The network of one address alone, as a list line: /32 for IPv4, /128 for IPv6. */
export function singleAddressNetwork(address: string): string {
  return address.includes(':') ? `${address}/128` : `${address}/32`;
}

/**
 * A request an enterprise IP allowlist refused, with the address the server saw ('' when it does not say);
 * null for any other error.
 */
export function networkRefusal(error: unknown): { address: string } | null {
  if (!(error instanceof ApiError) || error.code !== 'enterprise_ip_not_allowed') return null;
  const match = /your address (\S+) is not/.exec(error.message);
  return { address: match && match[1] !== 'unknown' ? match[1] : '' };
}
