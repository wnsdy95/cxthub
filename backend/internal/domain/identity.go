package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// User · Repository · Membership · Invite Domain (Auth/Multi-tenancy). schemas/db/migrations/0002.
// Visibility boundary = Repository. repo belongs to exactly one repository.

// MemberRole represents a role within a repository (distinct from Role in cir.go).
//
// 5-tier ladder (GitLab equivalent) — Role is a "layer boundary" (serial AND gate front), and
// policy-specific actions (SecretsPolicy, etc.) narrow it further behind (separation of truth).
//
//	viewer     read-only (web context·graph·member list)
//	puller     + local synchronization of team assets (settings/secrets pull, session object pull)
//	member     + context write (push/ref/memory — "git write follows")
//	maintainer + write to team shared assets (.cxtsecrets·team settings·About·invite creation)
//	owner      + management (repository settings·member management·transfer ownership to creator)
type MemberRole string

const (
	RoleViewer     MemberRole = "viewer"
	RolePuller     MemberRole = "puller"
	RoleMember     MemberRole = "member"
	RoleMaintainer MemberRole = "maintainer"
	RoleOwner      MemberRole = "owner"
)

// RoleRank is the role rank (higher value indicates greater permissions). Unknown values default to 0 — conservative rejection.
func RoleRank(r MemberRole) int {
	switch r {
	case RoleViewer:
		return 1
	case RolePuller:
		return 2
	case RoleMember:
		return 3
	case RoleMaintainer:
		return 4
	case RoleOwner:
		return 5
	default:
		return 0
	}
}

// AtLeast checks if r is at least the min permission level.
func (r MemberRole) AtLeast(min MemberRole) bool { return RoleRank(r) >= RoleRank(min) }

// ValidRole validates if the role value is within the 5-tier ladder.
func ValidRole(r MemberRole) bool { return RoleRank(r) > 0 }

// InviteStatus represents the invite status.
type InviteStatus string

const (
	InvitePending  InviteStatus = "pending"
	InviteAccepted InviteStatus = "accepted"
	InviteRevoked  InviteStatus = "revoked"
)

// ValidInviteStatus reports whether an invite status may be persisted. Unknown values must be
// rejected before they participate in authorization decisions.
func ValidInviteStatus(status InviteStatus) bool {
	switch status {
	case InvitePending, InviteAccepted, InviteRevoked:
		return true
	default:
		return false
	}
}

// User is authenticated via Firebase (id = Firebase uid, dev mode is "dev:<email>").
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	// Username is a global unique personal namespace handle — the first URL segment.
	// Automatically generated on first login from email localpart (with -2, -3, ... on collision).
	// Changing it affects URL, CLI remote (rare change — see UpdateProfile).
	Username string `json:"username"`
	// Nickname is a display alias — unrelated to URL, can be freely changed at any time (light change).
	Nickname string `json:"nickname,omitempty"`
	// Avatar is the profile picture — a resized data URL (data:image/…;base64,…).
	// Public info (visible to anyone from the profile). "" = unset (fallback to initials).
	Avatar string `json:"avatar,omitempty"`
	// Locale is the UI display language personal setting (ko|en, "" = unset → client detects browser).
	// Stored in the web switcher, applied by the client on login to ensure consistency across devices.
	Locale    string    `json:"locale,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// ShowTokenActivity is the user's choice whether other viewers see the
	// user's token activity; nil is the default (DefaultShowTokenActivity).
	// It is changed only as a preference (UpdateUserPreferences): storing a
	// user otherwise leaves it as it is stored.
	ShowTokenActivity *bool `json:"show_token_activity,omitempty"`
	// ShowComputerName is the user's choice whether other readers are told
	// the names of the user's computers (computer_name.go); nil is the
	// default (DefaultShowComputerName). Like ShowTokenActivity it is changed
	// only as a preference.
	ShowComputerName *bool `json:"show_computer_name,omitempty"`
}

// PublicName is the name the user's profile shows to every reader: the
// nickname, else the name, else the username.
func (u User) PublicName() string {
	for _, name := range []string{u.Nickname, u.Name, u.Username} {
		if strings.TrimSpace(name) != "" {
			return name
		}
	}
	return ""
}

// ComputerNameShown reports whether other readers are told the names of the
// user's computers.
func (u User) ComputerNameShown() bool {
	if u.ShowComputerName == nil {
		return DefaultShowComputerName
	}
	return *u.ShowComputerName
}

// TokenActivityShown reports whether other viewers see the user's token
// activity.
func (u User) TokenActivityShown() bool {
	if u.ShowTokenActivity == nil {
		return DefaultShowTokenActivity
	}
	return *u.ShowTokenActivity
}

// WithTokenActivitySetting returns the user with its settings spelled out, as
// the user's own account answers it.
func (u User) WithTokenActivitySetting() User {
	shown := u.TokenActivityShown()
	u.ShowTokenActivity = &shown
	computer := u.ComputerNameShown()
	u.ShowComputerName = &computer
	return u
}

// Visibility is the repository public scope. Default is private (empty value is also interpreted as private).
type Visibility string

const (
	VisibilityPrivate Visibility = "private" // Only members can view (default)
	VisibilityPublic  Visibility = "public"  // Anyone can view (GitHub public repo equivalent)
)

// Repository is a multi-tenancy/visibility boundary.
type Repository struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"owner_id"`
	// Slug is a unique URL segment within the owner (GitHub repo name position):
	// /<owner_username>/<slug>. Automatically generated from the name (conflicts resolved with -2, -3, ...).
	Slug string `json:"slug"`
	// OwnerUsername is the unnormalized owner handle (URL composition — avoids user joins on each query).
	OwnerUsername string `json:"owner_username"`
	// OwnerNamespaceID is the personal or organization namespace that owns the
	// URL. OwnerID remains the human repository creator and permission anchor.
	OwnerNamespaceID string `json:"owner_namespace_id,omitempty"`
	// Visibility is the public scope ("" == private). Changes are only possible by the owner.
	Visibility Visibility `json:"visibility,omitempty"`
	// PublicRole is the default role granted to non-members (including anonymous users) in a public repository:
	// ""(=viewer, default) | "viewer" | "puller". viewer=web view only, puller=+local sync (pull).
	// In a private repository, it has no meaning (non-members cannot access). Roles above member are not assignable
	// (non-members cannot write — the upper limit is puller).
	PublicRole string `json:"public_role,omitempty"`
	// SecretsPolicy is the upload permission for .cxtsecrets encrypted text:
	// ""|"members"(role-based = maintainer and above, default) | "owner"(only owner).
	// User-level segmentation is handled by a 5-tier role ladder (specified lists are removed upon role introduction).
	SecretsPolicy string `json:"secrets_policy,omitempty"`
	// SettingsPolicy is the upload permission for team default settings
	// (.claude/.agents/.codex): the value meaning is the same as SecretsPolicy.
	SettingsPolicy string `json:"settings_policy,omitempty"`
	// GHVisibilitySync, when enabled, derives the visibility from the GitHub repo status (manual toggle lock).
	// Rule: Public if the linked GitHub repo has 1 or more and all are public (conservative —
	// if any are private or inaccessible, it becomes private; if there are no GitHub repos, it remains private).
	GHVisibilitySync bool `json:"gh_visibility_sync,omitempty"`
	// GHSyncedAt is the last synchronization timestamp.
	GHSyncedAt *time.Time `json:"gh_synced_at,omitempty"`
	// Archived makes the repository read-only. Because P1 never deletes history, archival is the terminal state.
	// Every operation above viewer returns 403; the owner can unarchive the repository in settings.
	Archived bool `json:"archived,omitempty"`
	// ReplacedReportRetentionDays is how many days the server keeps a session
	// report that a report dropping records replaced, with the conversation
	// documents only it names (AnchoredReplacedReport). Zero, the default,
	// keeps them with no time limit; otherwise it is 1 to
	// MaxReplacedReportRetentionDays. Only a manager of the repository sets it.
	ReplacedReportRetentionDays int `json:"replaced_report_retention_days,omitempty"`
	// WebhookURL is an alert webhook (Slack incoming webhook compatible — {"text": ...} POST). Secrets changes and member joins enqueue durable delivery jobs; credentials are excluded from job status.
	WebhookURL string    `json:"webhook_url,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// PolicyAllows determines if the policy allows the user. "owner" is always allowed. Unknown policy values (legacy "list" included) are conservatively rejected.
func PolicyAllows(policy string, isOwner bool) bool {
	if isOwner {
		return true
	}
	switch policy {
	case "", "members":
		return true
	default: // "owner" legacy value
		return false
	}
}

// RepositoryRole preserves the creator/co-owner rule across commands and reads.
func RepositoryRole(repositoryRecord Repository, members []Membership, actorID string) (MemberRole, bool) {
	if actorID == "" {
		return "", false
	}
	if repositoryRecord.OwnerID == actorID {
		return RoleOwner, true
	}
	for _, m := range members {
		if m.RepositoryID == repositoryRecord.ID && m.UserID == actorID && ValidRole(m.Role) {
			return m.Role, true
		}
	}
	return "", false
}

// IsPublic indicates whether the repository is public (empty value = private by default).
func (w Repository) IsPublic() bool { return w.Visibility == VisibilityPublic }

// PublicBaseRole returns the role to assign to non-members in a public repository (default viewer). Only "puller" is promoted, other/unknown values are conservatively assigned as viewer (fail-closed).
func (w Repository) PublicBaseRole() MemberRole {
	if w.PublicRole == string(RolePuller) {
		return RolePuller
	}
	return RoleViewer
}

// ValidPublicRole checks if the value is a valid public base role ("" | viewer | puller).
func ValidPublicRole(r string) bool {
	return r == "" || r == string(RoleViewer) || r == string(RolePuller)
}

// Repository name rules (enforced in English): Only allowed characters are letters, digits, '-', '_'.
// The first character must be a letter, and the last character must be a letter or digit. Maximum 64 characters.
var repositoryNameRe = regexp.MustCompile(`^[A-Za-z]([A-Za-z0-9_-]*[A-Za-z0-9])?$`)

// ValidRepositoryName validates repository names according to the rules.
func ValidRepositoryName(name string) bool {
	return len(name) <= 64 && repositoryNameRe.MatchString(name)
}

// RepositorySlug creates a slug from a valid repository name (lowercased — '_' preserved).
// Legacy (pre-rule) names are fallback to Slugify.
func RepositorySlug(name string) string {
	if ValidRepositoryName(name) {
		return strings.ToLower(name)
	}
	return Slugify(name, "repository")
}

// ValidRepositorySlug validates slugs according to the name rules (lowercased).
func ValidRepositorySlug(slug string) bool {
	return ValidRepositoryName(slug) && slug == strings.ToLower(slug)
}

// Slugify creates a URL-safe slug: lowercased, non-unicode characters/numbers replaced with '-', consecutive/leading/trailing '-' cleaned up.
// Non-ASCII characters like Korean are preserved (URL paths are safe with percent-encoding).
// Returns fallback if result is empty.
func Slugify(s, fallback string) string {
	var b []rune
	prevDash := true // Prevent leading '-'
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b = append(b, unicode.ToLower(r))
			prevDash = false
		default:
			if !prevDash {
				b = append(b, '-')
				prevDash = true
			}
		}
	}
	for len(b) > 0 && b[len(b)-1] == '-' {
		b = b[:len(b)-1]
	}
	if len(b) == 0 {
		return fallback
	}
	return string(b)
}

// Membership represents the user ↔ repository relationship.
type Membership struct {
	RepositoryID string     `json:"repository_id"`
	UserID       string     `json:"user_id"`
	Role         MemberRole `json:"role"`
	CreatedAt    time.Time  `json:"created_at"`
	// User is a denormalized field for convenience (included in list responses, not stored).
	User *User `json:"user,omitempty"`
}

// Invite is a share invitation token (join using token).
type Invite struct {
	Token        string       `json:"token"`
	RepositoryID string       `json:"repository_id"`
	Email        string       `json:"email"`
	Role         MemberRole   `json:"role"`
	Status       InviteStatus `json:"status"`
	CreatedBy    string       `json:"created_by"`
	CreatedAt    time.Time    `json:"created_at"`
	ExpiresAt    *time.Time   `json:"expires_at,omitempty"`
}

// Session is a server login session (issued via IDP token exchange, stored in DB).
//
// at-rest hashing: The Token field contains a HashToken (original) rather than the original —
// if the DB is leaked, no login materials will be exposed. The original exists only in the issuance response/cookie.
type Session struct {
	Token  string `json:"token"`
	UserID string `json:"user_id"`
	// CredentialID is a random, non-bearer selector, independent of token/hint.
	// PostgreSQL assigns it once; only explicit inventory DTOs expose it.
	CredentialID string `json:"-"`
	// GrantID is the stable MCP authorization. Empty means a legacy credential
	// or a non-MCP session; it never implies federated authentication evidence.
	GrantID string `json:"grant_id,omitempty"`
	// Hint is the last 8 characters of the original token (for list display, discard identification — the original is not stored).
	Hint string `json:"hint,omitempty"`
	// Kind separates web, cli, mcp_access and mcp_refresh capabilities.
	Kind string `json:"kind,omitempty"`
	// Label is the display name for web/CLI devices. For MCP it stores the exact
	// OAuth client ID used for token binding, not a freely editable display label.
	Label     string    `json:"label,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// HashToken is the at-rest hash of the session token (sha256, "tkh_" prefix — to distinguish from plain text records).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return "tkh_" + hex.EncodeToString(sum[:])
}

// TokenHint is the display hint (last 8 characters) of the original token.
func TokenHint(raw string) string {
	if len(raw) < 8 {
		return raw
	}
	return raw[len(raw)-8:]
}

// NewID generates a prefix + random hex (16 bytes=128 bits) identifier (e.g., "ws_<hex>", "inv_<hex>", "sess_<hex>"). It panics on crypto/rand failure — allowing predictable fallbacks would make session, CLI, and invite tokens guessable and collide (security review). rand.Read does not fail on normal OSes, so this panic is actually unreachable.
func NewID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand failure — cannot generate safe token: " + err.Error())
	}
	return prefix + hex.EncodeToString(b[:])
}

func validatePrefixedHexID(value, prefix string, hexLen int) error {
	if len(value) != len(prefix)+hexLen || !strings.HasPrefix(value, prefix) {
		return fmt.Errorf("%w: invalid %s identifier", ErrValidation, strings.TrimSuffix(prefix, "_"))
	}
	for _, r := range value[len(prefix):] {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return fmt.Errorf("%w: invalid %s identifier", ErrValidation, strings.TrimSuffix(prefix, "_"))
		}
	}
	return nil
}

// ValidateRepositoryID validates the repository identifier issued by the server.
func ValidateRepositoryID(id string) error { return validatePrefixedHexID(id, "ws_", 32) }

// ValidateInviteToken validates the invite capability token issued by the server.
func ValidateInviteToken(token string) error { return validatePrefixedHexID(token, "inv_", 32) }

// ValidateStoredSessionToken validates the session token used with the store key. New records are
// in the format tkh_<sha256>, and pre-migration plain text sess_/sess_cli_ records are read-only.
func ValidateStoredSessionToken(token string) error {
	switch {
	case strings.HasPrefix(token, "tkh_"):
		return validatePrefixedHexID(token, "tkh_", 64)
	case strings.HasPrefix(token, "sess_cli_"):
		return validatePrefixedHexID(token, "sess_cli_", 32)
	default:
		return validatePrefixedHexID(token, "sess_", 32)
	}
}

// ValidateExternalID enforces the minimal contract for external identifiers that do not own the format.
// Paths use hashes instead of the original text, but empty or overly long values containing control characters are rejected.
func ValidateExternalID(id string) error {
	if id == "" || len(id) > 512 {
		return fmt.Errorf("%w: invalid external identifier", ErrValidation)
	}
	for _, r := range id {
		if r <= 0x1f || r == 0x7f {
			return fmt.Errorf("%w: invalid external identifier", ErrValidation)
		}
	}
	return nil
}

// ValidateUserRecord validates the user record's permission identifier at the storage boundary.
func ValidateUserRecord(user User) error {
	if err := ValidateExternalID(user.ID); err != nil {
		return err
	}
	return ValidateAvatarDataURL(user.Avatar)
}

// ValidateAvatarDataURL allows only raster image data URLs. SVG and arbitrary
// data payloads are excluded so a poisoned profile record cannot become an
// active-content or remote-tracking URL in an image element.
func ValidateAvatarDataURL(value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 700_000 {
		return fmt.Errorf("%w: avatar is too large", ErrValidation)
	}
	comma := strings.IndexByte(value, ',')
	if comma < 0 {
		return fmt.Errorf("%w: invalid avatar data URL", ErrValidation)
	}
	switch value[:comma+1] {
	case "data:image/jpeg;base64,", "data:image/jpg;base64,", "data:image/png;base64,", "data:image/webp;base64,", "data:image/gif;base64,":
	default:
		return fmt.Errorf("%w: unsupported avatar format", ErrValidation)
	}
	payload, err := base64.StdEncoding.DecodeString(value[comma+1:])
	if err != nil || len(payload) == 0 || len(payload) > 512*1024 {
		return fmt.Errorf("%w: invalid avatar payload", ErrValidation)
	}
	return nil
}

// ValidateRepositoryRecord validates the tenant identifier and fail-closed policy value of the repository at the storage boundary. Legacy display formats for name/slug are allowed.
func ValidateRepositoryRecord(repositoryRecord Repository) error {
	if err := ValidateRepositoryID(repositoryRecord.ID); err != nil {
		return err
	}
	if err := ValidateExternalID(repositoryRecord.OwnerID); err != nil {
		return err
	}
	if repositoryRecord.OwnerNamespaceID != "" {
		if err := ValidateNamespaceID(repositoryRecord.OwnerNamespaceID); err != nil {
			return err
		}
	}
	if repositoryRecord.Visibility != "" && repositoryRecord.Visibility != VisibilityPrivate && repositoryRecord.Visibility != VisibilityPublic {
		return fmt.Errorf("%w: invalid repository visibility", ErrValidation)
	}
	if !ValidPublicRole(repositoryRecord.PublicRole) {
		return fmt.Errorf("%w: invalid repository public role", ErrValidation)
	}
	validPolicy := func(policy string) bool {
		return policy == "" || policy == "members" || policy == "owner"
	}
	if !validPolicy(repositoryRecord.SecretsPolicy) || !validPolicy(repositoryRecord.SettingsPolicy) {
		return fmt.Errorf("%w: invalid repository policy", ErrValidation)
	}
	if !ValidReplacedReportRetentionDays(repositoryRecord.ReplacedReportRetentionDays) {
		return fmt.Errorf("%w: the retention period of replaced session reports is a whole number of days from 1 to %d, or none", ErrValidation, MaxReplacedReportRetentionDays)
	}
	return nil
}

// ValidReplacedReportRetentionDays reports whether days is a retention period
// a repository can have: 0 (no time limit) or 1 to
// MaxReplacedReportRetentionDays.
func ValidReplacedReportRetentionDays(days int) bool {
	return days >= 0 && days <= MaxReplacedReportRetentionDays
}

// ValidateMembershipRecord validates the identifiers and role of the membership at the storage boundary.
func ValidateMembershipRecord(m Membership) error {
	if err := ValidateRepositoryID(m.RepositoryID); err != nil {
		return err
	}
	if err := ValidateExternalID(m.UserID); err != nil {
		return err
	}
	if !ValidRole(m.Role) {
		return fmt.Errorf("%w: invalid membership role", ErrValidation)
	}
	return nil
}

// ValidateInviteRecord checks a capability token, tenant, issuer, role, and status in one go.
// Email is an optional display/matching value and is not included as an identifier for this contract.
func ValidateInviteRecord(inv Invite) error {
	if err := ValidateInviteToken(inv.Token); err != nil {
		return err
	}
	if err := ValidateRepositoryID(inv.RepositoryID); err != nil {
		return err
	}
	if err := ValidateExternalID(inv.CreatedBy); err != nil {
		return err
	}
	if !ValidRole(inv.Role) {
		return fmt.Errorf("%w: invalid invite role", ErrValidation)
	}
	if !ValidInviteStatus(inv.Status) {
		return fmt.Errorf("%w: invalid invite status", ErrValidation)
	}
	return nil
}

// ValidateSessionRecord checks a stored session capability and user identifier.
func ValidateSessionRecord(sess Session) error {
	if err := ValidateStoredSessionToken(sess.Token); err != nil {
		return err
	}
	if sess.GrantID != "" && (ValidateExternalID(sess.GrantID) != nil || (sess.Kind != "mcp_access" && sess.Kind != "mcp_refresh")) {
		return ErrValidation
	}
	return ValidateExternalID(sess.UserID)
}
