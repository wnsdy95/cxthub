// React Query — Server State (Query/Mutation).
//
// Authentication status is represented by the `me` query: success (200) → logged in, failure (401) → logged out.
// Tokens are stored in HttpOnly cookies, which JS cannot read, so cookie validity is determined by the single judge, the `me` query on the server.
import { errorCategory, track, trackedOutcome, type ErrorCategory, type EventProperties } from './telemetry/events';
import { useEffect, useRef, useState } from 'react';
import { useQuery, useInfiniteQuery, useMutation, useQueryClient, keepPreviousData, queryOptions, infiniteQueryOptions, type QueryClient, type QueryKey } from '@tanstack/react-query';
import { api, ApiError, ServerDownError, type UserPatch } from './api';
import { documentReadRetry } from './readRetry';
import type { AnchoredSearchResult, AnchoredSession, AnchoredSessionSummary, RestShareState, User } from './types';
import { AuthFailure, firebaseEnabled, devIdpToken, firebaseEmailIdToken, firebaseEmailSignUp, firebasePasswordReset, firebaseSocialIdToken, firebaseVerification, firebaseSignOut } from './auth';
import { AuthStepError } from './auth-flow';
import { useT } from './i18n';
import { useDocumentReadScope } from './documentReadScope';
import { useDocumentEventReader } from './documentEventReader';
import { documentBodyKey } from './documentPageCache';
import { anchoredNextStart } from './anchoredSessions';
import { anyShown } from './restShare';
import { closedAnswer, closedHit, holdsShown, shownNow, type ShownSince } from './shownAnswers';
import { followRevision, revisionWait, SESSIONS_FALLBACK_MS, SESSIONS_TAB_QUERIES, VIEW_REVISION_MS, type SeenRevision } from './viewRevision';

// ── Authentication/Query ─────────────────────────────────────────
// me: Called once on boot to check cookie session validity. A 401 is normal (not logged in), so no retry.
// retryOnMount:false is crucial — without it, components subscribing to an errored `me` query would re-query on mount, causing status='pending' (no data) and me.isLoading to become true. This would cause an infinite loop of /me unmounting and remounting in the App's loading gate.
// The options are shared so that a read started before /me answers can wait for the same answer (TokenActivity).
export const meQuery = queryOptions<User | null>({ queryKey: ['me'], queryFn: api.me, retry: false, retryOnMount: false, staleTime: Infinity });
export function useMe() {
  return useQuery(meQuery);
}
function useAuthed() {
  return Boolean(useMe().data);
}
export function useRepositories(enabled = true) {
  const authed = useAuthed();
  return useQuery({ queryKey: ['repositories'], queryFn: api.listRepositories, enabled: authed && enabled });
}
export function useOrganizations(enabled = true) {
  const authed = useAuthed();
  return useQuery({ queryKey: ['organizations'], queryFn: api.listOrganizations, enabled: authed && enabled });
}
export function useCreateOrganization() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('space_created', { kind: 'organization' }),
    mutationFn: (v: { name: string; slug: string }) => api.createOrganization(v.name, v.slug),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['organizations'] }),
  });
}
export function useUpdateOrganization() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('organization_setting_changed', { setting: 'profile' }),
    mutationFn: (v: { organizationId: string; patch: { name?: string; logo?: string } }) =>
      api.updateOrganization(v.organizationId, v.patch),
    onSuccess: (organization) => {
      qc.setQueryData(['organization', organization.id], organization);
      void qc.invalidateQueries({ queryKey: ['organizations'] });
      void qc.invalidateQueries({ queryKey: ['publicNamespace', organization.slug] });
    },
  });
}
export function useOrganizationMembers(organizationId: string | null) {
  return useQuery({
    queryKey: ['organization-members', organizationId],
    queryFn: () => api.listOrganizationMembers(organizationId as string),
    enabled: Boolean(organizationId),
  });
}
export function useUpdateOrganizationMember() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('member_changed', (v: { role: import('./types').OrganizationRole }) => ({ scope: 'organization', action: 'role_changed', role: v.role })),
    mutationFn: (v: { organizationId: string; userId: string; role: import('./types').OrganizationRole }) =>
      api.updateOrganizationMember(v.organizationId, v.userId, v.role),
    onSuccess: (_result, v) => {
      void qc.invalidateQueries({ queryKey: ['organization-members', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['organization-repositories', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['repositories'] });
      void qc.invalidateQueries({ queryKey: ['organizations'] });
      // The viewer's own role comes with the organization's name.
      void qc.invalidateQueries({ queryKey: ['publicNamespace'] });
    },
  });
}
export function useRemoveOrganizationMember() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('member_changed', { scope: 'organization', action: 'removed' }),
    mutationFn: (v: { organizationId: string; userId: string; access: 'revoke' | 'retain' }) => api.removeOrganizationMember(v.organizationId, v.userId, v.access),
    onSuccess: (_result, v) => {
      void qc.invalidateQueries({ queryKey: ['organization-members', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['teams', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['organization-repositories', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['teamMembers', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['repositories'] });
      void qc.invalidateQueries({ queryKey: ['organizations'] });
      void qc.invalidateQueries({ queryKey: ['publicNamespace'] });
    },
  });
}
export function useOrganizationPolicy(organizationId: string | null) {
  return useQuery({
    queryKey: ['organization-policy', organizationId],
    queryFn: () => api.getOrganizationPolicy(organizationId as string),
    enabled: Boolean(organizationId),
  });
}
export function useUpdateOrganizationPolicy() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('organization_setting_changed', { setting: 'policy' }),
    mutationFn: (v: {
      organizationId: string;
      patch: Partial<Omit<import('./types').OrganizationPolicy, 'organization_id' | 'updated_by' | 'updated_at'>> & { expected_updated_at?: string };
    }) => api.updateOrganizationPolicy(v.organizationId, v.patch),
    onSuccess: async (policy) => {
      qc.setQueryData(['organization-policy', policy.organization_id], policy);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['repositories'] }),
        qc.invalidateQueries({ queryKey: ['organization-repositories', policy.organization_id] }),
        qc.invalidateQueries({ queryKey: ['organizationEffectivePolicy', policy.organization_id] }),
      ]);
    },
  });
}
export function useOrganizationRepositories(organizationId: string | null) {
  return useQuery({
    queryKey: ['organization-repositories', organizationId],
    queryFn: () => api.listOrganizationRepositories(organizationId as string),
    enabled: Boolean(organizationId),
  });
}
export function useCreateOrganizationRepository() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { organizationId: string; name: string; takeOverAddress?: boolean }) => api.createOrganizationRepository(v.organizationId, v.name, v.takeOverAddress),
    onSuccess: (_repository, v) => {
      void qc.invalidateQueries({ queryKey: ['organization-repositories', v.organizationId] });
      void qc.invalidateQueries({ queryKey: ['repositories'] });
    },
  });
}
/** The profile fields a change sets, as product analytics names them. The consent to advertising by e-mail is in no event. */
function profileFields(patch: UserPatch): ('username' | 'nickname' | 'avatar' | 'token_activity' | 'computer_name')[] {
  const fields: ('username' | 'nickname' | 'avatar' | 'token_activity' | 'computer_name')[] = [];
  if (patch.username !== undefined) fields.push('username');
  if (patch.nickname !== undefined) fields.push('nickname');
  if (patch.avatar !== undefined) fields.push('avatar');
  if (patch.show_token_activity !== undefined) fields.push('token_activity');
  if (patch.show_computer_name !== undefined) fields.push('computer_name');
  return fields;
}

// Account settings: nickname is lightweight, while username changes URLs and repository paths.
export function useUpdateMe() {
  const qc = useQueryClient();
  return useMutation({
    // Without a connection it fails, and says so. Otherwise it would wait, and show as changed what the server does not have.
    networkMode: 'always',
    mutationFn: (patch: UserPatch) => api.updateMe(patch),
    onError: (error, patch) => {
      const category = errorCategory(error);
      for (const field of profileFields(patch)) track('profile_changed', { field, result: 'failure', error_category: category });
    },
    onSuccess: (u, patch) => {
      for (const field of profileFields(patch)) track('profile_changed', { field, result: 'success' });
      qc.setQueryData(['me'], u);
      void qc.invalidateQueries({ queryKey: ['publicNamespace'] });
      void qc.invalidateQueries({ queryKey: ['publicUser'] }); // token activity, which a setting can hide
      qc.invalidateQueries({ queryKey: ['repositories'] }); // owner_username denormalization reflected
    },
  });
}
/**
 * The setting a repository change saves, as product analytics names it, or null for one it does not name. A change of
 * several settings at once is named by the first of them in this order.
 */
function repositorySetting(patch: import('./types').RepositoryPatch): EventProperties<'repository_setting_changed'> extends infer P ? Omit<P, 'result' | 'error_category'> | null : never {
  if (patch.visibility) return { setting: 'visibility', value: patch.visibility === 'public' ? 'public' : 'private' };
  if (patch.archived !== undefined) return { setting: 'archived', value: patch.archived ? 'true' : 'false' };
  if (patch.secrets_policy) return { setting: 'secrets_policy' };
  if (patch.settings_policy) return { setting: 'settings_policy' };
  if (patch.public_role) return { setting: 'public_role' };
  if (patch.webhook_url !== undefined) return { setting: 'webhook' };
  if (patch.gh_visibility_sync !== undefined) return { setting: 'github_visibility_sync' };
  return null;
}

// Repository settings (public scope · permission policy — owner exclusive, partial PATCH).
export function useUpdateRepository() {
  const qc = useQueryClient();
  return useMutation({
    // A new address is a rename; any other change names the setting it saved.
    onSettled: (_data: unknown, error: Error | null, v: { repositoryId: string; patch: import('./types').RepositoryPatch }) => {
      if (v.patch.slug !== undefined) trackedOutcome('space_renamed', { kind: 'repository' }).onSettled(_data, error, v);
      else trackedOutcome('repository_setting_changed', () => repositorySetting(v.patch)).onSettled(_data, error, v);
    },
    mutationFn: (v: { repositoryId: string; patch: import('./types').RepositoryPatch }) => api.updateRepository(v.repositoryId, v.patch),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['repositories'] }),
  });
}
// Creator or Organization Owner transfer; refresh server-projected permissions.
export function useTransferRepository() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('repository_transferred', { to: 'user', action: 'completed' }),
    mutationFn: (v: { repositoryId: string; toUserId: string }) => api.transferRepository(v.repositoryId, v.toUserId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['repositories'] }),
  });
}
// GitHub public state manual sync (owner only).
export function useSyncVisibility() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('repository_setting_changed', { setting: 'github_visibility_sync' }),
    mutationFn: (repositoryId: string) => api.syncVisibility(repositoryId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['repositories'] }),
  });
}
// CLI token: issue (expose once — cxt login <token>) · list · revoke.
export function useCreateCliToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: api.createCliToken,
    onError: (error) => track('token_changed', { token_type: 'cli', action: 'created', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: () => {
      track('token_changed', { token_type: 'cli', action: 'created', result: 'success' });
      return qc.invalidateQueries({ queryKey: ['cli-tokens'] });
    },
  });
}
export function useCliTokens(enabled: boolean) {
  return useQuery({ queryKey: ['cli-tokens'], queryFn: api.listCliTokens, enabled });
}
// Device session list · revoke — invalidating the current session will make me invalid, logging out.
export function useWebSessions(enabled: boolean) {
  return useQuery({ queryKey: ['web-sessions'], queryFn: api.listSessions, enabled });
}
export function useRevokeWebSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (suffix: string) => api.revokeSession(suffix),
    onError: (error) => track('token_changed', { token_type: 'web_session', action: 'revoked', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: () => {
      track('token_changed', { token_type: 'web_session', action: 'revoked', result: 'success' });
      qc.invalidateQueries({ queryKey: ['web-sessions'] });
      qc.invalidateQueries({ queryKey: ['me'] }); // Invalidate current session on logout.
    },
  });
}
export function useRevokeCliToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (suffix: string) => api.revokeCliToken(suffix),
    onError: (error) => track('token_changed', { token_type: 'cli', action: 'revoked', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: () => {
      track('token_changed', { token_type: 'cli', action: 'revoked', result: 'success' });
      return qc.invalidateQueries({ queryKey: ['cli-tokens'] });
    },
  });
}
// Member management (role change · removal — owner only, allow self-exit).
export function useUpdateMemberRole() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('member_changed', (v: { role: 'owner' | 'member' }) => ({ scope: 'repository', action: 'role_changed', role: v.role })),
    mutationFn: (v: { repositoryId: string; userId: string; role: 'owner' | 'member' }) =>
      api.updateMemberRole(v.repositoryId, v.userId, v.role),
    onSuccess: (_r, v) => qc.invalidateQueries({ queryKey: ['members', v.repositoryId] }),
  });
}
export function useRemoveMember() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('member_changed', { scope: 'repository', action: 'removed' }),
    mutationFn: (v: { repositoryId: string; userId: string }) => api.removeMember(v.repositoryId, v.userId),
    onSuccess: (_r, v) => {
      qc.invalidateQueries({ queryKey: ['members', v.repositoryId] });
      qc.invalidateQueries({ queryKey: ['repositories'] }); // Reflect self-exit.
    },
  });
}
export function useMembers(repositoryId: string | null) {
  return useQuery({
    queryKey: ['members', repositoryId],
    queryFn: () => api.listMembers(repositoryId as string),
    enabled: Boolean(repositoryId),
  });
}
export function useRepos(repositoryId: string | null) {
  const authed = useAuthed();
  return useQuery({
    queryKey: ['repos', repositoryId],
    queryFn: () => api.listRepos(repositoryId as string),
    enabled: authed && Boolean(repositoryId),
  });
}
export function useDocEvent(repoId: string, hash: string, index: number) {
  const owner = useDocumentReadScope();
  const reader = useDocumentEventReader();
  return useQuery({
    queryKey: owner ? documentBodyKey(owner, 'event', repoId, hash, index) : ['doc-event-detail', repoId, hash, index],
    queryFn: ({ signal }) => reader.event(index, signal),
    enabled: query => Boolean(repoId && hash) && query.state.status !== 'error',
    staleTime: Infinity,
    gcTime: owner ? Infinity : 0,
    meta: { documentBody: Boolean(owner) },
    ...documentReadRetry,
    retryOnMount: false,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

export function useDocEventFragment(repoId: string, hash: string, index: number, offset: number) {
  const owner = useDocumentReadScope();
  const reader = useDocumentEventReader();
  return useQuery({
    queryKey: owner ? documentBodyKey(owner, 'fragment', repoId, hash, index, offset) : ['doc-event-fragment', repoId, hash, index, offset],
    queryFn: ({ signal }) => reader.fragment(index, offset, signal),
    enabled: query => Boolean(repoId && hash) && query.state.status !== 'error',
    staleTime: Infinity,
    gcTime: owner ? Infinity : 0,
    meta: { documentBody: Boolean(owner) },
    ...documentReadRetry,
    retryOnMount: false,
    refetchOnMount: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

// ── Mutation ──────────────────────────────────────────
export function useCreateRepository() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { name: string; takeOverAddress?: boolean }) => api.createRepository(v.name, v.takeOverAddress),
    onSuccess: (repository) => Promise.all([
      qc.invalidateQueries({ queryKey: ['repositories'] }),
      qc.invalidateQueries({ queryKey: ['publicNamespace', repository.owner_username] }),
    ]),
  });
}
export function useCreateInvite() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('invitation_changed', { scope: 'repository', action: 'created' }),
    mutationFn: (v: { repositoryId: string; role?: string; email?: string; expiresInDays?: number }) =>
      api.createInvite(v.repositoryId, v.email ?? '', v.role ?? 'member', v.expiresInDays ?? 0),
    onSuccess: (_r, v) => qc.invalidateQueries({ queryKey: ['invites', v.repositoryId] }),
  });
}
/** What a person does on a page they use. */
const USE_EVENTS = ['pointermove', 'pointerdown', 'wheel', 'scroll', 'keydown'] as const;
/**
 * Keeps the Sessions tab current while it is in view: asks for the
 * repository's mark every few seconds and reads everything the tab shows
 * again when the mark is another one. Nothing is read again while the mark
 * stays the same, so an open tab costs one short request every few seconds,
 * and fewer once nobody uses it (revisionWait). Coming back asks at once.
 * Refused the mark, the reader may read nothing here any more: what teammates
 * showed before a push goes at once, and everything is read again once the
 * mark is given again.
 */
export function useFollowViewRevision(repoId: string | null) {
  const qc = useQueryClient();
  const seen = useRef<SeenRevision | null>(null);
  // When somebody last used the page, or something new last came.
  const [used] = useState(() => ({ at: Date.now() }));
  const { data, error, refetch } = useQuery({
    queryKey: ['view-revision', repoId],
    queryFn: ({ signal }) => api.viewRevision(repoId as string, signal),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: () => revisionWait(Date.now() - used.at),
  });
  const revision = data?.revision;
  const refused = error instanceof ApiError && [401, 403, 404].includes(error.status);
  useEffect(() => {
    if (!repoId) return;
    if (refused) {
      seen.current = { repo: repoId, revision: '' };
      const list = anchoredSessionsRead(repoId).queryKey, listed = qc.getQueryData(list) ?? [];
      forgetUnlisted(qc, repoId, listed.filter(summary => !summary.shared));
      if (anyShown(listed, true)) void qc.resetQueries({ queryKey: list, exact: true });
      return;
    }
    if (!revision) return;
    const next = followRevision(seen.current, repoId, revision);
    seen.current = next.seen;
    if (next.readAgain.length > 0) used.at = Date.now();
    for (const key of next.readAgain) void qc.invalidateQueries({ queryKey: [key, repoId] });
  }, [qc, repoId, revision, refused, used]);
  useEffect(() => {
    if (!repoId) return;
    const use = () => {
      const waited = revisionWait(Date.now() - used.at);
      used.at = Date.now();
      if (waited > VIEW_REVISION_MS) void refetch({ cancelRefetch: false });
    };
    const shown = () => {
      if (document.visibilityState !== 'visible') return;
      used.at = Date.now();
      void refetch({ cancelRefetch: false });
    };
    for (const event of USE_EVENTS) window.addEventListener(event, use, { capture: true, passive: true });
    document.addEventListener('visibilitychange', shown);
    return () => {
      for (const event of USE_EVENTS) window.removeEventListener(event, use, { capture: true });
      document.removeEventListener('visibilitychange', shown);
    };
  }, [refetch, repoId, used]);
}

// What the Sessions tab reads first, shared by its hooks and by the early start below.
const anchoredSessionsRead = (repoId: string | null) => queryOptions({ queryKey: ['anchored-sessions', repoId], queryFn: ({ signal }) => api.anchoredSessions(repoId as string, signal) });
const branchLifetimesRead = (repoId: string | null) => queryOptions({ queryKey: ['branch-lifetimes', repoId], queryFn: ({ signal }) => api.branchLifetimes(repoId as string, signal) });
const reportedWorktreesRead = (repoId: string | null) => queryOptions({ queryKey: ['reported-worktrees', repoId], queryFn: ({ signal }) => api.reportedWorktrees(repoId as string, signal) });
const anchoredNotesRead = (repoId: string | null) => queryOptions({ queryKey: ['anchored-notes', repoId], queryFn: ({ signal }) => api.anchoredNotes(repoId as string, signal) });
const pushOriginsRead = (repoId: string | null) => queryOptions({ queryKey: ['push-origins', repoId], queryFn: ({ signal }) => api.pushOrigins(repoId as string, signal) });
const remoteGitRead = (repoId: string | null) => infiniteQueryOptions({
  queryKey: ['remote-git', repoId],
  queryFn: ({ pageParam, signal }) => api.remoteGit(repoId as string, pageParam, signal),
  initialPageParam: '',
  getNextPageParam: page => page.next || undefined,
});
/**
 * Starts what the Sessions tab reads as soon as the id of the content is known, while the page still waits for `repos`.
 * The tab finds each read under way. Without an id nothing starts here, and the tab reads as it always did.
 */
export function useEarlyReads(repoId: string | undefined) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!repoId) return;
    void qc.prefetchInfiniteQuery(remoteGitRead(repoId));
    void qc.prefetchQuery(anchoredSessionsRead(repoId));
    void qc.prefetchQuery(branchLifetimesRead(repoId));
    void qc.prefetchQuery(reportedWorktreesRead(repoId));
    void qc.prefetchQuery(anchoredNotesRead(repoId));
    void qc.prefetchQuery(pushOriginsRead(repoId));
  }, [qc, repoId]);
}
// Anchored sessions — the caller's own reports. The lists are read again when
// the repository's mark moved (useFollowViewRevision), on request, and as a
// fallback every SESSIONS_FALLBACK_MS.
export function useAnchoredSessions(repoId: string | null) {
  return useQuery({
    ...anchoredSessionsRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
export function useBranchLifetimes(repoId: string | null) {
  return useQuery({
    ...branchLifetimesRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
/**
 * One report in full. `listed` is the session as the list has it: a report that was replaced is read again, and so is
 * one whose author shows another part of it to teammates, or none any more. Such a part is not kept on the screen in
 * the meantime. `alone`: nobody else has access, and the list then leaves out what teammates would read.
 */
export function useAnchoredSession(repoId: string | null, provider: string | null, sessionId: string | null, listed?: Pick<AnchoredSessionSummary, 'revision' | 'shown' | 'shared'>, alone = false) {
  const qc = useQueryClient();
  const revision = listed?.revision ?? 0, since = listed?.shown?.since;
  // Opened before the list was read, a report was read without its revision: it is not read twice when that is the one listed.
  const unlisted = ['anchored-session', repoId, provider, sessionId, 0];
  const query = useQuery({
    queryKey: ['anchored-session', repoId, provider, sessionId, revision, ...(since ? [since] : [])],
    queryFn: ({ signal }) => api.anchoredSession(repoId as string, provider as string, sessionId as string, signal),
    enabled: Boolean(repoId && provider && sessionId),
    retry: false,
    placeholderData: (before: AnchoredSession | undefined) => (listed && !listed.shared || !before?.body.shown || before.body.shown.since === since ? before : undefined),
    initialData: () => {
      const read = qc.getQueryData<AnchoredSession>(unlisted);
      return revision > 0 && read?.revision === revision && (read.body.shown?.since === since || (alone && !listed?.shared)) ? read : undefined;
    },
    initialDataUpdatedAt: () => qc.getQueryState(unlisted)?.dataUpdatedAt,
  });
  const read = query.isPlaceholderData ? undefined : query.data;
  useEffect(() => {
    if (!read || !repoId) return;
    forgetClosed(qc, repoId, (tool, id) => (tool === read.provider && id === read.session_id ? read.body.shown?.since ?? '' : undefined));
  }, [qc, repoId, read]);
  return query;
}
/** Takes out of memory what the reader was shown of a session before it was pushed and is not shown any more. */
function forgetClosed(qc: QueryClient, repoId: string, now: ShownSince) {
  for (const query of qc.getQueryCache().findAll({ predicate: ({ queryKey, state }) => closedAnswer(repoId, now, queryKey, state.data) })) {
    if (query.isActive()) void qc.resetQueries({ queryKey: query.queryKey, exact: true });
    else qc.removeQueries({ queryKey: query.queryKey, exact: true });
  }
}
/** The same for every session: what is kept of those that this list does not name, or names as not shown, and what a search found in them. */
function forgetUnlisted(qc: QueryClient, repoId: string, listed: AnchoredSessionSummary[]) {
  const now = shownNow(listed);
  forgetClosed(qc, repoId, now.since);
  qc.setQueriesData<AnchoredSearchResult>({ queryKey: ['anchored-search', repoId] },
    found => (found?.hits?.some(hit => closedHit(hit, now)) ? { ...found, hits: found.hits.filter(hit => !closedHit(hit, now)) } : undefined));
}
/** Each time the list of sessions was read, the tab forgets what an author stopped showing. */
export function useForgetClosed(repoId: string | null, listed: AnchoredSessionSummary[] | undefined) {
  const qc = useQueryClient();
  useEffect(() => {
    if (repoId && listed) forgetUnlisted(qc, repoId, listed);
  }, [qc, repoId, listed]);
}
/**
 * A session's conversation from `start`, read by the session. What another
 * member reads can have gaps where parts are not open: a page ends at a gap,
 * and reading goes on at the next open part, among `starts`. `open` stands for
 * what can be read (openMark): it changes without a new revision.
 */
export function useAnchoredEvents(repoId: string, provider: string, sessionId: string, revision: number, open: string, start: number, starts: number[], enabled: boolean) {
  return useInfiniteQuery({
    queryKey: ['anchored-events', repoId, provider, sessionId, revision, start, ...(open ? [open] : [])],
    queryFn: ({ pageParam, signal }) => api.anchoredEvents(repoId, provider, sessionId, pageParam, signal),
    initialPageParam: start,
    getNextPageParam: page => anchoredNextStart(page, starts),
    enabled,
    ...documentReadRetry,
    staleTime: Infinity,
  });
}
/**
 * Whether the reader shows teammates what is not pushed. Asked only where it is needed. A server that cannot show it
 * does not know the route, and then nothing says anything of it. An answer that another page got is not given here either.
 */
export function useRestShare(repoId: string | null, enabled: boolean): RestShareState | undefined {
  const { data } = useQuery({
    queryKey: ['rest-share', repoId],
    queryFn: ({ signal }) => api.restShare(repoId as string, signal),
    enabled: enabled && Boolean(repoId),
    retry: false,
  });
  return enabled ? data : undefined;
}
/** Turns that on or off. Everything the tab shows is read again, as after any other change of what can be read. */
export function useSetRestShare(repoId: string) {
  const qc = useQueryClient();
  const stands = ['rest-share', repoId];
  return useMutation({
    mutationFn: (on: boolean) => api.setRestShare(repoId, on),
    // An answer from before the change does not come in after it.
    onMutate: () => qc.cancelQueries({ queryKey: stands }),
    onSuccess: (state: RestShareState) => {
      qc.setQueryData(stands, state);
      for (const key of SESSIONS_TAB_QUERIES) if (key !== 'rest-share') void qc.invalidateQueries({ queryKey: [key, repoId] });
    },
    // It can have been saved although no answer came.
    onError: () => void qc.invalidateQueries({ queryKey: stands }),
  });
}
/** While a commit is read again its last answer stays, except one that holds what a teammate shows: that can be over. */
function keepUnlessShown<Answer>(before: Answer | undefined, query: { queryKey: QueryKey } | undefined): Answer | undefined {
  return holdsShown(query?.queryKey ?? []) ? undefined : before;
}
/** The segments that end at a commit. `revisions` names the reports linked to it as the list shows them, so a replaced report is read again. */
export function useAnchoredCommit(repoId: string | null, sha: string | null, revisions = '') {
  return useQuery({
    queryKey: ['anchored-commit', repoId, sha, revisions],
    queryFn: ({ signal }) => api.anchoredCommit(repoId as string, sha as string, signal),
    enabled: Boolean(repoId && sha),
    retry: false,
    placeholderData: keepUnlessShown,
  });
}
/** The summaries written at a commit. They change when a report of a session linked to the commit does. */
export function useAnchoredCommitSummaries(repoId: string | null, sha: string | null, revisions = '') {
  return useQuery({
    queryKey: ['anchored-commit-summaries', repoId, sha, revisions],
    queryFn: ({ signal }) => api.anchoredCommitSummaries(repoId as string, sha as string, signal),
    enabled: Boolean(repoId && sha),
    retry: false,
    placeholderData: keepUnlessShown,
  });
}
/** What a search of the sessions tab found. A query shorter than two characters asks for nothing. */
export function useAnchoredSearch(repoId: string | null, query: string) {
  const asked = query.trim();
  return useQuery({
    queryKey: ['anchored-search', repoId, asked],
    queryFn: async ({ signal }) => {
      const found = await api.anchoredSearch(repoId as string, asked, signal);
      track('search_performed', { result: 'success', has_results: (found.hits?.length ?? 0) > 0 });
      return found;
    },
    enabled: Boolean(repoId) && asked.length >= 2,
    // A server that is busy for a moment is asked again; what is counted is the search, not each time it is asked.
    ...documentReadRetry,
    retry: (failures: number, error: Error) => {
      const again = documentReadRetry.retry(failures, error);
      if (!again) track('search_performed', { result: 'failure', has_results: false, error_category: errorCategory(error) });
      return again;
    },
  });
}
/** The recorded agent calls that name a session as sender or receiver. */
export function useAnchoredSessionCalls(repoId: string | null, provider: string | null, sessionId: string | null, revisions = '') {
  return useQuery({
    queryKey: ['anchored-session-calls', repoId, provider, sessionId, revisions],
    queryFn: ({ signal }) => api.anchoredSessionCalls(repoId as string, provider as string, sessionId as string, signal),
    enabled: Boolean(repoId && provider && sessionId),
    retry: false,
    placeholderData: keepPreviousData,
  });
}
export function useReportedWorktrees(repoId: string | null) {
  return useQuery({
    ...reportedWorktreesRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
// Manual notes — the caller's own. A write stores the note the server
// answered with, because the server masks the text before it keeps it.
export function useAnchoredNotes(repoId: string | null) {
  return useQuery({
    ...anchoredNotesRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
  });
}
/** Archives a session or restores it. Everything the tab lists is read again: an archived session leaves all of it. */
export function useSetAnchoredSessionArchived() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('session_archived', (value: { archived: boolean }) => ({ action: value.archived ? 'archived' : 'restored' })),
    mutationFn: (value: { repoId: string; provider: string; sessionId: string; archived: boolean }) =>
      api.setAnchoredSessionArchived(value.repoId, value.provider, value.sessionId, value.archived),
    onSuccess: (_result, value) => Promise.all(['anchored-sessions', 'anchored-session', 'anchored-commit', 'anchored-commit-summaries', 'anchored-search']
      .map(key => qc.invalidateQueries({ queryKey: [key, value.repoId] }))),
  });
}
export function useSaveAnchoredNote() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('note_changed', (value: { noteId?: string }) => ({ action: value.noteId ? 'edited' : 'created' })),
    mutationFn: (value: { repoId: string; noteId?: string; target: import('./types').AnchoredNoteTarget; body: string }) =>
      value.noteId ? api.updateAnchoredNote(value.repoId, value.noteId, value.body) : api.createAnchoredNote(value.repoId, value.target, value.body),
    onSuccess: (_note, value) => qc.invalidateQueries({ queryKey: ['anchored-notes', value.repoId] }),
  });
}
export function useDeleteAnchoredNote() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('note_changed', { action: 'deleted' }),
    mutationFn: (value: { repoId: string; noteId: string }) => api.deleteAnchoredNote(value.repoId, value.noteId),
    onSuccess: (_result, value) => qc.invalidateQueries({ queryKey: ['anchored-notes', value.repoId] }),
  });
}
/** Commits, branches and pull requests as the server read them from the hosting provider, newest commits first. */
// Where the pushes came from. A server without the route leaves the tab as it was: commits without a label.
export function usePushOrigins(repoId: string | null) {
  return useQuery({
    ...pushOriginsRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
// Stopping the wait for a collector, setting the wait and naming a collector change what the Sessions tab shows of
// the pushes: it reads them again.
export function useStopWaitingForCollector() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('collector_changed', { action: 'stopped_waiting' }),
    mutationFn: (value: { repoId: string; collectorId: string }) => api.stopWaitingForCollector(value.repoId, value.collectorId),
    onSuccess: (_result, value) => qc.invalidateQueries({ queryKey: ['push-origins', value.repoId] }),
  });
}
export function useSetPushOriginWait() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('collector_changed', { action: 'wait_changed' }),
    mutationFn: (value: { repoId: string; days: number }) => api.setPushOriginWait(value.repoId, value.days),
    onSuccess: (_result, value) => qc.invalidateQueries({ queryKey: ['push-origins', value.repoId] }),
  });
}
export function useNameCollector() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('collector_changed', { action: 'named' }),
    mutationFn: (value: { repoId: string; collectorId: string; name: string }) => api.nameCollector(value.repoId, value.collectorId, value.name),
    // The name is the account's, in every repository: every repository's pushes are read again.
    onSuccess: () => qc.invalidateQueries({ queryKey: ['push-origins'] }),
  });
}
// Whether the server reads the repository on GitHub through the GitHub App. Asked for a member only: with null
// nothing is asked. A server without the route leaves the tab as it was.
export function useGitHubConnection(repoId: string | null) {
  return useQuery({
    queryKey: ['github-connection', repoId],
    queryFn: ({ signal }) => api.githubConnection(repoId as string, signal),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
export function useRemoteGit(repoId: string | null) {
  return useInfiniteQuery({
    ...remoteGitRead(repoId),
    enabled: Boolean(repoId),
    retry: false,
    refetchInterval: SESSIONS_FALLBACK_MS,
  });
}
// Invite list/redemption — only maintainers can view (403 is disabled).
export function useInvites(repositoryId: string | null, enabled: boolean) {
  return useQuery({
    queryKey: ['invites', repositoryId],
    queryFn: () => api.listInvites(repositoryId as string),
    enabled: enabled && Boolean(repositoryId),
    retry: false,
  });
}
export function useRevokeInvite() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('invitation_changed', { scope: 'repository', action: 'cancelled' }),
    mutationFn: (v: { repositoryId: string; token: string }) => api.revokeInvite(v.repositoryId, v.token),
    onSuccess: (_r, v) => qc.invalidateQueries({ queryKey: ['invites', v.repositoryId] }),
  });
}
export function useAcceptInvite() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('invitation_changed', { scope: 'repository', action: 'accepted' }),
    mutationFn: (token: string) => api.acceptInvite(token),
    onSuccess: async () => {
      await qc.cancelQueries({ queryKey: ['repositories'] });
      await qc.invalidateQueries({ queryKey: ['repositories'] });
    },
  });
}

export function useUpdateAbout() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('repository_setting_changed', { setting: 'about' }),
    // Real PATCH — only update passed fields (fields without a server keep their original values).
    mutationFn: (v: {
      repoId: string;
      description?: string;
      website?: string;
      topics?: string[];
    }) =>
      api.updateAbout(v.repoId, {
        description: v.description,
        website: v.website,
        topics: v.topics,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['repos'] }),
  });
}
export function useSettingsBundle(repoId: string | null, kind: 'claude' | 'agents' | 'codex', enabled: boolean) {
  return useQuery({
    queryKey: ['settings', repoId, kind],
    queryFn: () => api.getSettings(repoId as string, kind),
    enabled: enabled && Boolean(repoId),
    retry: false, // 204/null = unset (normal)
  });
}
// Secret envelope metadata (ciphertext — server storage status and update timestamp. Decryption is only by user passphrase).
export function useSecretsEnvelope(repoId: string | null) {
  return useQuery({
    queryKey: ['secrets', repoId],
    queryFn: () => api.getSecrets(repoId as string),
    enabled: Boolean(repoId),
    retry: false, // 204/null = unset (normal)
  });
}
export function usePutSettings() {
  const qc = useQueryClient();
  return useMutation({
    ...trackedOutcome('repository_setting_changed', { setting: 'agent_settings' }),
    mutationFn: (v: { repoId: string; kind: 'claude' | 'agents' | 'codex'; files: { path: string; content_b64: string }[] }) =>
      api.putSettings(v.repoId, v.kind, { files: v.files }),
    onSuccess: (_r, v) => qc.invalidateQueries({ queryKey: ['settings', v.repoId, v.kind] }),
  });
}

// ── Login/Logout ───────────────────────────────────
type LoginInput =
  | { mode: 'dev'; email: string; name: string }
  | { mode: 'email'; email: string; password: string; /** The password was just changed: other browsers are signed out. */ changed?: boolean }
  | { mode: 'google' }
  | { mode: 'github' }
  | { mode: 'verification'; action: 'check' | 'resend' | 'email'; email?: string };

export function useLogin() {
  const qc = useQueryClient();
  const t = useT();
  return useMutation({
    mutationFn: async (input: LoginInput) => {
      let idp: string;
      if (input.mode === 'google' || input.mode === 'github') idp = await firebaseSocialIdToken(input.mode, t);
      else if (input.mode === 'verification') idp = await firebaseVerification(input.action, input.email ?? '', t);
      else if (input.mode === 'email') idp = await firebaseEmailIdToken(input.email, input.password, t);
      else idp = devIdpToken(input.email, input.name);
      return api.exchangeSession(idp, input.mode === 'email' && input.changed); // Server sets session cookie via Set-Cookie
    },
    // Immediately fill me cache to transition gate to logged-in state (cookie is already set).
    // A profile's answer depends on who reads it: an organization's tells the viewer's role.
    onSuccess: (res, input) => {
      qc.setQueryData<User>(['me'], res.user);
      void qc.invalidateQueries({ queryKey: ['publicNamespace'] });
      if (input.mode === 'dev') return;
      // The server says when this sign-in created the account. An e-mail sign-up is counted when its form is
      // accepted (useSignUp); a first Google or GitHub sign-in creates the account, so it is a sign-up too.
      const method = input.mode === 'verification' ? 'email' : input.mode;
      const created = res.account_created === true;
      if (created && method !== 'email') track('signup_completed', { method });
      track('login_completed', { method, new_account: created });
    },
    onError: (error, input) => {
      if (input.mode === 'dev') return;
      // Asking for the verification e-mail again ends in the step that says it was sent.
      if (input.mode === 'verification' && input.action === 'resend') {
        const sent = error instanceof AuthStepError && error.step === 'verify-email' && error.sent;
        track('verification_email_resent', sent ? { result: 'success' } : { result: 'failure', error_category: authErrorCategory(error) });
        return;
      }
      // A step that asks for more (verify the address, give one, link the other provider) is not a failure.
      if (error instanceof AuthStepError && (error.step === 'verify-email' || error.step === 'missing-email' || error.step === 'link-required')) return;
      track('login_failed', { method: input.mode === 'verification' ? 'email' : input.mode, error_category: authErrorCategory(error) });
    },
  });
}

/** The category of a sign-in error: Firebase's code (AuthFailure), the server's status, or a step that was refused. */
function authErrorCategory(error: unknown): ErrorCategory {
  if (error instanceof AuthFailure) return error.category;
  if (error instanceof AuthStepError) return 'refused';
  return errorCategory(error);
}

// useSignUp — Email sign-up. Creates account + sends authentication email only; no session exchange.
// (Login required after clicking authentication link to issue session). Success UI is handled by caller (Login).
export function useSignUp() {
  const t = useT();
  return useMutation({
    mutationFn: (input: { email: string; password: string }) => firebaseEmailSignUp(input.email, input.password, t),
    onSuccess: () => track('signup_completed', { method: 'email' }),
    onError: (error) => track('signup_failed', { method: 'email', error_category: authErrorCategory(error) }),
  });
}

/** The e-mail with the link to choose a new password. It succeeds for every address, known or not. */
export function usePasswordReset() {
  const t = useT();
  return useMutation({ mutationFn: (email: string) => firebasePasswordReset(email, t) });
}

export function useLogout(surface: 'account_menu' | 'device_page' = 'account_menu') {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      try {
        await api.logout(); // Server deletes session + expires cookie
      } catch (error) {
        // The session is still open on the server: it must not look closed.
        if (error instanceof ServerDownError) throw error;
        /* Proceed with local cleanup even if session is already gone */
      }
      if (firebaseEnabled) await firebaseSignOut();
    },
    onSuccess: async () => {
      track('logout_completed', { surface });
      await qc.cancelQueries();
      qc.setQueryData(['me'], null);
      qc.removeQueries({ predicate: (query) => query.queryKey[0] !== 'me' });
      qc.getMutationCache().clear();
    },
  });
}

/**
 * What to run after a change in the settings of an enterprise: reads again the section's own query (`key`), those of the
 * other sections it shows in, and the enterprise's audit log. The mutation stays pending until they are read (trackedOutcome).
 */
export function useEnterpriseRefresh(id: string, key: QueryKey, ...more: QueryKey[]) {
  const qc = useQueryClient();
  return () => Promise.all([key, ...more, ['enterpriseAudit', id]].map((queryKey) => qc.invalidateQueries({ queryKey })));
}
