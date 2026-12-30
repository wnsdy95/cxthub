package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// IdentityBackend is a set of actions called by authentication/repository/invite handlers (app.IdentityService implements).
type IdentityBackend interface {
	MCPApplications
	NamespaceAdministration
	SettingChangeRequests
	CollaborationInvitations
	TeamIdentity
	EnterpriseIdentity
	ResolveRepositoryConnection(context.Context, string, string) (app.RepositoryConnection, error)
	ResolveKeptRepositoryConnection(context.Context, string, string) (app.RepositoryConnection, error)
	ConnectionAddressNames(context.Context, string, string) bool
	ConnectionAddressNamesAnother(ctx context.Context, actor, address, repositoryID string) bool
	RepositoryConnectionsForGitOrigin(ctx context.Context, actor, gitOrigin string) ([]app.GitOriginConnection, error)
	// Session: IDP token exchange → server session issuance/revoke, Bearer interpretation.
	// LoginAdmitted runs admit with the verified user ID before any write; its error is returned unchanged.
	// The boolean says whether this sign-in created the account.
	LoginAdmitted(ctx context.Context, idpToken, label string, admit func(context.Context, string) error) (domain.User, domain.Session, bool, error)
	Logout(ctx context.Context, sessionToken string) error
	ResolveUser(ctx context.Context, bearer string) (domain.User, error)

	UpdateAccount(ctx context.Context, u domain.User, username *string, patch domain.UserPreferencesPatch) (domain.User, error)
	MarketingConsent(ctx context.Context, account string) (*domain.MarketingConsent, error)
	CreateCLIToken(ctx context.Context, userID, label string) (domain.Session, error)
	CreateRepository(ctx context.Context, owner domain.User, name string) (domain.Repository, error)
	CreateRepositoryTakingAddress(ctx context.Context, owner domain.User, name string) (domain.Repository, error)
	UpdateRepositorySettings(ctx context.Context, userID, repositoryID string, p app.RepositoryPatch) (domain.Repository, error)
	GetRepository(ctx context.Context, repositoryID string) (domain.Repository, error)
	IsOwner(ctx context.Context, repositoryID, userID string) bool
	CanTransferOwnership(ctx context.Context, repositoryID, userID string) bool
	RoleOf(ctx context.Context, repositoryID, userID string) (domain.MemberRole, bool)
	TransferOwnership(ctx context.Context, actorID, repositoryID, targetID string) (domain.Repository, error)
	UpdateMemberRole(ctx context.Context, actorID, repositoryID, targetID string, role domain.MemberRole) error
	RemoveMember(ctx context.Context, actorID, repositoryID, targetID string) error
	ListCLITokens(ctx context.Context, userID string) ([]app.CLITokenInfo, error)
	RevokeCLIToken(ctx context.Context, userID, suffix string) error
	ListWebSessions(ctx context.Context, userID string) ([]app.CLITokenInfo, error)
	RevokeWebSession(ctx context.Context, userID, suffix string) error
	// EndOtherWebSessions signs the user out of every browser but the one whose session token is kept.
	EndOtherWebSessions(ctx context.Context, userID, kept string) error
	ReadableRepository(ctx context.Context, namespace, slug, viewerID string) (domain.Repository, error)
	PublicUser(ctx context.Context, username, viewerID string) (domain.User, []domain.Repository, error)
	PublicNamespace(ctx context.Context, name, viewerID string) (app.PublicNamespace, error)
	ListRepositories(ctx context.Context, userID string) ([]domain.Repository, error)
	Invite(ctx context.Context, userID, repositoryID, email string, role domain.MemberRole, ttl time.Duration) (domain.Invite, error)
	ListInvites(ctx context.Context, userID, repositoryID string) ([]domain.Invite, error)
	AcceptInvite(ctx context.Context, user domain.User, token string) (domain.Repository, error)
	ListMembers(ctx context.Context, userID, repositoryID string) ([]domain.Membership, error)
	RevokeInvite(ctx context.Context, userID, repositoryID, token string) error

	CreateOrganization(ctx context.Context, creator domain.User, name, slug string) (domain.Organization, error)
	ListOrganizations(ctx context.Context, userID string) ([]domain.Organization, error)
	GetOrganization(ctx context.Context, organizationID string) (domain.Organization, error)
	UpdateOrganizationProfile(ctx context.Context, actorID, organizationID string, name, logo *string) (domain.Organization, error)
	PublicOrganization(ctx context.Context, slug, viewerID string) (app.PublicOrganization, error)
	OrganizationRoleOf(ctx context.Context, organizationID, userID string) (domain.OrganizationRole, bool)
	ListOrganizationMembers(ctx context.Context, actorID, organizationID string) ([]domain.OrganizationMembership, error)
	ChangeOrganizationMemberRole(ctx context.Context, actorID, organizationID, targetID string, role domain.OrganizationRole) error
	OffboardOrganizationMember(ctx context.Context, actorID, organizationID, targetID, repositoryAccess string) error
	GetOrganizationPolicy(ctx context.Context, actorID, organizationID string) (domain.OrganizationPolicy, error)
	UpdateOrganizationPolicy(ctx context.Context, actorID string, policy domain.OrganizationPolicy) (domain.OrganizationPolicy, error)
	CreateOrganizationRepository(ctx context.Context, actor domain.User, organizationID, name string) (domain.Repository, error)
	CreateOrganizationRepositoryTakingAddress(ctx context.Context, actor domain.User, organizationID, name string) (domain.Repository, error)
	ListOrganizationRepositories(ctx context.Context, actorID, organizationID string) ([]domain.Repository, error)
	CreateBreakGlassGrant(ctx context.Context, actorID, organizationID, repositoryID, reason string, minutes int) (domain.BreakGlassGrant, error)
	HasBreakGlassAccess(ctx context.Context, repositoryID, userID string) (bool, error)
	ListOrganizationAudit(ctx context.Context, actorID, organizationID string, limit int) ([]domain.OrganizationAuditEvent, error)
	OrganizationAuditPage(ctx context.Context, actor, organization, cursor string, limit int) (domain.OrganizationAuditPage, error)
}

type ctxKey int

const userCtxKey ctxKey = iota

func userFrom(ctx context.Context) (domain.User, bool) {
	u, ok := ctx.Value(userCtxKey).(domain.User)
	return u, ok
}

// sessionCookie is the name of the HttpOnly session cookie. Tokens are passed to the browser only via this cookie, and JS cannot read it.
const sessionCookie = "cxt_session"

// bearerToken extracts the token from the Authorization: Bearer <token> header.
func bearerToken(r *http.Request) string {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// requestToken finds the authentication token in the order: cookie (browser) → Authorization header (CLI).
// Cookie takes precedence, so the web UI does not store the token in JS, and the CLI continues to operate with the existing Bearer header.
func (s *Server) requestToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		return c.Value
	}
	return bearerToken(r)
}

// setSessionCookie stores the session token in an HttpOnly cookie (with Max-Age until expiration).
func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Domain:   s.cookie.domain,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   s.cookie.secure,
		SameSite: s.cookie.sameSite,
	})
}

// clearSessionCookie immediately expires the session cookie (logout).
func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		Domain:   s.cookie.domain,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cookie.secure,
		SameSite: s.cookie.sameSite,
	})
}

// decodeLoose is a conventional decoder that silently ignores the body if it is empty or not JSON —
// suitable for bodies containing only optional fields (e.g., display labels). Required inputs use s.decode.
func decodeLoose(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(v) // include EOF for empty body — caller ignores
}

// uaLabel summarizes User-Agent as "Browser · OS" (device name tag for session list).
// Minimal identifier for distinguishing devices in session list, not precise parsing.
func uaLabel(ua string) string {
	browser := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/"):
		browser = "Opera"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	osName := ""
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		osName = "iOS"
	case strings.Contains(ua, "Android"):
		osName = "Android"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS X"):
		osName = "macOS"
	case strings.Contains(ua, "Windows"):
		osName = "Windows"
	case strings.Contains(ua, "Linux"):
		osName = "Linux"
	}
	switch {
	case browser != "" && osName != "":
		return browser + " · " + osName
	case browser != "":
		return browser
	default:
		return osName
	}
}

// requireUser is a middleware that validates session cookie (or CLI Bearer token) and injects User into context.
func (s *Server) requireUser(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := s.requestToken(r)
		if token == "" {
			s.writeError(w, http.StatusUnauthorized, "unauthenticated", "missing session cookie or Authorization token")
			return
		}
		u, err := s.id.ResolveUser(r.Context(), token) // session token (sess_) or IDP token
		if err != nil {
			s.writeError(w, http.StatusUnauthorized, "unauthenticated", "invalid or expired token")
			return
		}
		r = r.WithContext(s.withCredential(inbound.WithRepositoryActor(context.WithValue(r.Context(), userCtxKey, u), u.ID), token))
		if !s.requirePathRepositoryNetwork(w, r) {
			return
		}
		fn(w, r)
	}
}

// credentialChecker is the identity backend's Enterprise access policy check.
type credentialChecker interface {
	RepositoryCredentialCheck() inbound.RepositoryCredentialCheck
}

// withCredential records the credential that authenticated the request, so
// that every repository authorization, the transactional ones included,
// applies the Enterprise access policy to that exact credential.
func (s *Server) withCredential(ctx context.Context, token string) context.Context {
	if checker, ok := s.id.(credentialChecker); ok {
		return inbound.WithRepositoryCredential(ctx, token, checker.RepositoryCredentialCheck())
	}
	return ctx
}

// repositoryUser is requireUser for the routes of one CXTHub repository
// (/repositories/{repositoryID}/...): someone with a role in it, or with
// break-glass access, also needs a credential that passes the access policy
// of the repository's Enterprise. Anyone else reaches the handler, which
// refuses as before, so a refusal never tells an outsider about the policy.
func (s *Server) repositoryUser(fn http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if err := s.checkRepositoryCredential(r.Context(), r.PathValue("repositoryID")); err != nil {
			s.respond(w, nil, err)
			return
		}
		fn(w, r)
	})
}

func (s *Server) checkRepositoryCredential(ctx context.Context, repositoryID string) error {
	u, ok := userFrom(ctx)
	if !ok || repositoryID == "" {
		return nil
	}
	if _, member := s.id.RoleOf(ctx, repositoryID, u.ID); !member {
		allowed, err := s.id.HasBreakGlassAccess(ctx, repositoryID, u.ID)
		if err != nil || !allowed {
			return nil
		}
	}
	return inbound.CheckRepositoryCredential(ctx, repositoryID, u.ID)
}

// optionalUser injects user into context if token is present, otherwise passes through (public routes — anonymous remains, logged-in user validated).
func (s *Server) optionalUser(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token := s.requestToken(r); token != "" {
			if u, err := s.id.ResolveUser(r.Context(), token); err == nil {
				r = r.WithContext(s.withCredential(inbound.WithRepositoryActor(context.WithValue(r.Context(), userCtxKey, u), u.ID), token))
			}
		}
		fn(w, r)
	}
}

func (s *Server) registerIdentity(mux *http.ServeMux) {
	s.registerCollaborationInvitations(mux)
	s.registerNamespaceAdministration(mux)
	s.registerSettingChangeRequests(mux)
	s.registerMCPApplications(mux)
	s.registerUploadTokens(mux)
	// Session exchange: IDP token (Bearer) → server session token issuance (requireUser not applied — login entry point).
	// Its allowance is per verified account and is checked inside createSession.
	mux.HandleFunc("POST /api/v1/auth/session", s.createSession)
	// Device flow (CLI token issuance automation) — start is unauthenticated (rate limit), approve is login required.
	mux.HandleFunc("POST /api/v1/auth/device/start", s.rateLimit(10, time.Minute, s.deviceStart))
	mux.HandleFunc("POST /api/v1/auth/device/approve", s.requireUser(s.deviceApprove))
	mux.HandleFunc("POST /api/v1/auth/device/poll", s.rateLimit(40, time.Minute, s.devicePoll))
	mux.HandleFunc("DELETE /api/v1/auth/session", s.requireUser(s.logout))

	mux.HandleFunc("GET /api/v1/me", s.requireUser(s.me))
	mux.HandleFunc("GET /api/v1/me/storage", s.requireUser(s.getStorageUsage))
	mux.HandleFunc("POST /api/v1/me/storage/reconcile", s.requireUser(s.rateLimit(2, time.Minute, s.reconcileStorageUsage)))
	mux.HandleFunc("GET /api/v1/namespaces/{namespaceID}/storage", s.requireUser(s.getStorageUsage))
	mux.HandleFunc("POST /api/v1/namespaces/{namespaceID}/storage/reconcile", s.requireUser(s.rateLimit(2, time.Minute, s.reconcileStorageUsage)))
	mux.HandleFunc("PATCH /api/v1/me", s.requireUser(s.updateMe))
	mux.HandleFunc("POST /api/v1/me/cli-tokens", s.requireUser(s.createCLIToken))
	mux.HandleFunc("GET /api/v1/me/cli-tokens", s.requireUser(s.listCLITokens))
	mux.HandleFunc("DELETE /api/v1/me/cli-tokens/{suffix}", s.requireUser(s.revokeCLIToken))
	mux.HandleFunc("GET /api/v1/me/sessions", s.requireUser(s.listWebSessions))
	mux.HandleFunc("DELETE /api/v1/me/sessions/{suffix}", s.requireUser(s.revokeWebSession))
	// Anonymous public read: username/slug → public repository interpretation (private results in 404 — non-existence not exposed).
	mux.HandleFunc("GET /api/v1/public/repositories/{username}/{slug}", s.optionalUser(s.publicRepository))
	mux.HandleFunc("GET /api/v1/public/users/{username}", s.optionalUser(s.publicUser))
	mux.HandleFunc("GET /api/v1/public/users/{username}/token-activity", s.optionalUser(s.signedInRateLimit("token-activity", tokenActivityReads, time.Minute, s.tokenActivity)))
	// A profile address (/<name>) in one read: the organization or the person, as their own public reads answer them.
	mux.HandleFunc("GET /api/v1/public/namespaces/{slug}", s.optionalUser(s.publicNamespace))
	mux.HandleFunc("POST /api/v1/repositories", s.requireUser(s.signedInRateLimit(repositoryCreationRoute, repositoryCreations, time.Hour, s.createRepository)))
	mux.HandleFunc("PATCH /api/v1/repositories/{repositoryID}", s.repositoryUser(s.patchRepository))
	mux.HandleFunc("DELETE /api/v1/repositories/{repositoryID}", s.repositoryUser(s.deleteRepository))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/transfer", s.repositoryUser(s.transferRepository))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/sync-visibility", s.repositoryUser(s.syncVisibility))
	mux.HandleFunc("GET /api/v1/repositories", s.requireUser(s.listRepositories))
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}/storage", s.repositoryUser(s.getRepositoryStorage))
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}/notifications", s.repositoryUser(s.listNotifications))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/notifications/{notificationID}/retry", s.repositoryUser(s.retryNotification))
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}/members", s.repositoryUser(s.listMembers))
	mux.HandleFunc("PATCH /api/v1/repositories/{repositoryID}/members/{userID}", s.repositoryUser(s.patchMember))
	mux.HandleFunc("DELETE /api/v1/repositories/{repositoryID}/members/{userID}", s.repositoryUser(s.deleteMember))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/invites", s.repositoryUser(s.createInvite))
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}/invites", s.repositoryUser(s.listInvites))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/invites/{token}/revoke", s.repositoryUser(s.revokeInvite))
	mux.HandleFunc("POST /api/v1/invites/{token}/accept", s.requireUser(s.acceptInvite))

	s.registerTeamRoutes(mux)
	s.registerGitHubRoutes(mux)
	s.registerBillingRoutes(mux)
	mux.HandleFunc("POST /api/v1/email/resend/webhook", s.resendWebhook)
	s.registerEnterpriseRoutes(mux)
	mux.HandleFunc("GET /api/v1/repository-connections", s.optionalUser(s.resolveRepositoryConnection))
	// cxt asks which repository a clone's Git origin belongs to, to connect
	// a clone of a repository already on CXTHub without being told where.
	// Only a signed-in person is answered, with what they can write to.
	mux.HandleFunc("GET /api/v1/repository-connections/by-git-origin", s.requireUser(s.rateLimit(60, time.Minute, s.repositoryConnectionsForGitOrigin)))

	// Organization administration plane. Organization roles administer namespaces,
	// people, and policy; repository context still uses Repository membership.
	mux.HandleFunc("POST /api/v1/organizations", s.requireUser(s.createOrganization))
	mux.HandleFunc("GET /api/v1/organizations", s.requireUser(s.listOrganizations))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}", s.requireUser(s.getOrganization))
	mux.HandleFunc("PATCH /api/v1/organizations/{organizationID}", s.requireUser(s.patchOrganization))
	mux.HandleFunc("DELETE /api/v1/organizations/{organizationID}", s.requireUser(s.deleteOrganization))
	// What was deleted: restored, or deleted for good, by whoever could delete it.
	mux.HandleFunc("GET /api/v1/deletions", s.requireUser(s.listDeletions))
	mux.HandleFunc("POST /api/v1/deletions/{deletionID}/restore", s.requireUser(s.restoreDeletion))
	mux.HandleFunc("DELETE /api/v1/deletions/{deletionID}", s.requireUser(s.deleteForGood))
	mux.HandleFunc("DELETE /api/v1/deletions/{deletionID}/legal-holds", s.requireUser(s.releaseDeletionHolds))
	mux.HandleFunc("GET /api/v1/public/organizations/{slug}", s.optionalUser(s.publicOrganization))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/members", s.requireUser(s.listOrganizationMembers))
	mux.HandleFunc("PATCH /api/v1/organizations/{organizationID}/members/{userID}", s.requireUser(s.patchOrganizationMember))
	mux.HandleFunc("DELETE /api/v1/organizations/{organizationID}/members/{userID}", s.requireUser(s.deleteOrganizationMember))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/policy", s.requireUser(s.getOrganizationPolicy))
	mux.HandleFunc("PATCH /api/v1/organizations/{organizationID}/policy", s.requireUser(s.patchOrganizationPolicy))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/repositories", s.requireUser(s.listOrganizationRepositories))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/repositories", s.requireUser(s.signedInRateLimit(repositoryCreationRoute, repositoryCreations, time.Hour, s.createOrganizationRepository)))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/audit/page", s.requireUser(s.organizationAuditPage))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/audit/export", s.requireUser(s.exportOrganizationAudit))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/audit", s.requireUser(s.listOrganizationAudit))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/break-glass", s.requireUser(s.createBreakGlassGrant))
}

// rateLimit uses a shared GCRA allowance per route and subject (see allowanceSubject).
// Proxy forwarding headers are never trusted implicitly; deployments should
// additionally enforce source limits at the edge.
func (s *Server) rateLimit(limit int, window time.Duration, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.writeAllowance(w, r.Context(), "http:"+r.URL.Path+":"+allowanceSubject(r), limit, window) {
			fn(w, r)
		}
	}
}

// loginsPerAccount is the session-exchange allowance of one verified account.
const loginsPerAccount = 20

// repositoryCreations is how many repositories one account may create in an
// hour, personal and organization repositories together: Free includes
// 1 GiB for each repository, and repositories made in bulk would multiply it.
const (
	repositoryCreations     = 20
	repositoryCreationRoute = "repositories.create"
)

// errLoginRateLimited and errLoginAllowanceUnavailable carry a refused login out
// of IdentityBackend.LoginAdmitted, which returns admission errors unchanged.
var (
	errLoginRateLimited          = errors.New("login rate limited")
	errLoginAllowanceUnavailable = errors.New("login allowance unavailable")
)

// admitLogin spends one login of the verified account. Keying by account instead
// of address keeps people behind the same proxy from exhausting each other's
// logins, and an unverifiable token is refused before it reaches this check.
func (s *Server) admitLogin(path string) func(context.Context, string) error {
	return func(ctx context.Context, userID string) error {
		allowed, err := s.admitRequest(ctx, "http:"+path+":user:"+domain.HashToken(userID), loginsPerAccount, time.Minute)
		if err != nil {
			return fmt.Errorf("%w: %w", errLoginAllowanceUnavailable, err)
		}
		if !allowed {
			return errLoginRateLimited
		}
		return nil
	}
}

// --- Handlers ---

// sessionResponse is the response to POST /auth/session. Session tokens are passed only via HttpOnly cookies and are not included in the body (to prevent JS exposure). The client only sees user/expires_at.
//
// AccountCreated is true, and only present, when this sign-in created the
// account, so that the web app can count a first sign-in with Google or GitHub
// as a sign-up. It names nothing but that fact.
//
// OthersEnded is true, and only present, when the sign-in asked for it
// (?others=end) and the account's other browsers were signed out.
type sessionResponse struct {
	User           ownAccount `json:"user"`
	ExpiresAt      time.Time  `json:"expires_at"`
	AccountCreated bool       `json:"account_created,omitempty"`
	OthersEnded    bool       `json:"others_ended,omitempty"`
}

// ownAccount is what only the signed-in account is told about itself: its
// settings spelled out, and what it last said about advertising by e-mail,
// left out when it never said anything.
type ownAccount struct {
	domain.User
	MarketingConsent *domain.MarketingConsent `json:"marketing_consent,omitempty"`
}

func (s *Server) ownAccount(ctx context.Context, u domain.User) (ownAccount, error) {
	consent, err := s.id.MarketingConsent(ctx, u.ID)
	return ownAccount{User: u.WithTokenActivitySetting(), MarketingConsent: consent}, err
}

// createSession exchanges an IDP token (Authorization: Bearer) for a server session and stores it as an HttpOnly cookie (for login). If relogging (if the request includes a previous session cookie), the previous session is discarded — the cookie is overwritten by the new token, leaving an orphan session on the server without creating a new one. Other device sessions are not affected, unless the request asks to end them with ?others=end, as after a new password.
func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	idp := bearerToken(r) // Bearer token for exchange IDP is received only from the header (to prevent confusion with cookies).
	if idp == "" {
		s.writeError(w, http.StatusUnauthorized, "unauthenticated", "missing Authorization: Bearer <idp token>")
		return
	}
	replaced := "" // existing session in the same browser (if any)
	if c, cerr := r.Cookie(sessionCookie); cerr == nil {
		replaced = c.Value
	}
	u, sess, created, err := s.id.LoginAdmitted(r.Context(), idp, uaLabel(r.UserAgent()), s.admitLogin(r.URL.Path))
	switch {
	case errors.Is(err, errLoginRateLimited):
		writeRateLimited(s, w, time.Minute)
		return
	case errors.Is(err, errSharedAllowanceUnavailable):
		s.writeError(w, http.StatusServiceUnavailable, "unavailable", errSharedAllowanceUnavailable.Error())
		return
	case errors.Is(err, errLoginAllowanceUnavailable):
		s.writeError(w, http.StatusServiceUnavailable, "unavailable", "request allowance unavailable")
		return
	}
	var account ownAccount
	if err == nil {
		account, err = s.ownAccount(r.Context(), u)
	}
	if err != nil {
		code, status := mapError(err)
		s.writeError(w, status, code, err.Error())
		return
	}
	if replaced != "" && replaced != sess.Token {
		_ = s.id.Logout(r.Context(), replaced) // clean up replaced previous session (idempotent — no-op if invalid cookie)
	}
	// A failure to end them is not one of this sign-in: the answer then does not say that they were ended.
	othersEnded := r.URL.Query().Get("others") == "end" && s.id.EndOtherWebSessions(r.Context(), u.ID, sess.Token) == nil
	s.setSessionCookie(w, sess.Token, sess.ExpiresAt)
	s.respond(w, sessionResponse{User: account, ExpiresAt: sess.ExpiresAt, AccountCreated: created, OthersEnded: othersEnded}, nil)
}

// logout deletes the current session and expires the cookie.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	err := s.id.Logout(r.Context(), s.requestToken(r))
	s.clearSessionCookie(w)
	s.respond(w, map[string]string{"status": "logged_out"}, err)
}

// me answers the signed-in account, with its settings spelled out.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	account, err := s.ownAccount(r.Context(), u)
	s.respond(w, account, err)
}

// updateMe updates account settings. nil fields are unchanged (partial PATCH).
// username is a heavy change that alters the URL (422 format error / 409 conflict), nickname is free.
// show_token_activity says whether other viewers see the account's token activity,
// show_computer_name whether other readers are told its computers' names,
// marketing_consent whether it may be sent advertising by e-mail.
// An older web client may still send load_mode, the removed load preference: the decoder ignores it.
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username          *string `json:"username"`
		Nickname          *string `json:"nickname"`
		Avatar            *string `json:"avatar"`
		Locale            *string `json:"locale"`
		ShowTokenActivity *bool   `json:"show_token_activity"`
		ShowComputerName  *bool   `json:"show_computer_name"`
		MarketingConsent  *bool   `json:"marketing_consent"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.UpdateAccount(r.Context(), u, body.Username, domain.UserPreferencesPatch{Nickname: body.Nickname, Avatar: body.Avatar,
		Locale: body.Locale, ShowTokenActivity: body.ShowTokenActivity, ShowComputerName: body.ShowComputerName,
		MarketingConsent: body.MarketingConsent})
	var account ownAccount
	if err == nil {
		account, err = s.ownAccount(r.Context(), out)
	}
	s.respond(w, account, err)
}

// patchRepository updates repository settings (visibility·policy — owner only, partial PATCH).
func (s *Server) patchRepository(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Visibility       *string `json:"visibility"`
		SecretsPolicy    *string `json:"secrets_policy"`
		SettingsPolicy   *string `json:"settings_policy"`
		GHVisibilitySync *bool   `json:"gh_visibility_sync"`
		Archived         *bool   `json:"archived"`
		WebhookURL       *string `json:"webhook_url"`
		Slug             *string `json:"slug"`
		PublicRole       *string `json:"public_role"`
		// ReplacedReportRetentionDays is the retention period of replaced
		// session reports in days; 0 keeps them with no time limit.
		ReplacedReportRetentionDays *int `json:"replaced_report_retention_days"`
		TakeOverAddress             bool `json:"take_over_address"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	var patch app.RepositoryPatch
	if body.Visibility != nil {
		v := domain.Visibility(*body.Visibility)
		patch.Visibility = &v
	}
	patch.SecretsPolicy = body.SecretsPolicy
	patch.SettingsPolicy = body.SettingsPolicy
	patch.GHVisibilitySync = body.GHVisibilitySync
	patch.Archived = body.Archived
	patch.WebhookURL = body.WebhookURL
	patch.Slug = body.Slug
	patch.PublicRole = body.PublicRole
	patch.ReplacedReportRetentionDays = body.ReplacedReportRetentionDays
	patch.TakeOverAddress = body.TakeOverAddress
	u, _ := userFrom(r.Context())
	out, err := s.id.UpdateRepositorySettings(r.Context(), u.ID, r.PathValue("repositoryID"), patch)
	if err == nil && body.GHVisibilitySync != nil && *body.GHVisibilitySync {
		// syncRepository runs once immediately upon enabling sync — success updates response, failure maintains setting.
		if synced, serr := s.b.SyncRepositoryVisibility(r.Context(), r.PathValue("repositoryID")); serr == nil {
			out = synced
		}
	}
	s.respond(w, s.repositoryAccess(r.Context(), u.ID, out), err)
}

// transferRepository transfers ownership to existing members (creator retains rights — URL changes).
func (s *Server) transferRepository(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ToUserID string `json:"to_user_id"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.TransferOwnership(r.Context(), u.ID, r.PathValue("repositoryID"), body.ToUserID)
	s.respond(w, out, err)
}

// syncVisibility manually runs GitHub public state sync (owner only).
func (s *Server) syncVisibility(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	if !s.id.IsOwner(r.Context(), r.PathValue("repositoryID"), u.ID) {
		s.writeError(w, http.StatusForbidden, "forbidden", "only owner can run sync")
		return
	}
	out, err := s.b.SyncRepositoryVisibility(r.Context(), r.PathValue("repositoryID"))
	s.respond(w, out, err)
}

// createCLIToken generates a CLI token for use (exposed only once — `cxt login <token>`).
// body.label (optional) is the device display name — the name tag used on the web issuance screen.
func (s *Server) createCLIToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label string `json:"label"`
	}
	_ = decodeLoose(r, &body) // backward compatibility for existing calls without body (label is optional)
	u, _ := userFrom(r.Context())
	sess, err := s.id.CreateCLIToken(r.Context(), u.ID, body.Label)
	s.respond(w, map[string]any{"token": sess.Token, "expires_at": sess.ExpiresAt}, err)
}

// listCLITokens returns the list of your CLI tokens (values are suffixes only — no reissuance allowed).
func (s *Server) listCLITokens(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListCLITokens(r.Context(), u.ID)
	s.respond(w, out, err)
}

// revokeCLIToken revokes your CLI token by suffix.
func (s *Server) revokeCLIToken(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	err := s.id.RevokeCLIToken(r.Context(), u.ID, r.PathValue("suffix"))
	s.respond(w, map[string]string{"status": "revoked"}, err)
}

// listWebSessions returns the list of your web login sessions. The current session is marked as current.
func (s *Server) listWebSessions(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	list, err := s.id.ListWebSessions(r.Context(), u.ID)
	if err != nil {
		code, status := mapError(err)
		s.writeError(w, status, code, err.Error())
		return
	}
	cur := s.requestToken(r)
	type item struct {
		Suffix    string    `json:"suffix"`
		Label     string    `json:"label,omitempty"`
		CreatedAt time.Time `json:"created_at"`
		ExpiresAt time.Time `json:"expires_at"`
		Current   bool      `json:"current"`
	}
	out := make([]item, 0, len(list))
	for _, t := range list {
		out = append(out, item{Suffix: t.Suffix, Label: t.Label, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, Current: strings.HasSuffix(cur, t.Suffix)})
	}
	s.respond(w, out, nil)
}

// revokeWebSession revokes your web session by suffix (logs out from other devices — your session can also be revoked).
func (s *Server) revokeWebSession(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	err := s.id.RevokeWebSession(r.Context(), u.ID, r.PathValue("suffix"))
	s.respond(w, map[string]string{"status": "revoked"}, err)
}

// Public endpoints do not directly serialize internal domain objects. In the Repository, webhook capability URLs and policy/synchronization status are included, and in the User, personal settings are also included. Therefore, new fields added via allowlist projection are not automatically exposed.
type publicUserView struct {
	Name      string    `json:"name"`
	Username  string    `json:"username"`
	Nickname  string    `json:"nickname,omitempty"`
	Avatar    string    `json:"avatar,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func publicUserViewOf(u domain.User) publicUserView {
	return publicUserView{
		Name: u.Name, Username: u.Username, Nickname: u.Nickname,
		Avatar: u.Avatar, CreatedAt: u.CreatedAt,
	}
}

type publicRepositoryView struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Slug          string            `json:"slug"`
	OwnerUsername string            `json:"owner_username"`
	Visibility    domain.Visibility `json:"visibility,omitempty"`
	PublicRole    string            `json:"public_role,omitempty"`
	Archived      bool              `json:"archived,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	// ContextRepoID names the repository's content, for a caller who may read
	// it; the client then reads that content without asking for the id first.
	ContextRepoID domain.ContentHash `json:"context_repo_id,omitempty"`
}

func publicRepositoryViewOf(repositoryRecord domain.Repository) publicRepositoryView {
	return publicRepositoryView{
		ID: repositoryRecord.ID, Name: repositoryRecord.Name, Slug: repositoryRecord.Slug, OwnerUsername: repositoryRecord.OwnerUsername,
		Visibility: repositoryRecord.Visibility, PublicRole: repositoryRecord.PublicRole, Archived: repositoryRecord.Archived,
		CreatedAt: repositoryRecord.CreatedAt,
	}
}

// publicRepository is the entry point for anonymous public read access — only public repositories are interpreted (any other results in 404).
func (s *Server) publicRepository(w http.ResponseWriter, r *http.Request) {
	viewer, _ := userFrom(r.Context())
	out, err := s.id.ReadableRepository(r.Context(), r.PathValue("username"), r.PathValue("slug"), viewer.ID)
	view := publicRepositoryViewOf(out)
	if err == nil {
		view.ContextRepoID = s.contextRepoIDs(r.Context(), []string{out.ID})[out.ID]
	}
	s.respond(w, view, err)
}

// contextRepoIDs reads the content ids of repositories whose content the
// caller may read. The id only saves the client a round trip, so an answer
// without it is better than none: a failed read is logged and leaves it out.
func (s *Server) contextRepoIDs(ctx context.Context, repositoryIDs []string) map[string]domain.ContentHash {
	if len(repositoryIDs) == 0 {
		return nil
	}
	ids, err := s.b.RepoIDsByRepository(ctx, repositoryIDs)
	if err != nil {
		log.Printf("content ids of repositories not read: %q", err)
		return nil
	}
	return ids
}

// publicUser is the user profile entry point (/<username>) — user + publicly accessible repositories.
// Accessible by anonymous users (only public repositories visible), includes private if self.
func (s *Server) publicUser(w http.ResponseWriter, r *http.Request) {
	viewer, _ := userFrom(r.Context())
	u, repositoryList, err := s.id.PublicUser(r.Context(), r.PathValue("username"), viewer.ID)
	if err != nil {
		code, status := mapError(err)
		s.writeError(w, status, code, err.Error())
		return
	}
	s.respond(w, publicUserResponseOf(u, repositoryList), nil)
}

// publicUserResponse is what publicUser answers.
type publicUserResponse struct {
	User         publicUserView         `json:"user"`
	Repositories []publicRepositoryView `json:"repositories"`
}

func publicUserResponseOf(u domain.User, repositories []domain.Repository) publicUserResponse {
	return publicUserResponse{User: publicUserViewOf(u), Repositories: publicRepositoryViewsOf(repositories)}
}

// publicRepositoryViewsOf projects a list, never null.
func publicRepositoryViewsOf(repositories []domain.Repository) []publicRepositoryView {
	out := make([]publicRepositoryView, 0, len(repositories))
	for _, repositoryRecord := range repositories {
		out = append(out, publicRepositoryViewOf(repositoryRecord))
	}
	return out
}

// The answer of publicNamespace: the answer of publicUser or of
// publicOrganization for the same name and caller, and which one it is.
type publicNamespaceUserResponse struct {
	Kind string `json:"kind"` // "user"
	publicUserResponse
}

type publicNamespaceOrganizationResponse struct {
	Kind string `json:"kind"` // "organization"
	publicOrganizationResponse
	// ViewerRole is always sent: the caller's role in the organization, or ""
	// when the caller is signed out or not a member. Its presence tells a
	// client that it need not list the caller's organizations to learn it.
	ViewerRole string `json:"viewer_role"`
}

// publicNamespace answers a profile address in one request, so the page asks
// neither publicOrganization for a person nor publicUser for an organization.
func (s *Server) publicNamespace(w http.ResponseWriter, r *http.Request) {
	viewer, _ := userFrom(r.Context())
	namespace, err := s.id.PublicNamespace(r.Context(), r.PathValue("slug"), viewer.ID)
	switch {
	case err != nil:
		s.respond(w, nil, err)
	case namespace.Organization != nil:
		s.respond(w, publicNamespaceOrganizationResponse{Kind: "organization", publicOrganizationResponse: publicOrganizationResponseOf(*namespace.Organization), ViewerRole: string(namespace.Organization.ViewerRole)}, nil)
	case namespace.User != nil:
		s.respond(w, publicNamespaceUserResponse{Kind: "user", publicUserResponse: publicUserResponseOf(*namespace.User, namespace.Repositories)}, nil)
	default:
		s.respond(w, nil, domain.ErrNotFound)
	}
}

// patchMember changes member role (owner only, constructor role fixed).
func (s *Server) patchMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role string `json:"role"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.id.UpdateMemberRole(r.Context(), u.ID, r.PathValue("repositoryID"), r.PathValue("userID"), domain.MemberRole(body.Role))
	s.respond(w, map[string]string{"status": "updated"}, err)
}

// deleteMember removes a member (owner can remove anyone, self can leave — constructor cannot).
func (s *Server) deleteMember(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	err := s.id.RemoveMember(r.Context(), u.ID, r.PathValue("repositoryID"), r.PathValue("userID"))
	s.respond(w, map[string]string{"status": "removed"}, err)
}

func (s *Server) createRepository(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		// TakeOverAddress gives the name to the new repository when it is
		// the old address of a repository that moved away (409
		// repository_address_in_use without it).
		TakeOverAddress bool `json:"take_over_address"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	create := s.id.CreateRepository
	if body.TakeOverAddress {
		create = s.id.CreateRepositoryTakingAddress
	}
	repositoryRecord, err := create(r.Context(), u, body.Name)
	s.respond(w, s.repositoryAccess(r.Context(), u.ID, repositoryRecord), err)
}

func (s *Server) listRepositories(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListRepositories(r.Context(), u.ID)
	// GitHub sync lazy TTL (1 hour): old repositories refreshed in background (response unblocked, in-flight guard to prevent duplicate execution). Result reflected in next query.
	if err == nil {
		for _, repositoryRecord := range out {
			if repositoryRecord.GHVisibilitySync && (repositoryRecord.GHSyncedAt == nil || time.Since(*repositoryRecord.GHSyncedAt) > time.Hour) {
				s.kickVisibilitySync(repositoryRecord.ID)
			}
		}
	}
	views := s.repositoryAccessList(r.Context(), u.ID, out)
	// Whoever has no role in a listed repository may not read its content and is not told its id.
	readable := make([]string, 0, len(views))
	for _, view := range views {
		if view.EffectiveRole != "" {
			readable = append(readable, view.ID)
		}
	}
	ids := s.contextRepoIDs(r.Context(), readable)
	for i := range views {
		views[i].ContextRepoID = ids[views[i].ID]
	}
	s.respond(w, views, err)
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListMembers(r.Context(), u.ID, r.PathValue("repositoryID"))
	s.respond(w, out, err)
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email         string `json:"email"`
		Role          string `json:"role"`
		ExpiresInDays int    `json:"expires_in_days"` // 0=never, negative values result in ErrValidation
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	ttl := time.Duration(body.ExpiresInDays) * 24 * time.Hour
	inv, err := s.id.Invite(r.Context(), u.ID, r.PathValue("repositoryID"), body.Email, domain.MemberRole(body.Role), ttl)
	s.respond(w, inv, err)
}

// listInvites returns the invite list (maintainer or above — invite management screen).
func (s *Server) listInvites(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListInvites(r.Context(), u.ID, r.PathValue("repositoryID"))
	s.respond(w, out, err)
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	repositoryRecord, err := s.id.AcceptInvite(r.Context(), u, r.PathValue("token"))
	s.respond(w, repositoryRecord, err)
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	err := s.id.RevokeInvite(r.Context(), u.ID, r.PathValue("repositoryID"), r.PathValue("token"))
	s.respond(w, map[string]string{"status": "revoked"}, err)
}

// publicOrganizationResponse is an organization's page: name, slug and public
// repositories to everyone, the other fields to its members only.
type publicOrganizationResponse struct {
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name"`
	Slug         string                 `json:"slug"`
	Logo         string                 `json:"logo,omitempty"`
	CreatedAt    time.Time              `json:"created_at,omitzero"`
	Repositories []publicRepositoryView `json:"repositories"`
}

func (s *Server) createOrganization(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	user, _ := userFrom(r.Context())
	organization, err := s.id.CreateOrganization(r.Context(), user, body.Name, body.Slug)
	s.respond(w, organization, err)
}

type organizationAccessView struct {
	domain.Organization
	EffectiveRole domain.OrganizationRole `json:"effective_role,omitempty"`
}

func (s *Server) listOrganizations(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	organizations, err := s.id.ListOrganizations(r.Context(), user.ID)
	result := make([]organizationAccessView, 0, len(organizations))
	for _, organization := range organizations {
		role, _ := s.id.OrganizationRoleOf(r.Context(), organization.ID, user.ID)
		result = append(result, organizationAccessView{Organization: organization, EffectiveRole: role})
	}
	s.respond(w, result, err)
}

func (s *Server) getOrganization(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	organizationID := r.PathValue("organizationID")
	// A deleted organization is not found, for its former members too.
	organization, err := s.id.GetOrganization(r.Context(), organizationID)
	if err != nil {
		s.respond(w, organizationView{}, err)
		return
	}
	if _, ok := s.id.OrganizationRoleOf(r.Context(), organizationID, user.ID); !ok {
		s.respond(w, domain.Organization{}, domain.ErrForbidden)
		return
	}
	s.respond(w, s.organizationView(r.Context(), user.ID, organization), nil)
}

func (s *Server) patchOrganization(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name *string `json:"name"`
		Logo *string `json:"logo"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	if body.Name == nil && body.Logo == nil {
		s.respond(w, domain.Organization{}, domain.ErrValidation)
		return
	}
	user, _ := userFrom(r.Context())
	organization, err := s.id.UpdateOrganizationProfile(r.Context(), user.ID, r.PathValue("organizationID"), body.Name, body.Logo)
	s.respond(w, organization, err)
}

func (s *Server) publicOrganization(w http.ResponseWriter, r *http.Request) {
	viewer, _ := userFrom(r.Context())
	organization, err := s.id.PublicOrganization(r.Context(), r.PathValue("slug"), viewer.ID)
	s.respond(w, publicOrganizationResponseOf(organization), err)
}

// publicOrganizationResponseOf starts from what everyone is told and adds the
// rest from the record, which an outsider's page does not have.
func publicOrganizationResponseOf(organization app.PublicOrganization) publicOrganizationResponse {
	out := publicOrganizationResponse{Name: organization.Name, Slug: organization.Slug, Repositories: publicRepositoryViewsOf(organization.Repositories)}
	if record := organization.Record; record != nil {
		out.ID, out.Logo, out.CreatedAt = record.ID, record.Logo, record.CreatedAt
	}
	return out
}

func (s *Server) listOrganizationMembers(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	members, err := s.id.ListOrganizationMembers(r.Context(), user.ID, r.PathValue("organizationID"))
	s.respond(w, members, err)
}

func (s *Server) patchOrganizationMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role string `json:"role"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	user, _ := userFrom(r.Context())
	// A person who is not a member is invited instead: they accept to join.
	err := s.id.ChangeOrganizationMemberRole(r.Context(), user.ID, r.PathValue("organizationID"), r.PathValue("userID"), domain.OrganizationRole(body.Role))
	s.respond(w, map[string]string{"status": "updated"}, err)
}

func (s *Server) deleteOrganizationMember(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	err := s.id.OffboardOrganizationMember(r.Context(), user.ID, r.PathValue("organizationID"), r.PathValue("userID"), r.URL.Query().Get("repository_access"))
	s.respond(w, map[string]string{"status": "removed"}, err)
}

func (s *Server) getOrganizationPolicy(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	policy, err := s.id.GetOrganizationPolicy(r.Context(), user.ID, r.PathValue("organizationID"))
	s.respond(w, policy, err)
}

func (s *Server) patchOrganizationPolicy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RepositoryCreation          *domain.OrganizationRepositoryCreation `json:"repository_creation"`
		DefaultRepositoryVisibility *domain.Visibility                     `json:"default_repository_visibility"`
		DefaultRepositoryRole       *domain.MemberRole                     `json:"default_repository_role"`
		ExpectedUpdatedAt           *time.Time                             `json:"expected_updated_at"`
		AllowPublicRepositories     *bool                                  `json:"allow_public_repositories"`
		BreakGlassEnabled           *bool                                  `json:"break_glass_enabled"`
		BreakGlassMaxMinutes        *int                                   `json:"break_glass_max_minutes"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	user, _ := userFrom(r.Context())
	policy, err := s.id.GetOrganizationPolicy(r.Context(), user.ID, r.PathValue("organizationID"))
	if err != nil {
		s.respond(w, domain.OrganizationPolicy{}, err)
		return
	}
	if body.RepositoryCreation != nil {
		policy.RepositoryCreation = *body.RepositoryCreation
	}
	if body.DefaultRepositoryVisibility != nil {
		policy.DefaultRepositoryVisibility = *body.DefaultRepositoryVisibility
	}
	if body.DefaultRepositoryRole != nil {
		policy.DefaultRepositoryRole = *body.DefaultRepositoryRole
	}
	if body.ExpectedUpdatedAt != nil {
		policy.UpdatedAt = *body.ExpectedUpdatedAt
	}
	if body.AllowPublicRepositories != nil {
		policy.AllowPublicRepositories = *body.AllowPublicRepositories
	}
	if body.BreakGlassEnabled != nil {
		policy.BreakGlassEnabled = *body.BreakGlassEnabled
	}
	if body.BreakGlassMaxMinutes != nil {
		policy.BreakGlassMaxMinutes = *body.BreakGlassMaxMinutes
	}
	updated, err := s.id.UpdateOrganizationPolicy(r.Context(), user.ID, policy)
	s.respond(w, updated, err)
}

func (s *Server) listOrganizationRepositories(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	repositories, err := s.id.ListOrganizationRepositories(r.Context(), user.ID, r.PathValue("organizationID"))
	s.respond(w, s.repositoryAccessList(r.Context(), user.ID, repositories), err)
}

func (s *Server) createOrganizationRepository(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name            string `json:"name"`
		TakeOverAddress bool   `json:"take_over_address"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	user, _ := userFrom(r.Context())
	create := s.id.CreateOrganizationRepository
	if body.TakeOverAddress {
		create = s.id.CreateOrganizationRepositoryTakingAddress
	}
	repository, err := create(r.Context(), user, r.PathValue("organizationID"), body.Name)
	s.respond(w, s.repositoryAccess(r.Context(), user.ID, repository), err)
}

func (s *Server) listOrganizationAudit(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	events, err := s.id.ListOrganizationAudit(r.Context(), user.ID, r.PathValue("organizationID"), 100)
	s.respond(w, events, err)
}

func (s *Server) createBreakGlassGrant(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RepositoryID string `json:"repository_id"`
		Reason       string `json:"reason"`
		Minutes      int    `json:"minutes"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	user, _ := userFrom(r.Context())
	grant, err := s.id.CreateBreakGlassGrant(r.Context(), user.ID, r.PathValue("organizationID"), body.RepositoryID, body.Reason, body.Minutes)
	s.respond(w, grant, err)
}

func (s *Server) resolveRepositoryConnection(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	resolve := s.id.ResolveRepositoryConnection
	if repoIDFromServer(r.Context()) {
		// This cxt keeps the ID it is given: it gets the repository's
		// address now, under the ID the repository always had.
		resolve = s.id.ResolveKeptRepositoryConnection
	}
	out, err := resolve(r.Context(), user.ID, r.URL.Query().Get("remote_url"))
	s.respond(w, out, err)
}

func (s *Server) repositoryConnectionsForGitOrigin(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())
	out, err := s.id.RepositoryConnectionsForGitOrigin(r.Context(), user.ID, r.URL.Query().Get("git_origin"))
	s.respond(w, map[string]any{"connections": out}, err)
}
