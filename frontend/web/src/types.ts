// Backend wire(snake_case) and 1:1 type. (No separate mapping, use as is)

export interface User {
  id: string;
  email: string;
  name: string;
/** Global unique personal namespace handle — first URL segment. Changes are heavy (warning needed). */
  username: string;
/** Display alias — URL agnostic, free to change */
  nickname?: string;
/** Profile picture data URL (data:image/…;base64,…). Fallback to initials if none */
  avatar?: string;
/** UI display language personal setting (ko|en). Fallback to client browser detection if none */
  locale?: string;
/** Whether others see this person's token activity on their profile. Missing on a server that has no such setting. */
  show_token_activity?: boolean;
/** Whether other readers are told the names of this person's computers. Off by default; missing on a server that has no such setting. */
  show_computer_name?: boolean;
/** What this person last said of advertising by e-mail, and when. Missing when they were never asked, or never answered. */
  marketing_consent?: { consented: boolean; at: string };
}

/** Allowlist user field for anonymous/profile public endpoint. No account ID, email, or personal settings. */
export interface PublicUser {
  name: string;
  username: string;
  nickname?: string;
  avatar?: string;
  created_at: string;
}

/** Output tokens on one local day of the viewer; only days above zero are sent. */
export interface TokenActivityDay {
  date: string;
  tokens: number;
  estimated?: boolean;
}

/**
 * A person's output tokens per day, from GET /public/users/{username}/token-activity.
 * `view` is "uploader" when the viewer is that person (whole sessions) and "open"
 * for everyone else (only the pushed parts of repositories the viewer can open).
 * `hidden` is true when the person shows their token activity to nobody else.
 */
export interface TokenActivity {
  measure: 'output_tokens';
  view: 'uploader' | 'open';
  /** The zone the days are counted in: UTC when the one asked for is unknown. */
  tz: string;
  from: string;
  to: string;
  days: TokenActivityDay[];
  total: number;
  hidden: boolean;
}

export interface Repository {
  /** Id of the repository's content, for a caller who may read it. Absent without content, and from a server before it told the id: `repos` names it then. */
  context_repo_id?: string;
  /** Server-computed direct/team/Organization Owner permission for the caller. */
  effective_role?: '' | 'viewer' | 'puller' | 'member' | 'maintainer' | 'owner';
  can_transfer_ownership?: boolean;
  /** Server-computed: the caller may delete this repository. Absent or false shows no delete control. */
  can_delete?: boolean;
  id: string;
  name: string;
  owner_id: string;
/** Namespace that owns the canonical URL. Empty only for legacy records. */
  owner_namespace_id?: string;
/** Unique URL segment for owner (automatically generated from name) */
  slug: string;
/** Owner handle normalization (for URL assembly) */
  owner_username: string;
/** Scope — 'public' | 'private' (empty value also private) */
  visibility?: 'private' | 'public';
/** .cxtsecrets config permission — ''|'members' (role-based = maintainer and above) | 'owner' */
  secrets_policy?: string;
/** Team settings upload permission; values have the same meaning as the backend enum. */
  settings_policy?: string;
/** Synchronize GitHub public status (locks manual visibility setting when enabled) */
  gh_visibility_sync?: boolean;
  gh_synced_at?: string;
/** Archive (read-only) — 403 for write attempts by viewers exceeding the limit */
  archived?: boolean;
/** Alert webhook (Slack incoming webhook compatibility) */
  webhook_url?: string;
/** Default role for public members (including anonymous) — '' (viewer) | 'viewer' | 'puller' */
  public_role?: string;
/** Days the server keeps a replaced session report; absent = kept with no time limit. */
  replaced_report_retention_days?: number;
  created_at: string;
}

/** Allowlist repository field for public endpoints. No operational policy or webhook capability. */
export interface PublicRepository {
  /** Id of the repository's content, for a caller who may read it. Absent without content, and from a server before it told the id: `repos` names it then. */
  context_repo_id?: string;
  id: string;
  name: string;
  slug: string;
  owner_username: string;
  visibility?: 'private' | 'public';
  public_role?: 'viewer' | 'puller';
  archived?: boolean;
  created_at: string;
}

export type OrganizationRole = 'member' | 'admin' | 'owner';

export interface Organization {
  effective_role?: OrganizationRole;
  /** Server-computed: the caller may delete this organization. Absent or false shows no delete control. */
  can_delete?: boolean;
  id: string;
  namespace_id: string;
  name: string;
  slug: string;
  logo?: string;
  created_by: string;
  created_at: string;
}

export interface PublicOrganization {
  name: string;
  slug: string;
  repositories: PublicRepository[];
  /** These three are told to the organization's members only. */
  id?: string;
  logo?: string;
  created_at?: string;
  /**
   * GET /public/namespaces/{slug} only: the viewer's role in the organization, '' when the viewer is
   * signed out or not a member. Absent from older servers and from GET /public/organizations/{slug}.
   */
  viewer_role?: OrganizationRole | '';
}

/** A person's profile: GET /public/users/{username}. */
export interface PublicProfile {
  user: PublicUser;
  repositories: PublicRepository[];
}

/** What a profile address (/<name>) names, GET /public/namespaces/{slug}: the person's or the organization's own answer, and which it is. */
export type PublicNamespace = ({ kind: 'user' } & PublicProfile) | ({ kind: 'organization' } & PublicOrganization);

export interface OrganizationMembership {
  organization_id: string;
  user_id: string;
  role: OrganizationRole;
  user?: User;
  created_at: string;
}

export interface OrganizationPolicy {
  organization_id: string;
  repository_creation: 'admins' | 'members';
  default_repository_visibility: 'private' | 'public';
  default_repository_role?: '' | import('./roles').Role;
  allow_public_repositories: boolean;
  break_glass_enabled: boolean;
  break_glass_max_minutes: number;
  updated_by?: string;
  updated_at: string;
}

export interface OrganizationAuditEvent {
  correlation_id?: string;
  id: string;
  organization_id: string;
  actor_id: string;
  action: string;
  target_type?: string;
  target_id?: string;
  reason?: string;
  created_at: string;
}

/** Update repository settings (owner only) */
export interface RepositoryPatch {
  visibility?: 'private' | 'public';
  secrets_policy?: 'members' | 'owner';
  settings_policy?: 'members' | 'owner';
  gh_visibility_sync?: boolean;
  archived?: boolean;
  webhook_url?: string;
  slug?: string;
  public_role?: 'viewer' | 'puller';
  /** Days to keep replaced session reports; 0 = keep with no time limit. */
  replaced_report_retention_days?: number;
  /** Gives the new slug when it is the old address of a repository that moved away. */
  take_over_address?: boolean;
}

export interface Membership {
  role: string;
  user_id: string;
  user?: User;
}

export interface Invite {
  token: string;
  repository_id: string;
  email: string;
  role: string;
  status: string;
  created_at?: string;
  expires_at?: string;
}

export interface Repo {
  id: string;
  remote_url: string;
/** Git remote of the code (GitHub or another host), linked from the Connected tab */
  git_remote_url?: string;
  description?: string;
  website?: string;
  topics?: string[] | null;
}

/** Team default settings bundle upload payload */
export interface SettingsUpload {
  files: { path: string; content_b64: string }[];
}

/** CIR event block (text / tool_use / tool_result / thinking, etc.) */
interface CIRBlock {
  type: string;
  text?: string;
  name?: string;
}

export interface DocViewEvent extends CIREvent {
  deferred?: boolean;
  event_index?: number;
  event_bytes?: number;
  /**
   * Of a deferred tool call or result, when the server read it: the call's argument (a command's first line, a path or
   * a pattern) or the result's first line, cut short. With it come provider_tool_name and is_error.
   */
  head?: string;
}

export interface DocFragmentPage {
  event_index: number;
  byte_offset: number;
  next: number;
  total_bytes: number;
  json_fragment: string;
}

export interface CIREvent {
  kind: string;
  id?: string;
  ts?: string;
  seq?: number;
/** Explicitly modeled provider-local replay identity (CIR v2). */
  provider_metadata?: { turn_id?: string; create_time?: number };
  role?: string;
  blocks?: CIRBlock[];
/** tool_call: Regular/tool name + input (original strings like Edit's old/new preserved) */
  tool_name?: string;
  provider_tool_name?: string;
  input?: Record<string, unknown>;
  call_id?: string;
/** tool_result: Tool output (string, object, or provider content block array) */
  output?: unknown;
/** tool_result: the tool refused or failed the call */
  is_error?: boolean;
/** reasoning: Plain text summary (separate from locked original text) */
  redacted_summary?: string;
/** Summary message created by agent compression (claude isCompactSummary / codex compacted.message) */
  compact_summary?: boolean;
/** A message one agent sent another (CIR v2). An agent_author starting with "harness:" names the coding tool: the message is its notice. */
  agent_message?: boolean;
  agent_author?: string;
  agent_recipient?: string;
/** compaction: provider-visible replacement context, kept nested so archival events remain lossless without duplicate rendering */
  replacement?: CIREvent[];
/** false means the nested projection is partial and archival replay is authoritative */
  replacement_complete?: boolean;
/** reasoning/compaction provider-locked opaque state */
  locked?: { provider?: string; scheme?: string; blob?: string };
}

export interface StorageUsageReport {
  namespace_id: string;
  policy: { plan: '' | 'free' | 'team' | 'enterprise' | 'basic' | 'pro' | 'enterprise_pool'; included_bytes: number; pay_as_you_go: boolean; max_bytes: number | null; grace_bytes: number; grace_until: string | null };
  policy_revision: number;
  current_bytes: number;
  excess_bytes: number;
  state: 'metering' | 'active' | 'warning' | 'overage' | 'grace' | 'read_only';
  metered_since: string | null;
  period_start: string;
  period_end: string;
  overage_byte_hours: string;
  entries: { sequence: number; delta_bytes: number; bytes_after: number; reason: string; occurred_at: string }[];
}

export interface NotificationJob {
  id: string;
  repository_id: string;
  kind: string;
  text: string;
  state: 'pending' | 'running' | 'retrying' | 'delivered' | 'attention';
  attempts: number;
  version: number;
  reason?: string;
  http_status?: number;
  created_at: string;
  updated_at: string;
  next_attempt: string;
  lease_until: string;
}

export interface Team {
  id: string; organization_id: string; name: string; slug: string; description?: string; created_at: string;
  can_manage: boolean; can_delete: boolean;
}
export interface TeamMembership { source?: 'github'; team_id: string; organization_id: string; user_id: string; role: 'member' | 'maintainer'; created_at: string }
export interface TeamRepositoryGrant { team_id: string; organization_id: string; repository_id: string; role: import('./roles').Role; created_at: string }
export interface EnterprisePolicy { repository_creation: 'admins' | 'members'; allow_public_repositories: boolean; allow_break_glass: boolean }
export interface Enterprise { can_delete?: boolean; id: string; name: string; slug: string; logo?: string; policy: EnterprisePolicy; created_by: string; created_at: string }
export interface EnterpriseMembership { user?: Pick<User, 'id' | 'username' | 'name' | 'nickname'>; enterprise_id: string; user_id: string; role: 'owner' | 'admin' | 'member'; created_at: string }
export interface EnterpriseAuditEvent { id: string; enterprise_id: string; actor_id: string; action: string; target_id: string; created_at: string }

export interface CollaborationInvitation {
 email_enabled?: boolean;
 email_status?: 'not_sent' | 'queued' | 'sending' | 'retrying' | 'accepted' | 'attention' | 'cancelled';
 email_reason?: string;
 id: string;
 kind: 'organization' | 'enterprise';
 space_id: string;
 space_name: string;
 space_path: string;
 email: string;
 recipient_id?: string;
 role: OrganizationRole;
 status: 'pending' | 'accepted' | 'revoked' | 'expired';
 created_at: string;
 expires_at: string;
 updated_at: string;
}

/** A request to move a repository to another creator (the account or organization whose name is in its address). Only an acceptance moves it. */
/** A request for an organization to join an enterprise: one side asks, an owner of the other answers. */
export interface EnterpriseJoinRequest {
 id: string;
 enterprise_id: string;
 enterprise_slug: string;
 enterprise_name: string;
 organization_id: string;
 organization_slug: string;
 organization_name: string;
 asked_by: 'enterprise' | 'organization';
 /** A pending request past expires_at reads as expired. */
 status: 'pending' | 'accepted' | 'declined' | 'cancelled' | 'expired';
 created_by: string;
 resolved_by?: string;
 created_at: string;
 expires_at: string;
 updated_at: string;
 can_answer: boolean;
 can_cancel: boolean;
}
export interface EnterpriseJoins { incoming: EnterpriseJoinRequest[]; sent: EnterpriseJoinRequest[] }
/** What an enterprise's owners and admins see of one of its organizations. */
export interface EnterpriseOrganizationUsage { organization_id: string; namespace_id: string; slug: string; name: string; people: number; repositories: number; current_bytes: number }
export interface EnterpriseAssignment { user_id: string; organizations: { organization_id: string; role: 'owner' | 'admin' | 'member' }[] }

export interface RepositoryTransfer {
 id: string;
 repository_id: string;
 repository_name: string;
 source_namespace_id: string;
 /** The creator's slug when the request was made. */
 source_slug: string;
 repository_slug: string;
 destination_namespace_id: string;
 destination_slug: string;
 destination_kind: 'user' | 'organization';
 /** A pending request past expires_at reads as expired. */
 status: 'pending' | 'accepted' | 'declined' | 'cancelled' | 'expired';
 created_by: string;
 resolved_by?: string;
 created_at: string;
 expires_at: string;
 updated_at: string;
 /** The viewer may accept or decline it. */
 can_answer: boolean;
 /** The viewer may withdraw it. */
 can_cancel: boolean;
 /** What the repository holds now, where storage is counted. */
 repository_bytes?: number;
 /** For the side that answers only: what the destination holds, and its policy's cap (0: none). */
 destination_bytes?: number;
 destination_limit_bytes?: number;
}
export interface RepositoryTransfers { incoming: RepositoryTransfer[]; outgoing: RepositoryTransfer[] }

export interface MCPApplication { client_id:string; name:string; scope:string; created_at:string; expires_at:string }
/** An upload token, without its secret. */
export interface UploadToken { id: string; user_id: string; name: string; hint: string; created_at: string; last_used_at?: string; last_machine?: string; revoked_at?: string }
/** A new upload token with its secret, which is shown this once. */
export interface CreatedUploadToken extends UploadToken { token: string }
export interface AccountAuditEvent { grant_id?:string; id:string; user_id:string; client_id:string; action:string; created_at:string }

// Anchored sessions: a coding-agent session cut at the commits it made, as the
// uploader's CLI read it from the records the tools and Git left behind.
export type AnchoredProvider = 'claude' | 'codex';
export type AnchoredLinkRule = 'printed-number' | 'same-folder-and-time' | 'holds-written-files';
type AnchoredSpawnRule = 'tool-call' | 'start-time';
type AnchoredPlaceRule = 'recorded-by-tool' | 'head-log' | 'current-branch' | 'folder-no-longer-a-worktree';
/** A part of one session. `first_event` and `events` are absent when zero. */
export interface AnchoredRange {
  first: string; last: string; first_ordinal: number; last_ordinal: number; commands: number;
  started_at?: string; ended_at?: string; first_event?: number; events?: number;
}
/**
 * Where a part of a session was worked: a cloud session (Claude Code on the web), Claude Code on a computer, Codex, or
 * a place its records do not name. `session` is the cloud session's address, when its own session uploaded the report;
 * `computer` is given only to the session's uploader, and only when they chose to send it.
 */
export interface AnchoredOrigin { kind: 'cloud' | 'local' | 'codex' | 'unknown'; session?: string; computer?: string }
/** `session`: the cloud session the commit's Claude-Session trailer names, the session that made the commit. */
export interface AnchoredCommit { sha: string; rule: AnchoredLinkRule; created_at?: string; authored_at?: string; author_email?: string; subject?: string; session?: string }
/**
 * The end of a session that teammates of its author read before it is pushed, because the author shows it in this
 * repository. `since`: when the first of it was said. `first_event`: where it begins. `open`: its events, each range as
 * its first event and the one after its last; what lies between is what everybody reads, or what repeats the earlier
 * conversation, which is not shown. A teammate is told `open` with the session itself, not in a list. The author is told
 * the first two.
 */
export interface AnchoredShown { since: string; first_event: number; last_turn_event?: number; open?: [number, number][] }
/**
 * Set in what another member reads of a part. `members_only`: it, or its end, is not pushed; its author shows it to
 * teammates. `before_hidden`: its beginning is not shown, and its range and its start are those of the end that is.
 */
interface AnchoredTeammatePart { members_only?: boolean; before_hidden?: boolean }
/** `hidden` is set in what another member reads of a session: the segment is not open and keeps only its place. */
interface AnchoredSegment extends AnchoredRange, AnchoredTeammatePart { closes_turn: boolean; commits: AnchoredCommit[]; hidden?: boolean; origin?: AnchoredOrigin }
export interface AnchoredPlace { worktree: string; branch?: string; removed?: boolean; rule: AnchoredPlaceRule }
/**
 * `partial` is set in what another member reads of a session: the part is open up to here and goes on. With
 * `members_only` too, what is shown after that begins at the body's `shown`.
 */
/** `turns`: where each turn of the part begins. Only in the caller's own session, from a CLI that marks them. */
interface AnchoredUncommitted extends AnchoredRange, AnchoredTeammatePart {
  places: AnchoredPlace[]; unplaced: boolean; partial?: boolean; origin?: AnchoredOrigin;
  turns?: { first_ordinal: number; first_event?: number; started_at?: string }[];
}
/** `call_id`: the parent's tool call that spawned the session, as the parent's conversation names it. Only with rule tool-call. */
interface AnchoredSpawn { at_record: string; at_ordinal: number; rule: AnchoredSpawnRule; call_id?: string }
export interface AnchoredAgentCall { tool: string; from: string; to: string[]; status?: string; at?: string; record?: string }
/** The conversation of a session. `doc` is given to the uploader only; everyone reads the conversation through the session. */
interface AnchoredContent { events: number; parts?: { doc: string; identity?: string; events: number }[] }
/** The title a session has in its tool: one a person gave it, or one the tool made. There is none where the reader may not read it. */
export interface AnchoredTitle { text: string; by: 'person' | 'tool'; at_ordinal?: number }
export interface AnchoredSessionBody {
  title?: AnchoredTitle;
  rule_version: number; sub: boolean; parent?: string; spawn?: AnchoredSpawn; scope: 'working-folder' | 'origin-url'; machine?: string;
  started_at?: string; ended_at?: string; records: number; commands: number; copied_records: number; copied_from?: string[]; file_copies?: number;
  segments: AnchoredSegment[]; uncommitted?: AnchoredUncommitted; agent_calls?: AnchoredAgentCall[]; content?: AnchoredContent; shown?: AnchoredShown;
}
export interface AnchoredSession {
  repo_id: string; provider: AnchoredProvider; session_id: string; uploader: string; revision: number; body_hash: string;
  created_at: string; updated_at: string; body: AnchoredSessionBody;
  /** Present while the session is archived. `archived_by` is given to the session's uploader only. */
  archived_at?: string; archived_by?: string;
}
/** Whether a session is archived after a request to archive or restore it. */
export interface AnchoredSessionArchive { archived: boolean; archived_at?: string }
interface AnchoredSummaryCommit {
  sha: string; segment_no: number; rule: AnchoredLinkRule; subject?: string; created_at?: string; authored_at?: string;
  /** True when the remote holds the commit; otherwise `copies` names the remote commits that are copies of it. */
  on_remote?: boolean; copies?: string[];
  /** The cloud session the commit's Claude-Session trailer names, and where the segment the commit ends was worked. */
  session?: string; origin?: AnchoredOrigin;
  /**
   * Given only in the caller's own summaries, by a server that tells them: whether the segment is open to the team;
   * when it is not, whether some of its records are, as a range stored while the session was cut another way opens
   * them; and whether the publication rule opens it while the server has not stored that yet.
   */
  open?: boolean; open_part?: boolean; opens_unstored?: boolean;
  /** Another member's commit that is not pushed: its segment, or the end of it, is read because its author shows it. */
  members_only?: boolean;
}
/**
 * What opened a run of a session's records: a commit on the remote, or the parent that spawned it. A server stores
 * `branch-push` only for what a branch push opened before it stopped opening that way, and never gives it as what is
 * open: such a range counts for nobody but the uploader.
 */
export interface AnchoredPublicationReason { kind: 'commit' | 'branch-push' | 'spawned'; commit?: string; branch?: string; parent?: string; at_record?: string; at_ordinal?: number }
/**
 * The part after the last commit. The fields from `open` on are given only in the caller's own summaries, by a server
 * that tells them: how much of the part is open to the team and what opened it; whether the publication rule opens more
 * of it than is stored, all of it (`whole`) or more of its beginning (`partial`); and of a part open in part, stored or
 * not, how many turns begin after what is open, which open once their work is committed and pushed, and when the first
 * of them began. A push of a branch the part passed through opens none of it.
 */
interface AnchoredSummaryUncommitted {
  commands: number; started_at?: string; ended_at?: string; places: AnchoredPlace[]; unplaced: boolean; origin?: AnchoredOrigin;
  open?: 'whole' | 'partial' | 'none'; open_by?: AnchoredPublicationReason; held_turns?: number; held_from?: string; opens_unstored?: 'whole' | 'partial';
  /** Another member's part, or the end of it, that is read because its author shows it. */
  members_only?: boolean;
}
/**
 * `call_id` is given only to a reader who may read the parent at the spawn point. `open`, given only in the caller's
 * own summaries, says whether the parent is open to the team at that point.
 */
interface AnchoredSummarySpawn { segment_no?: number; uncommitted?: boolean; rule: AnchoredSpawnRule; call_id?: string; open?: boolean }
export interface AnchoredSessionSummary {
  provider: AnchoredProvider; session_id: string; parent?: string; sub: boolean; revision: number; body_hash: string;
  title?: AnchoredTitle;
  records: number; commands: number; segments: number; machine?: string; started_at?: string; ended_at?: string; content: boolean;
  commits: AnchoredSummaryCommit[]; uncommitted?: AnchoredSummaryUncommitted; spawned_in?: AnchoredSummarySpawn; updated_at: string;
  /** The account the session belongs to. `shared` is true when that is another member: the summary then holds only what is open to the team. */
  uploader?: string; shared?: boolean;
  /** The uploader's public handle, given with a session that is not the caller's. */
  uploader_name?: string; uploader_display_name?: string;
  /** Present for an archived session: it is listed only among the archived sessions. */
  archived_at?: string;
  /** What teammates read of it before it is pushed; absent when there is nothing. */
  shown?: AnchoredShown;
}
/**
 * What a CLI wrote of a session when the session made a commit. It is read under the rule of the segment that ends at
 * the commit: by the uploader always, by anyone else once the commit is pushed.
 */
export interface AnchoredSummary {
  repo_id: string; provider: AnchoredProvider; session_id: string; commit: string; body_hash: string;
  /** `tasks_authoritative`: the open tasks are the tool's own list, not what a CLI picked out of the conversation. */
  body: { summary: string; key_facts: string[]; open_tasks: string[]; tasks_authoritative?: boolean };
  created_at: string; updated_at: string; segment_no?: number; uploader?: string; uploader_name?: string;
}
/**
 * One thing a search of the sessions tab found the query in. `kind` says which: a pull request, a branch, a commit, a
 * part of a session's conversation, or a manual note.
 */
export interface AnchoredSearchHit {
  kind: 'pull' | 'branch' | 'commit' | 'segment' | 'note';
  title: string; snippet?: string; at?: string;
  pull?: number; branch?: string; commit?: string;
  provider?: AnchoredProvider; session_id?: string; segment_no?: number; rest?: boolean; event?: number;
  note_id?: string; target?: AnchoredNoteTarget;
  /** The hit is in what the session's author shows teammates before it is pushed. */
  shown?: AnchoredShown;
}
/** `truncated` is true when more was found than is listed, or not everything could be searched. `match` is there when nothing has the query as one phrase and it was looked for by `words`. */
export interface AnchoredSearchResult { hits: AnchoredSearchHit[]; truncated: boolean; match?: 'message' | 'segment' | 'some'; words?: string[] }
/** `shown` and `after_last_commit` are given to a teammate of the author: where the session goes on after this commit in what is not pushed. */
export interface AnchoredCommitSegment {
  provider: AnchoredProvider; session_id: string; segment_no: number; rule: AnchoredLinkRule; segment: AnchoredSegment;
  shown?: AnchoredShown; after_last_commit?: { from: number; until: number; last_turn_event: number; last_at: string };
}
/**
 * Whether the reader shows teammates, in one repository, what is said in their sessions from `since` on before it is
 * pushed. `ended_at`: a change of the repository or of the reader's membership turned it off then, not the reader.
 */
export interface RestShareState { on: boolean; since?: string; ended_at?: string }
interface BranchEvidence { kind: 'registered' | 'hosting-push'; account?: string; source?: string }
export interface BranchLifetime {
  repo_id: string; ledger_id: string; name: string; opened_at: string; opened_by: BranchEvidence; closed_at?: string; closed_by?: BranchEvidence;
  linked: { id: string; linked_at: string; by: BranchEvidence }[];
  reopenings?: { closed_at: string; closed_by: BranchEvidence; reopened_at: string; reopened_by: BranchEvidence; name?: string }[];
}
/** What a manual note is attached to. Exactly the fields of its kind are present. */
export type AnchoredNoteTarget =
  | { kind: 'commit'; commit: string }
  | { kind: 'branch'; branch: string; ledger_id?: string }
  | { kind: 'worktree'; worktree: string; machine?: string };
/** What a person wrote about a commit, a branch or a worktree. Kept apart from captured sessions. */
export interface AnchoredNote {
  repo_id: string; id: string; target: AnchoredNoteTarget; author: string; body: string; created_at: string; updated_at: string;
  /** The author's public handle, as the server gives it with a listed note. */
  author_name?: string;
}
/** A working folder of the repository on one of the caller's machines, by name. */
export interface ReportedWorktree { machine?: string; name: string; branch?: string; removed: boolean; first_seen_at: string; last_seen_at: string }
/** Commits, branches and pull requests as the server read them from the hosting provider. */
/** `head` is the newest commit of the push the server was reading when it first stored the commit; absent when it came with no push the server saw. */
/**
 * `copies`: the other stored commits with the same author, author time and subject, which a rebase, a force-push or a
 * cherry-pick made of this one, or this one of them. A server from before it does not send it.
 */
export interface RemoteCommit {
  sha: string; parents: string[]; author_name?: string; authored_at: string; committed_at: string; subject: string; head?: string; copies?: string[];
}
/** A collector is the program of cxt that uploads sessions from one computer. `run_error` is given to its owner only; `by`, `machine` and `cxt_version` to signed-in readers only. */
/**
 * A collector as the reader is told of it. `id` is given to a reader who is signed in. It is named by the first of
 * `name` (what its member called it), the title of `session` (the cloud session it runs in, given only when the reader
 * may read that session), and `machine`, or for a collector in a cloud session "Cloud session" and `cloud`.
 */
export interface PushCollector {
  id?: string; by?: string; by_name?: string; name?: string; machine?: string; cxt_version?: string; heard_at: string;
  cloud?: string; session?: { provider: string; session_id: string }; short_lived?: boolean;
  /** Someone stopped waiting for it in this repository; its next report clears it. */
  stopped?: boolean;
  failing: boolean; run_error?: string; own: boolean;
}
/**
 * Where a push came from. `cxt`: a computer where cxt runs made it and its collector has ended a run well since.
 * `cxt_error`: such a computer made it and its collector has only failed since. `unknown`: it still waits, until
 * `wait_until`, for the collectors in `waiting`. `no_cxt`: no collector claims it and it waits for none any more;
 * `silent` names the collectors that were active in the week before it and have said nothing since.
 * `collector`, `waiting` and `silent` are positions in the view's `collectors`.
 */
export interface PushOrigin {
  branch: string; sha: string; at: string; state: 'cxt' | 'cxt_error' | 'no_cxt' | 'unknown'; collector?: number; claimed_at?: string;
  waiting?: number[]; wait_until?: string; silent?: number[];
}
/** `wait_days`: how many days after it a push nobody claimed waits for its collectors, 0 to 30. */
export interface PushOriginView { collectors: PushCollector[]; pushes: PushOrigin[]; wait_days?: number }
/**
 * Whether the server reads the repository on GitHub through the GitHub App. `connected`: an installation in
 * use was told to read it. `not_connected`: it is not. `not_configured`: the server has
 * no GitHub App. `connect_url` is the page where the repository is paired. A maintainer of the repository is also told,
 * while it is connected, `github_repository` (the repository on GitHub it is read from) and `connected_through` (the
 * CXTHub owner space whose connection pairs it); older servers send neither.
 */
export interface GitHubRepositoryConnection {
  state: 'connected' | 'not_connected' | 'not_configured'; connect_url?: string;
  github_repository?: string; connected_through?: string;
}
export interface RemoteBranch { name: string; sha: string }
export interface RemotePull {
  number: number; title: string; state: 'open' | 'closed' | 'merged'; head_ref: string; head_sha: string; base_ref: string;
  merge_sha?: string; fork?: boolean; commits: string[]; truncated?: boolean; updated_at: string;
}
/**
 * One page. `branches`, `pulls`, `default_branch`, `synced_at` and `complete` come with the first page only. `complete`:
 * the server has read all of the history, so a commit this page does not hold is on a page further down.
 */
export interface RemoteGitView { default_branch?: string; synced_at?: string; complete?: boolean; branches?: RemoteBranch[]; pulls?: RemotePull[]; commits: RemoteCommit[]; next?: string }

/** What a setting change request is about: POST /repositories/{id}/setting-requests or /organizations/{id}/setting-requests. */
export type SettingChangeKind = 'repository' | 'organization';

/** A setting change request as the server records it; it never names who was asked. */
export interface SettingChangeRequest {
  id: string;
  kind: SettingChangeKind;
  target_id: string;
  setting: string;
  value: string;
  message?: string;
  created_at: string;
}

/** A setting change request as its recipient reads it: GET /setting-requests/{id}. */
export interface SettingChangeRequestView {
  id: string;
  kind: SettingChangeKind;
  target_id: string;
  target_name: string;
  target_path: string;
  setting: string;
  value: string;
  message?: string;
  requester_username: string;
  created_at: string;
}
