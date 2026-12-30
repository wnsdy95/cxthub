// The product events the web app sends to PostHog, and the only values each of their properties may take.
//
// Naming: snake_case `object_action`, the object first and the action as a past-tense verb ("repository_created",
// "checkout_failed"), so that an event names something that has happened. Properties are snake_case too.
//
// Every property is a fixed enumeration or a boolean: no e-mail, name, repository, file, path, search text, free text
// or identifier is ever a property. analyticsScrub.ts drops any event not listed here, any property not listed for its
// event, and any value not in the property's list, so a call that passes something else loses it rather than sends it.
// docs/TELEMETRY.md has the same table; change both together.

/** Why something failed, in words that never carry what the request named. */
export const ERROR_CATEGORIES = ['cancelled', 'refused', 'client', 'server', 'network', 'unknown'] as const;
export type ErrorCategory = typeof ERROR_CATEGORIES[number];

const PLANS = ['basic', 'pro', 'enterprise'] as const;
const BILLING_PERIODS = ['monthly', 'annual'] as const;
const BOOLEAN = [true, false] as const;
const RESULTS = ['success', 'failure'] as const;
const SIGN_IN_METHODS = ['email', 'google', 'github'] as const;

/** Where the sign-in card was opened from: a button, a page that needs an account, or its own login/sign-up switch. */
export const AUTH_SOURCES = ['header', 'hero', 'cta_bottom', 'pricing_plan', 'profile', 'gate', 'switch'] as const;
export type AuthSource = typeof AUTH_SOURCES[number];

/** The commands and values a copy button copies, other than the setup commands and fork commands counted on their own. */
export const COPIED_COMMANDS = ['install_unix', 'install_windows', 'login', 'upload_token', 'upload_token_env', 'upload_script', 'segments_remove', 'invitation_link'] as const;

const SCOPES = ['repository', 'organization', 'enterprise'] as const;

/** A repository setting that was saved; visibility and archiving name the value they were set to. */
export const REPOSITORY_SETTINGS = ['visibility', 'archived', 'secrets_policy', 'settings_policy', 'public_role', 'webhook', 'github_visibility_sync', 'about', 'agent_settings', 'secrets'] as const;

/** What the sessions tab shows; a conversation and a search are counted by their own events. */
export const SESSIONS_VIEWS = ['all', 'held', 'waiting', 'archived', 'commit', 'compare', 'branch', 'worktree', 'pull'] as const;

/** Each event and, for each of its properties, the values it may take. */
export const ANALYTICS_EVENTS = {
  signup_completed: { method: ['email', 'google', 'github'] },
  login_completed: { method: ['email', 'google', 'github'], new_account: BOOLEAN },
  repository_created: { owner_type: ['personal', 'organization'], visibility: ['private', 'public'] },
  github_connected: { result: ['success', 'pending', 'failure'], error_category: ERROR_CATEGORIES },
  github_repository_paired: { result: ['success', 'failure'], action: ['paired', 'unpaired'], error_category: ERROR_CATEGORIES },
  setup_command_copied: { surface: ['sessions_empty', 'connections_empty', 'setup_guide', 'setup_address', 'github_setup', 'github_setup_again'], result: ['copied', 'selected'] },
  conversation_opened: { provider: ['claude', 'codex'], to_event: BOOLEAN },
  search_performed: { result: ['success', 'failure'], has_results: BOOLEAN, error_category: ERROR_CATEGORIES },
  fork_started: { has_conversations: BOOLEAN },
  fork_completed: { fork_kind: ['branch', 'conversation'] },
  checkout_started: { plan: PLANS, billing_period: BILLING_PERIODS, subject_type: ['repository', 'space', 'enterprise'] },
  checkout_completed: { plan: PLANS, billing_period: BILLING_PERIODS },
  checkout_failed: { stage: ['start', 'redirect', 'approval', 'confirm'], error_category: ERROR_CATEGORIES },
  plan_changed: { plan: PLANS, change: ['cancelled', 'quantity_changed'] },
  /** What is answered before a trial starts is never a property here. */
  trial_started: { plan: ['basic', 'pro'], subject_type: ['repository', 'space'] },
  trial_failed: { plan: ['basic', 'pro'], error_category: ERROR_CATEGORIES },
  auth_opened: { mode: ['login', 'signup'], source: AUTH_SOURCES },
  login_failed: { method: SIGN_IN_METHODS, error_category: ERROR_CATEGORIES },
  signup_failed: { method: ['email'], error_category: ERROR_CATEGORIES },
  verification_email_resent: { result: RESULTS, error_category: ERROR_CATEGORIES },
  logout_completed: { surface: ['account_menu', 'device_page'] },
  device_approved: { result: RESULTS, error_category: ERROR_CATEGORIES },
  mcp_app_changed: { action: ['approved', 'declined', 'revoked'], result: RESULTS, error_category: ERROR_CATEGORIES },
  token_changed: { token_type: ['cli', 'upload', 'web_session', 'scim'], action: ['created', 'revoked'], result: RESULTS, error_category: ERROR_CATEGORIES },
  command_copied: { command: COPIED_COMMANDS, result: ['copied', 'selected'] },
  github_connect_started: { surface: ['identity', 'owner'] },
  github_account_linked: { result: RESULTS, error_category: ERROR_CATEGORIES },
  plan_selected: { plan: ['free', 'basic', 'pro', 'enterprise'], billing_period: BILLING_PERIODS, signed_in: BOOLEAN },
  billing_period_toggled: { billing_period: BILLING_PERIODS },
  contact_clicked: { surface: ['pricing', 'billing'] },
  profile_changed: { field: ['username', 'nickname', 'avatar', 'token_activity', 'computer_name'], result: RESULTS, error_category: ERROR_CATEGORIES },
  invitation_changed: { scope: SCOPES, action: ['created', 'accepted', 'declined', 'cancelled', 'resent'], result: RESULTS, error_category: ERROR_CATEGORIES },
  /** `role` is the new role, only on a role change: a repository role, or an organization's `admin`. */
  member_changed: { scope: SCOPES, action: ['role_changed', 'removed', 'assigned', 'unassigned'], role: ['viewer', 'puller', 'member', 'maintainer', 'owner', 'admin'], result: RESULTS, error_category: ERROR_CATEGORIES },
  team_changed: { action: ['created', 'updated', 'deleted', 'member_added', 'member_removed'], result: RESULTS, error_category: ERROR_CATEGORIES },
  space_created: { kind: ['organization', 'enterprise'], result: RESULTS, error_category: ERROR_CATEGORIES },
  space_deleted: { kind: SCOPES, result: RESULTS, error_category: ERROR_CATEGORIES },
  space_renamed: { kind: SCOPES, result: RESULTS, error_category: ERROR_CATEGORIES },
  /** `value` only for visibility (private, public) and archiving (true, false). */
  repository_setting_changed: { setting: REPOSITORY_SETTINGS, value: ['private', 'public', 'true', 'false'], result: RESULTS, error_category: ERROR_CATEGORIES },
  repository_transferred: { to: ['user', 'organization'], action: ['requested', 'accepted', 'declined', 'completed'], result: RESULTS, error_category: ERROR_CATEGORIES },
  join_request_changed: { direction: ['to_enterprise', 'to_organization'], action: ['requested', 'accepted', 'declined', 'cancelled'], result: RESULTS, error_category: ERROR_CATEGORIES },
  enterprise_setting_changed: {
    setting: ['saml', 'oidc', 'scim', 'domain', 'retention', 'legal_hold', 'audit_sink', 'ip_allowlist', 'access_policy', 'credential_assurance', 'owner_recovery', 'groups', 'profile', 'policy'],
    action: ['configured', 'removed', 'verified', 'tested', 'enabled', 'disabled', 'requested', 'released', 'approved', 'revoked', 'redeemed'],
    result: RESULTS, error_category: ERROR_CATEGORIES,
  },
  organization_setting_changed: { setting: ['profile', 'policy'], result: RESULTS, error_category: ERROR_CATEGORIES },
  setting_change_requested: { scope: ['repository', 'organization'], result: RESULTS, error_category: ERROR_CATEGORIES },
  sessions_view_changed: { selection: SESSIONS_VIEWS },
  note_changed: { action: ['created', 'edited', 'deleted'], result: RESULTS, error_category: ERROR_CATEGORIES },
  session_archived: { action: ['archived', 'restored'], result: RESULTS, error_category: ERROR_CATEGORIES },
  collector_changed: { action: ['named', 'stopped_waiting', 'wait_changed'], result: RESULTS, error_category: ERROR_CATEGORIES },
} as const;

/** Properties every product event carries, set here rather than by the caller. */
export const SHARED_PROPERTIES = { locale: ['en', 'ko'] } as const;

/** The tabs of a repository page, which its route template does not show (they are in the query). */
export const REPOSITORY_TABS = ['sessions', 'members', 'connections', 'settings'] as const;

/** Properties of the page view and the values each may take: the page's language and, on a repository page, its tab. */
export const PAGE_VIEW_PROPERTIES = { locale: SHARED_PROPERTIES.locale, tab: REPOSITORY_TABS } as const;

export type AnalyticsEvent = keyof typeof ANALYTICS_EVENTS;
type Schema<E extends AnalyticsEvent> = typeof ANALYTICS_EVENTS[E];
/** Properties sent only where they apply: an error's category, a member's new role, a repository setting's value. */
type OptionalProperty = 'error_category' | 'role' | 'value';
/** What a caller passes: each listed property with one of its values, and the optional ones only where they apply. */
export type EventProperties<E extends AnalyticsEvent> =
  { [P in Exclude<keyof Schema<E>, OptionalProperty>]: Schema<E>[P] extends readonly (infer V)[] ? V : never }
  & { [P in Extract<keyof Schema<E>, 'error_category'>]?: ErrorCategory }
  & { [P in Extract<keyof Schema<E>, 'role' | 'value'>]?: Schema<E>[P] extends readonly (infer V)[] ? V : never };

type Sink = (event: string, properties: Record<string, string | boolean>) => void;

/** Events sent before the SDK has loaded, kept for it; a build without analytics never loads it, so the queue is capped. */
const QUEUE_LIMIT = 20;
let queue: [string, Record<string, string | boolean>][] = [];
let sink: Sink | null = null;

/**
 * Hands events to the SDK (analytics.ts, once it has loaded), first those sent while it was loading. With `drop`, those
 * are forgotten instead: the visitor declined.
 */
export function setAnalyticsSink(next: Sink | null, drop = false): void {
  sink = next;
  if (drop) queue = [];
  if (!next) return;
  const pending = queue;
  queue = [];
  for (const [event, properties] of pending) next(event, properties);
}

/** The language of the page, as every event reports it. */
export function currentLocale(): 'en' | 'ko' {
  if (typeof document === 'undefined') return 'en';
  return document.documentElement.lang === 'ko' ? 'ko' : 'en';
}

/** Sends a product event. It never throws; without analytics in the build it does nothing that leaves the page. */
export function track<E extends AnalyticsEvent>(event: E, properties: EventProperties<E>): void {
  const payload: Record<string, string | boolean> = { ...(properties as Record<string, string | boolean>), locale: currentLocale() };
  try {
    if (sink) sink(event, payload);
    else if (queue.length < QUEUE_LIMIT) queue.push([event, payload]);
  } catch {
    // Analytics never breaks the app.
  }
}

/** The copy handler of a setup command or address: counts it with where it was and whether the browser copied it. */
export function copiedSetup(surface: EventProperties<'setup_command_copied'>['surface']): (outcome: 'copied' | 'selected') => void {
  return (outcome) => track('setup_command_copied', { surface, result: outcome });
}

/** The copy handler of any other command or value: counts it with what it was and whether the browser copied it. */
export function copiedCommand(command: EventProperties<'command_copied'>['command']): (outcome: 'copied' | 'selected') => void {
  return (outcome) => track('command_copied', { command, result: outcome });
}

type OutcomeEvent = { [E in AnalyticsEvent]: 'result' extends keyof Schema<E> ? E : never }[AnalyticsEvent];
type WithoutOutcome<E extends AnalyticsEvent> = Omit<EventProperties<E>, 'result' | 'error_category'>;

/** Counts a change that succeeded. */
export function trackSuccess<E extends OutcomeEvent>(event: E, properties: WithoutOutcome<E>): void {
  track(event, { ...properties, result: 'success' } as unknown as EventProperties<E>);
}

/** Counts a change that failed, with the category of its error. */
export function trackFailure<E extends OutcomeEvent>(event: E, properties: WithoutOutcome<E>, error: unknown): void {
  track(event, { ...properties, result: 'failure', error_category: errorCategory(error) } as unknown as EventProperties<E>);
}

/** `run`, counting its outcome: for a mutation whose variables are the work to do. */
export function countedRun<E extends OutcomeEvent, T>(event: E, properties: WithoutOutcome<E>, run: () => Promise<T>): () => Promise<T> {
  return async () => {
    try {
      const result = await run();
      trackSuccess(event, properties);
      return result;
    } catch (error) {
      trackFailure(event, properties, error);
      throw error;
    }
  };
}

/**
 * A useMutation `onSettled` handler that counts the outcome of a change. `properties` may depend on the mutation's
 * variables and result, and returns null for a change that is not counted. `then` is the mutation's own `onSettled`, run after.
 */
export function trackedOutcome<E extends OutcomeEvent, V = unknown>(
  event: E, properties: WithoutOutcome<E> | ((variables: V, data: unknown) => WithoutOutcome<E> | null), then?: () => unknown,
) {
  return {
    onSettled: (data: unknown, error: Error | null, variables: V) => {
      const p = typeof properties === 'function' ? (properties as (v: V, d: unknown) => WithoutOutcome<E> | null)(variables, data) : properties;
      if (p) {
        if (error) trackFailure(event, p, error);
        else trackSuccess(event, p);
      }
      return then?.();
    },
  };
}

/** The category of an error: an API answer by its status, a network failure as such, anything else as unknown. */
export function errorCategory(error: unknown): ErrorCategory {
  if (error && typeof error === 'object' && 'status' in error && typeof (error as { status: unknown }).status === 'number') {
    const status = (error as { status: number }).status;
    if (status === 0) return 'network';
    if (status >= 500) return 'server';
    if (status === 401 || status === 403) return 'refused';
    if (status >= 400) return 'client';
  }
  if (error instanceof TypeError) return 'network';
  return 'unknown';
}

/** Whether a value is one the property may take on this event (or on every event). */
export function allowedValue(event: string, property: string, value: unknown): boolean {
  if (!isProductEvent(event)) return false;
  const own = (table: object, key: string): readonly unknown[] | undefined =>
    Object.prototype.hasOwnProperty.call(table, key) ? (table as Record<string, readonly unknown[]>)[key] : undefined;
  const values = own(ANALYTICS_EVENTS[event], property) ?? own(SHARED_PROPERTIES, property);
  return !!values && values.includes(value);
}

/** Whether a value is one the page view's property may take. */
export function allowedPageViewValue(property: string, value: unknown): boolean {
  if (!Object.prototype.hasOwnProperty.call(PAGE_VIEW_PROPERTIES, property)) return false;
  return (PAGE_VIEW_PROPERTIES as Record<string, readonly unknown[]>)[property].includes(value);
}

/** Whether this is a product event of the app. */
export function isProductEvent(event: string): event is AnalyticsEvent {
  return Object.prototype.hasOwnProperty.call(ANALYTICS_EVENTS, event);
}
