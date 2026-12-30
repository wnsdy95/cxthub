package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Service implements all server inbound use-cases and HTTP read-through.
type Service struct {
	rootPublication bool // configured before serving; cannot override release readiness
	docVerifier     domain.CanonicalDocVerifier
	meta            outbound.MetadataStore
	blobs           outbound.BlobStore
	// repositories resolves bindings and current write authority. A missing adapter
	// denies user writes; explicit trusted system jobs may operate without one.
	repositories outbound.RepositoryStore
	// documentJobStored wakes this process's document worker when a job it
	// stored is committed; nil where no worker runs. Configured before serving.
	documentJobStored func()
	// tokenActivityCache keeps what readers who are not signed in were
	// answered about a person's token activity, for a minute.
	tokenActivityCache tokenActivityCache
	// tokenActivityClock replaces the time a token activity read is made at;
	// nil is the clock.
	tokenActivityClock func() time.Time
	// repositoryStorage puts a repository's storage limit when the GitHub
	// sync changes whether it is public (billing on). Configured before
	// serving; nil where billing is off.
	repositoryStorage RepositoryStoragePolicy
	// searchDirectories keeps the reports of the repositories searched last
	// as a search reads them.
	searchDirectories anchoredSearchDirectories
	// searchRemotes keeps what those searches read of the repositories'
	// hosting providers.
	searchRemotes searchedRemotes
	// searchTexts and searchMarks keep what the searches last read of the
	// conversations, and searchWarming is held while more of them is read
	// for the searches to come, and searchListing while the older ones are
	// listed. searchListed and searchBudget, when a test sets them, stand for
	// conversationDocsListed and anchoredSearchTextBudget.
	searchTexts                  conversationTexts
	searchMarks                  conversationMarks
	searchWarming, searchListing sync.Mutex
	searchListed                 int
	searchBudget                 time.Duration
	// searchEvents keeps the messages the searches last found.
	searchEvents searchedEvents
	// searchPreparing is the last read ahead of the searches of a repository,
	// and searchPrepared names those it was done for, whether what it read is
	// still kept or not (AnchoredReadService.PrepareAnchoredSearch).
	searchPreparing atomic.Pointer[searchPreparation]
	searchPrepared  sync.Map
	// searchKept and searchUnkept say, once a search asked, whether this
	// server may read what keeping them takes (anchoredSearchStore).
	searchKept, searchUnkept atomic.Bool
	// searchPacked and searchUnpacked say the same of the packs
	// (searchPackStore).
	searchPacked, searchUnpacked atomic.Bool
	// searchTurns has one person's searches run one after another.
	searchTurns anchoredSearchTurns
	// searchedSaid keeps where the sessions a search looks at are known to be
	// new from.
	searchedSaid searchedSaid
	// pieceSummaries remembers which events retell what was said before them.
	pieceSummaries pieceSummaries
}

// SetRepositoryStoragePolicy has a repository whose visibility the GitHub
// sync changes get its storage limit in the same transaction: a public
// repository is free with no storage limit, a private one has its plan's.
func (s *Service) SetRepositoryStoragePolicy(policy RepositoryStoragePolicy) {
	s.repositoryStorage = policy
}

// NewService creates a Service with an outbound port injected.
func NewService(meta outbound.MetadataStore, blobs outbound.BlobStore, repositories outbound.RepositoryStore) *Service {
	return &Service{meta: meta, blobs: blobs, repositories: repositories}
}

// --- Helper ---

func difference(all, have []domain.ContentHash) []domain.ContentHash {
	haveSet := make(map[domain.ContentHash]bool, len(have))
	for _, h := range have {
		haveSet[h] = true
	}
	var out []domain.ContentHash
	for _, h := range all {
		if !haveSet[h] {
			out = append(out, h)
		}
	}
	return out
}

func validateHashes(hashes ...domain.ContentHash) error {
	for _, h := range hashes {
		if err := domain.ValidateContentHash(h); err != nil {
			return err
		}
	}
	return nil
}

// --- push use-cases ---

// Negotiate: want (server missing parts) = client haves \ server has (sync protocol step A).
func (s *Service) Negotiate(ctx context.Context, in inbound.PushNegotiateInput) (inbound.PushNegotiateOutput, error) {
	return repositoryReadForRepo(ctx, s, in.RepoID, func(ctx context.Context) (inbound.PushNegotiateOutput, error) {
		if err := domain.ValidateContentHash(in.RepoID); err != nil {
			return inbound.PushNegotiateOutput{}, err
		}
		if err := validateHashes(in.DocHaves...); err != nil {
			return inbound.PushNegotiateOutput{}, err
		}
		haveDocs, err := s.blobs.HasDocs(ctx, in.RepoID, in.DocHaves)
		if err != nil {
			return inbound.PushNegotiateOutput{}, err
		}
		if err := validateHashes(in.ChunkHaves...); err != nil {
			return inbound.PushNegotiateOutput{}, err
		}
		var chunkWants []domain.ContentHash
		if len(in.ChunkHaves) > 0 {
			haveChunks, cerr := s.blobs.HasChunks(ctx, in.RepoID, in.ChunkHaves)
			if cerr != nil {
				return inbound.PushNegotiateOutput{}, cerr
			}
			chunkWants = difference(in.ChunkHaves, haveChunks)
		}
		_, asyncDocs := s.blobs.(outbound.DocJobStore)
		_, storedDocVerification := s.blobs.(outbound.StoredDocVerifier)
		return inbound.PushNegotiateOutput{
			DocIdentitiesSupported:          s.DocumentIdentitiesSupported(),
			RootPublicationEnabled:          s.RootPublicationEnabled(),
			PreparedMemoryArchivesSupported: asyncDocs && storedDocVerification,
			AsyncDocsSupported:              asyncDocs,
			DocWants:                        difference(in.DocHaves, haveDocs),
			ChunksSupported:                 true,
			BoundedChunksSupported:          true,
			ChunkFormatsSupported:           []string{domain.ChunkFormatV1, domain.ChunkFormatV2},
			CIRVersionsSupported:            domain.SupportedCIRVersions(),
			ChunkWants:                      chunkWants,
		}, nil
	})
}

// --- HTTP read pass-through (auxiliary methods for inbound ports) ---

func (s *Service) ensureRepo(ctx context.Context, actorID string, repo domain.Repo) (domain.Repo, error) {
	repo, err := s.resolveRepoRegistration(ctx, actorID, repo)
	if err != nil {
		return domain.Repo{}, err
	}
	existing, err := s.meta.GetRepo(ctx, repo.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.Repo{}, err
	}
	read := err == nil && existing.GitRemoteURL != ""
	stored, err := s.meta.PutRepo(ctx, repo)
	if err != nil {
		return domain.Repo{}, err
	}
	// A repository that just got its Git origin was never read. Its first
	// read is asked for here, so that it starts when this registration is
	// committed and not at the reader's next look for due repositories.
	if !read && stored.GitRemoteURL != "" {
		if err := requestRemoteGitSync(ctx, s.meta, stored.ID, time.Now().UTC()); err != nil {
			return domain.Repo{}, err
		}
	}
	return stored, nil
}

// Resolving identity/authorization does not register or infer a new repository.
func (s *Service) resolveRepoRegistration(ctx context.Context, actorID string, repo domain.Repo) (domain.Repo, error) {
	var err error
	repo, err = s.resolveRepoRegistrationIdentity(ctx, actorID, repo)
	if err != nil {
		return domain.Repo{}, err
	}
	// Git origin verification (onboarding safety measure): If another team member has already connected to the same cxthub URL (same RepoID), and the git origin of the code repo is confirmed, the git origin of the newly connecting local folder must also be the same. If different, it is rejected — "A folder not connected to git in that repository" is prevented from being attached to the same cxthub URL (same origin: URL is the destination, origin is the substance).
	// The first connector confirms the origin (empty → filled), and thereafter, that value holds authority.
	existing, err := s.meta.GetRepo(ctx, repo.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.Repo{}, err
	}
	if err == nil && existing.GitRemoteURL != "" {
		if normalizeGitURL(repo.GitRemoteURL) != normalizeGitURL(existing.GitRemoteURL) {
			return domain.Repo{}, fmt.Errorf(
				"%w: The git origin (%s) of this folder is different from the git (%s) connected to this repository — try again in the corresponding code repo",
				domain.ErrGitOriginMismatch, gitOriginLabel(repo.GitRemoteURL), gitOriginLabel(existing.GitRemoteURL))
		}
	}
	return repo, nil
}

func (s *Service) resolveRepoRegistrationIdentity(ctx context.Context, actorID string, repo domain.Repo) (domain.Repo, error) {
	if err := domain.ValidateContentHash(repo.ID); err != nil {
		return domain.Repo{}, err
	}
	if repo.DefaultBranch != "" {
		if err := domain.ValidateBranchName(repo.DefaultBranch); err != nil {
			return domain.Repo{}, err
		}
	}
	// Binding is always interpreted by the server from the remote URL path (/<owner_username>/<repository-slug>/…). The repository_id in the body is untrusted — assuming RepoID from URL hash, allowing client-specified bindings can lead to arbitrary repository takeover (repo squatting) if a matching repository is not found (fail-closed).
	repo.RemoteURL = domain.SanitizeRemoteURL(repo.RemoteURL)
	repo.GitRemoteURL = domain.SanitizeRemoteURL(repo.GitRemoteURL)
	repositoryID, err := s.repositoryForURL(ctx, repo.RemoteURL)
	if err != nil {
		return domain.Repo{}, err
	}
	repo.RepositoryID = repositoryID

	// The authenticity of RepoID is not the Git origin but the cxthub destination URL. Connecting the same Git repo to multiple users' repositories results in different RemoteURLs, thus different RepoIDs.
	if err := s.checkConnectionID(ctx, actorID, repo.ID, repositoryID, repo.RemoteURL); err != nil {
		return domain.Repo{}, err
	}
	if _, transactional := s.meta.(outbound.RepositoryTransactions); transactional {
		locker, ok := s.repositories.(outbound.RepositoryAccessLocker)
		if !ok {
			return domain.Repo{}, domain.ErrForbidden
		}
		if err := locker.LockRepositoryAccess(ctx, repositoryID, actorID); err != nil {
			return domain.Repo{}, err
		}
		current, err := s.repositoryForURL(ctx, repo.RemoteURL)
		if err != nil {
			return domain.Repo{}, err
		}
		if current != repositoryID {
			return domain.Repo{}, domain.ErrConflict
		}
	}

	// Registration itself creates the state of the target repository. To prevent URL takeover by others before login, context write permissions (member level or above) are required for both initial registration and re-registration.
	record, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.Repo{}, err
	}
	if record.Archived {
		return domain.Repo{}, domain.ErrForbidden
	}
	role, ok := s.repositoryRole(ctx, repositoryID, actorID)
	if !ok || !role.AtLeast(domain.RoleMember) {
		return domain.Repo{}, domain.ErrForbidden
	}

	return repo, nil
}

// checkConnectionID says whether a clone may register under id for the
// repository its address names now. A repository's content ID never changes:
// it is the hash of the address the repository was first connected at, or an
// ID the server gave when that hash was already another repository's. A clone
// registers under the ID its repository has, at any address that names the
// repository now. A new connection registers under its address's hash, or
// under the given ID when the hash is taken.
func (s *Service) checkConnectionID(ctx context.Context, actorID string, id domain.ContentHash, repositoryID, remoteURL string) error {
	stored, err := s.meta.GetRepo(ctx, id)
	switch {
	case err == nil && stored.RepositoryID == repositoryID:
		return nil
	case err == nil && stored.RepositoryID == "":
		// A connection that belongs to no repository yet gets its binding
		// from the address it was derived from.
		if id == domain.HashContent([]byte(normalizeGitURL(remoteURL))) {
			return nil
		}
		return fmt.Errorf("%w: repo id does not match cxthub remote URL", domain.ErrIntegrity)
	case err == nil:
		// The ID is another repository's. A caller who may see that one is
		// told that its clone's address now names this repository; anyone
		// else learns nothing of it.
		if role, ok := s.repositoryRole(ctx, stored.RepositoryID, actorID); ok && role.AtLeast(domain.RoleViewer) {
			return fmt.Errorf("%w: the repository this clone uploaded to is no longer at %s — run cxt update, then cxt setup with that repository's address as it shows on the web", domain.ErrRepoAddressTaken, remoteURL)
		}
		return fmt.Errorf("%w: repo id does not match cxthub remote URL", domain.ErrIntegrity)
	case !errors.Is(err, domain.ErrNotFound):
		return err
	}
	// A repository has one content ID: a repository already connected is
	// not given a second.
	if bindings, ok := s.repositories.(outbound.RepositoryBindings); ok {
		if bound, err := bindings.GetBoundRepo(ctx, repositoryID); err == nil && bound.ID != id {
			return fmt.Errorf("%w: repo id does not match cxthub remote URL", domain.ErrIntegrity)
		} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
	}
	expected, _, err := repoIDForNewConnection(ctx, s.meta, repositoryID, remoteURL)
	if err != nil {
		return err
	}
	if id != expected {
		return fmt.Errorf("%w: repo id does not match cxthub remote URL", domain.ErrIntegrity)
	}
	return nil
}

// storedRepos reads a stored repository by its content ID.
type storedRepos interface {
	GetRepo(context.Context, domain.ContentHash) (domain.Repo, error)
}

// repoIDForNewConnection is the content ID a repository that has none yet
// gets at remoteURL: the address's hash, which every cxt derives from the
// address, unless a repository stored under that hash belongs to another
// repository. The address then was that repository's before it moved, and
// was taken over; this repository gets an ID of its own (assigned is true),
// which only a cxt that keeps the ID the server gives it can use.
func repoIDForNewConnection(ctx context.Context, repos storedRepos, repositoryID, remoteURL string) (id domain.ContentHash, assigned bool, err error) {
	normalized := normalizeGitURL(remoteURL)
	addressID := domain.HashContent([]byte(normalized))
	stored, err := repos.GetRepo(ctx, addressID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return addressID, false, nil
	case err != nil:
		return "", false, err
	case stored.RepositoryID == "" || stored.RepositoryID == repositoryID:
		return addressID, false, nil
	}
	return domain.AssignedRepoID(repositoryID, normalized), true, nil
}

func (s *Service) repositoryRole(ctx context.Context, repositoryID, userID string) (domain.MemberRole, bool) {
	return repositoryRole(ctx, s.repositories, repositoryID, userID)
}

func normalizeGitURL(raw string) string {
	return domain.NormalizeGitRemoteURL(raw)
}

// gitOriginLabel is a label for validation failure messages (empty means "(none)").
func gitOriginLabel(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "(none)"
	}
	return raw
}

func settingsKindOK(kind string) bool { return domain.ValidSettingsKind(kind) }

// GetSecrets returns secret ciphertext envelopes (ciphertext as-is — decryption is on the client).
func (s *Service) GetSecrets(ctx context.Context, repoID domain.ContentHash) ([]byte, error) {
	return repositoryReadForRepo(ctx, s, repoID, func(ctx context.Context) ([]byte, error) {
		if err := domain.ValidateContentHash(repoID); err != nil {
			return nil, err
		}
		return s.meta.GetSecretsEnvelope(ctx, repoID)
	})
}

// GetSettings retrieves setting bundles.
func (s *Service) GetSettings(ctx context.Context, repoID domain.ContentHash, kind string) (domain.SettingsBundle, error) {
	return repositoryReadForRepo(ctx, s, repoID, func(ctx context.Context) (domain.SettingsBundle, error) {
		if err := domain.ValidateContentHash(repoID); err != nil {
			return domain.SettingsBundle{}, err
		}
		if !settingsKindOK(kind) {
			return domain.SettingsBundle{}, domain.ErrNotFound
		}
		return s.meta.GetSettingsBundle(ctx, repoID, kind)
	})
}

// pathSegs splits a URL path into a slice of non-empty segment strings.
func pathSegs(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// repositoryForURL resolves /<owner>/<repository> or an exact historical
// three-segment alias. Aliases retain the original content identity and always
// authorize against their current repository boundary.
func (s *Service) repositoryForURL(ctx context.Context, remoteURL string) (string, error) {
	if s.repositories == nil {
		return "", fmt.Errorf("%w: repository binding store unavailable", domain.ErrForbidden)
	}
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return "", fmt.Errorf("%w: repo remote_url is required", domain.ErrValidation)
	}
	u, err := url.Parse(remoteURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: repo remote_url must be an absolute URL: %q", domain.ErrValidation, remoteURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: repo remote_url scheme must be http or https: %q", domain.ErrValidation, remoteURL)
	}
	seg := pathSegs(u.Path)
	if len(seg) != 2 && len(seg) != 3 {
		return "", fmt.Errorf("%w: repo URL must be <host>/<owner>/<repository> (or an existing legacy connection alias): %q", domain.ErrValidation, remoteURL)
	}
	for _, part := range seg {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%w: repo URL contains an invalid path segment: %q", domain.ErrValidation, remoteURL)
		}
	}
	var repositoryRecord domain.Repository
	if namespaces, ok := s.repositories.(outbound.OrganizationStore); ok {
		if namespace, nerr := namespaces.GetNamespaceBySlug(ctx, seg[0]); nerr == nil {
			repositoryRecord, err = s.repositories.GetRepositoryByNamespacePath(ctx, namespace.ID, strings.Join(seg[1:], "/"))
			if errors.Is(err, domain.ErrNotFound) {
				repositoryRecord, err = s.repositories.GetRepositoryByPath(ctx, seg[0], strings.Join(seg[1:], "/"))
			}
		} else {
			if !errors.Is(nerr, domain.ErrNotFound) {
				return "", nerr
			}
			// The exact stored alias may use a handle predating the registry.
			repositoryRecord, err = s.repositories.GetRepositoryByPath(ctx, seg[0], strings.Join(seg[1:], "/"))
		}
	} else {
		repositoryRecord, err = s.repositories.GetRepositoryByPath(ctx, seg[0], strings.Join(seg[1:], "/"))
	}
	if err != nil {
		return "", fmt.Errorf("%w: repo remote_url does not match an existing repository: %q", domain.ErrForbidden, remoteURL)
	}
	return repositoryRecord.ID, nil
}

func (s *Service) ListRepos(ctx context.Context, team string) ([]domain.Repo, error) {
	return repositoryRead(ctx, s, func(ctx context.Context) ([]domain.Repo, error) {
		repos, err := s.meta.ListRepos(ctx, team)
		if err != nil {
			return nil, err
		}
		for _, r := range repos {
			if err := r.RequiredDocIdentity.Validate(); err != nil {
				return nil, err
			}
		}
		return repos, nil
	})
}

// RepoIDsByRepository answers the content id of each listed repository, in one
// read however many there are. The caller decides who may see them.
func (s *Service) RepoIDsByRepository(ctx context.Context, repositoryIDs []string) (map[string]domain.ContentHash, error) {
	if len(repositoryIDs) == 0 {
		return nil, nil
	}
	return s.meta.RepoIDsByRepository(ctx, repositoryIDs)
}

func (s *Service) GetRepo(ctx context.Context, id domain.ContentHash) (domain.Repo, error) {
	if err := domain.ValidateContentHash(id); err != nil {
		return domain.Repo{}, err
	}
	return s.meta.GetRepo(ctx, id)
}
