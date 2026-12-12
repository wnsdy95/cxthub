/** A SCIM token of an enterprise; the token itself appears only in the answer that created it. */
export interface SCIMToken {
  id: string;
  enterprise_id: string;
  name: string;
  created_by: string;
  created_at: string;
  last_used_at?: string;
  revoked_at?: string;
  revoked_by?: string;
}
export interface SCIMIdentity {
  id: string;
  user_name: string;
  display_name?: string;
  active: boolean;
  /** pending: no account linked yet; linked: its account is a member; deactivated: its access was removed. */
  state: 'pending' | 'linked' | 'deactivated';
  linked_user?: { id: string; username: string; name?: string; nickname?: string };
  linked_at?: string;
  deprovisioned_at?: string;
  /** What a deactivated identity's account still holds: enterprise:owner, organization:<slug>:owner, repository:<org>/<repo>:creator. */
  remaining_access?: string[];
  updated_at: string;
}
export interface SCIMView {
  available: boolean;
  base_url?: string;
  join_url?: string;
  tokens: SCIMToken[];
  identities: SCIMIdentity[];
  total: number;
}
export interface SCIMTokenCreated { token: string; record: SCIMToken }
export interface SCIMJoin { enterprise_id: string; name: string; slug: string; member: boolean; oidc: boolean; saml: boolean }

/** One entry of remaining_access, as a translation key and its values. */
export type SCIMRemainingKey = 'enterpriseSCIM.remaining_enterprise' | 'enterpriseSCIM.remaining_organization' | 'enterpriseSCIM.remaining_repository' | 'enterpriseSCIM.remaining_other';
export function scimRemainingAccess(entry: string): { key: SCIMRemainingKey; values: Record<string, string> } {
  const [kind, ...rest] = entry.split(':');
  if (kind === 'enterprise') return { key: 'enterpriseSCIM.remaining_enterprise', values: { role: rest[0] ?? '' } };
  if (kind === 'organization') return { key: 'enterpriseSCIM.remaining_organization', values: { name: rest[0] ?? '', role: rest[1] ?? '' } };
  if (kind === 'repository') return { key: 'enterpriseSCIM.remaining_repository', values: { name: rest[0] ?? '' } };
  return { key: 'enterpriseSCIM.remaining_other', values: { entry } };
}

/** The unrevoked tokens; an enterprise holds at most five. */
export function scimActiveTokens(view: Pick<SCIMView, 'tokens'> | undefined): number {
  return (view?.tokens ?? []).filter((token) => !token.revoked_at).length;
}
export const SCIM_ACTIVE_TOKENS = 5;
