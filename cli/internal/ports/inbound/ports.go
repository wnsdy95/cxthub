package inbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// RepositoryConnector registers the repository of a folder with its server.
type RepositoryConnector interface {
	// Connect registers the repository and returns the server's record of it.
	Connect(ctx context.Context, cwd string) (ConnectOutput, error)
}

// ConnectOutput is the result of RepositoryConnector.Connect.
type ConnectOutput struct {
	// Repo is a server-confirmed record. Binds to repository if RepositoryID != "" (web display).
	Repo domain.Repo
}

// InitRepo is a use-case port for registering the current repo and creating a local .cxt/ store (compatibility rules).
// Called by CLI cxt setup/init/repo create.
type InitRepo interface {
	// Init takes an InitInput and registers the repo and creates a .cxt/ store.
	Init(ctx context.Context, in InitInput) (InitOutput, error)
}

// --- DTOs (domain model comments detailed DTO. Field names/types are contracts) ---

// BranchSummaries tells a session what the newest commits of the branch its
// folder is on did and what the sessions that made them answered last, once
// for each branch the session comes to, and at the start of a session gives a
// short note on the CXTHub MCP tools. emit writes the text to the session's
// tool, once for each call; it counts as given only after emit returned
// without an error.
type BranchSummaries interface {
	DeliverBranchSummary(ctx context.Context, in BranchSummaryInput, emit func(text string) error) error
}

type BranchSummaryInput struct {
	Cwd       string
	Provider  domain.ProviderKind
	SessionID string
	// SessionStart is set when the session starts or resumes, and not at a
	// prompt.
	SessionStart bool
	// Above is set when the session runs in a folder above the repository
	// at Cwd, not in it: the note then names the repository.
	Above bool
	// Taken is how many characters the hook gives beside this text
	// (domain.HookContextMaxText bounds both).
	Taken int
}

// InitInput is the DTO for InitRepo.Init (compatibility rules).
type InitInput struct {
	// Cwd is the target working directory for registration.
	Cwd string
}

// InitOutput is the DTO output of InitRepo.Init (compatibility rules).
type InitOutput struct {
	// RepoID is the ID of the registered repo (normalized remote URL or ContentHash of cwd).
	RepoID string
	// LocalStorePath is the local .cxt/ store path created.
	LocalStorePath string
}
