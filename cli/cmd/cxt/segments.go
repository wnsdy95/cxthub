package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/hostcheck"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/memory"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	adaptersession "github.com/wnsdy95/cxthub-cli/internal/adapters/session"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/sessionrecords"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// newSegmentReporter wires the read-only readers: Git, the Claude Code session
// files, and the Codex thread databases beside its sessions directory. With a
// cache directory the readers keep what they made of unchanged sources there;
// without one they write nothing anywhere.
func newSegmentReporter(cache string) (*app.SegmentReportService, error) {
	projects, err := providerfs.ClaudeProjectsDir()
	if err != nil {
		return nil, err
	}
	sessions, err := providerfs.CodexSessionsDir()
	if err != nil {
		return nil, err
	}
	claude := sessionrecords.NewClaudeRecords(projects).WithRemoteSession(os.Getenv("CLAUDE_CODE_REMOTE_SESSION_ID"))
	codex := sessionrecords.NewCodexRecords(filepath.Dir(sessions), gitctx.NormalizeRemoteURL)
	if cache != "" {
		claude, codex = claude.WithCache(cache), codex.WithCache(cache)
	}
	return app.NewSegmentReportService(gitctx.NewSessionGitRecords(), claude, codex), nil
}

// newSuspectedCounter counts the strings that look like secrets in the
// conversations of the same sessions. The conversations are read with the
// values in .cxtsecrets masked and without the pattern scrub, which the count
// applies itself (capture.SuspectedInDoc). The Claude Code reader decodes
// only the session files that may hold the repository's sessions
// (ClaudeRecords.Narrowed). It writes nothing anywhere. timed, when set, is
// told how long each step took.
func newSuspectedCounter(timed func(step string, took time.Duration, count int)) (*app.SuspectedCountService, error) {
	projects, err := providerfs.ClaudeProjectsDir()
	if err != nil {
		return nil, err
	}
	codexSessions, err := providerfs.CodexSessionsDir()
	if err != nil {
		return nil, err
	}
	injectScrubOptions()
	// What the record reader learns of each line, the content reader uses. The
	// lines are also looked through as they are read, which takes the
	// repository's masking settings, so Git is read first.
	lines := sessionrecords.NewClaudeLineIndex()
	var git outbound.GitRecordSource = lookingGitRecords{gitctx.NewSessionGitRecords(), lines}
	var claude outbound.SessionRecordSource = sessionrecords.NewClaudeRecords(projects).Narrowed().WithLineIndex(lines)
	var codex outbound.SessionRecordSource = sessionrecords.NewCodexRecords(filepath.Dir(codexSessions), gitctx.NormalizeRemoteURL).InRanges()
	if timed != nil {
		git = timedGitRecords{git, timed}
		claude = timedSessionRecords{claude, "find the Claude Code sessions", timed}
		codex = timedSessionRecords{codex, "find the Codex sessions", timed}
	}
	claudeContent := sessionrecords.NewClaudeContent().WithoutPatternScrub().ReadingAtOnce().WithLineIndex(lines)
	hitsOf := func(found map[string]capture.SuspectedHit) map[string]app.SuspectedHit {
		out := make(map[string]app.SuspectedHit, len(found))
		for value, hit := range found {
			out[value] = app.SuspectedHit{Kind: string(hit.Kind), From: string(hit.From)}
		}
		return out
	}
	return app.NewSuspectedCountService(app.NewSegmentReportService(git, claude, codex).ReadingAtOnce(), map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: claudeContent,
		domain.ProviderCodex:  sessionrecords.NewCodexContent(filepath.Dir(codexSessions)).WithoutPatternScrub(),
	}, app.SuspectedFilters{
		Find: func(doc domain.CIRDocument, root string) map[string]app.SuspectedHit {
			return hitsOf(capture.SuspectedInDoc(doc, root))
		},
		Read: func(ctx context.Context, root string, session domain.SessionRecordRanges, ids []string) (map[string]app.SuspectedHit, bool, error) {
			found, read, err := claudeContent.SuspectedIn(ctx, root, session, ids)
			return hitsOf(found), read, err
		},
		Kinds:   names(capture.SuspectedKinds),
		Sources: names(capture.SuspectedSources),
		Shape: func(kind, value string) string {
			return capture.SuspectedShape(capture.SuspectedKind(kind), value)
		},
		Shapes: capture.SuspectedShapes,
		PathLike: func(kind, value string) bool {
			return capture.SuspectedPath(capture.SuspectedKind(kind), value)
		},
		Placeholder: capture.SuspectedPlaceholder,
		Named: func(kind, value string) bool {
			return capture.SuspectedNamed(capture.SuspectedKind(kind), value)
		},
		Tracked:    gitctx.TrackedStrings,
		Registered: capture.SuspectedRegistered,
		Tier: func(root string) string {
			if tier := capture.LoadScrubOptions(root).Tier; tier != "" {
				return string(tier)
			}
			return string(capture.ScrubStandard)
		},
		Timed: timed,
	}), nil
}

func names[T ~string](values []T) []string {
	out := make([]string, len(values))
	for index, value := range values {
		out[index] = string(value)
	}
	return out
}

// lookingGitRecords has the lines index look through what is read after Git
// for the repository Git names.
type lookingGitRecords struct {
	*gitctx.SessionGitRecords
	lines *sessionrecords.ClaudeLineIndex
}

func (g lookingGitRecords) ReadGitRecords(ctx context.Context, cwd string) (domain.GitRecords, []domain.UnreadSessionRecord, error) {
	records, unread, err := g.SessionGitRecords.ReadGitRecords(ctx, cwd)
	if err == nil {
		g.lines.LookAs(records.Root)
	}
	return records, unread, err
}

// timedGitRecords tells how long reading Git took, the commits' files
// included.
type timedGitRecords struct {
	outbound.GitRecordSource
	timed func(step string, took time.Duration, count int)
}

func (g timedGitRecords) ReadGitRecords(ctx context.Context, cwd string) (domain.GitRecords, []domain.UnreadSessionRecord, error) {
	started := time.Now()
	records, unread, err := g.GitRecordSource.ReadGitRecords(ctx, cwd)
	g.timed("read Git", time.Since(started), len(records.Worktrees))
	return records, unread, err
}

func (g timedGitRecords) CommitFiles(ctx context.Context, root, sha string) ([]string, error) {
	source, ok := g.GitRecordSource.(outbound.CommitFileSource)
	if !ok {
		return nil, domain.ErrNotFound
	}
	started := time.Now()
	files, err := source.CommitFiles(ctx, root, sha)
	g.timed("read a commit's files", time.Since(started), 1)
	return files, err
}

// timedSessionRecords tells how long a tool's records took to read.
type timedSessionRecords struct {
	source outbound.SessionRecordSource
	step   string
	timed  func(step string, took time.Duration, count int)
}

func (t timedSessionRecords) ReadSessionRecords(ctx context.Context, scope domain.SessionRecordScope) (domain.SessionRecordBatch, error) {
	started := time.Now()
	batch, err := t.source.ReadSessionRecords(ctx, scope)
	t.timed(t.step, time.Since(started), len(batch.Sessions))
	return batch, err
}

// newSegmentUploader adds the repository's server to the same readers. It
// builds no local store.
func newSegmentUploader(cfg config, cache string, background bool) (*app.SegmentUploadService, error) {
	reports, err := newSegmentReporter(cache)
	if err != nil {
		return nil, err
	}
	remote := backendclient.NewResolvedBackendClient(func() (string, string, error) { return configuredTransport(cfg) }).WithOrigin(configuredOrigin(cfg)).WithUploadToken(uploadTokenFor(cfg))
	// The label tells the uploader's own computers apart, like a device login's.
	machine, _ := os.Hostname()
	service := app.NewSegmentUploadService(reports, remote, remotecfg.Wrap(cfg.RepoRoot, gitctx.NewGitContextAdapter()).CurrentRepo, machine)
	service.WithPlace(uploadingPlace(os.Getenv, remotecfg.SegmentsComputer(cfg.RepoRoot), machine))
	// Content is masked with the repository's policy, exactly as capture
	// does, and always sent as the whole document: the one format the server
	// reads. A preference for root documents that an earlier version kept in
	// .cxt/config is not read.
	injectScrubOptions()
	// So are the subjects of the commits a report names, and the session's
	// title.
	masking := func(mask func(root string) (func(string) string, error)) func(context.Context, string) (func(string) string, error) {
		return func(ctx context.Context, folder string) (func(string) string, error) {
			roots, err := gitctx.ResolveRepositoryRoots(ctx, folder)
			if err != nil {
				return nil, err
			}
			return mask(roots.SharedRoot)
		}
	}
	service.WithSubjectMask(masking(capture.SubjectMask)).WithTitleMask(masking(capture.TitleMask))
	content := backendclient.NewSessionContentUploader(remote, func(context.Context) (domain.DocumentIdentity, error) {
		return domain.DocumentIdentityLegacy, nil
	})
	// A Codex thread's conversation is read from the same directory its
	// records were listed from.
	codexSessions, err := providerfs.CodexSessionsDir()
	if err != nil {
		return nil, err
	}
	// The collector runs while the person works: it masks a conversation
	// with half of the computer at most. A push someone waits for uses all.
	scrubWorkers := 0
	if background {
		scrubWorkers = max(1, runtime.GOMAXPROCS(0)/2)
	}
	claudeContent := sessionrecords.NewClaudeContent().WithScrubWorkers(scrubWorkers)
	codexContent := sessionrecords.NewCodexContent(filepath.Dir(codexSessions)).WithScrubWorkers(scrubWorkers)
	service.WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{
		// A suspected string met in one tool's session is masked in the
		// other's too.
		domain.ProviderClaude: claudeContent.LearningFrom(codexContent),
		domain.ProviderCodex:  codexContent.LearningFrom(claudeContent),
	})
	// A session is written down at each commit it made, by the rules a
	// capture's memory is made by: from the segment that ends at the commit,
	// without the summaries the tool wrote when it compacted the conversation,
	// and the tool's own memory, masked like the conversation.
	service.WithSummaries(remote, memory.NewSessionSummarizer(map[domain.ProviderKind]outbound.MemorySource{
		domain.ProviderClaude: memory.NewClaudeMemorySource(),
		domain.ProviderCodex:  memory.NewCodexMemorySource(),
	}, memory.NewRuleDistiller(), capture.ScrubNativeMemory))
	// Sessions that were removed from the server are not sent again.
	service.WithRemovals(remote)
	// A report the server holds with records the tool's files here no longer
	// have is not replaced: that would drop them from the server.
	service.WithRecordGuard(remote)
	// The token usage of each session goes up after its report, pinned to
	// the report the server holds.
	service.WithUsage(remote)
	// A copy of what is sent for each session, and a log of the uploads, is
	// kept in the repository's .cxt folder, where cxt is set up.
	service.WithUploadRecords(storage.NewSessionUploadFiles(gitctx.ContextRoot), time.Now)
	// A person's push and the automatic collector never compare, send or
	// keep the same session at once, and the later of the two never replaces
	// a newer report with the older records it read.
	service.WithSessionLocks(gitctx.NewCollectorFiles(), func(message string) { fmt.Fprintln(os.Stderr, message) })
	// Branch IDs live in Git's own branch configuration.
	// The server is told the names of this computer's worktrees, never their
	// paths, so that a worktree no session worked in is still listed.
	// An automatic run asks the server to read the Git host once this clone's
	// branches of origin changed: after a push or a fetch.
	service.WithRemoteReadRequests(gitctx.OriginBranches, remote.RequestRemoteGitRefresh)
	// An automatic run also tells the server which pushes this clone made
	// and whether the run ended well, so that a push without a session can be
	// told from one made on a computer where cxt does not run.
	printed, _, _ := buildVersions()
	service.WithCollectorReports(remote, gitctx.OriginPushes, printed)
	service.WithSuspectedAnswers(func(ctx context.Context, cwd string) {
		if rules, err := suspectedRules(); err == nil {
			_, _ = app.TakeSuspectedAnswers(ctx, cwd, rules)
		}
	})
	return service.WithBranchIDs(gitctx.NewBranchIDs(), remote, gitctx.NewBranchID).WithWorktreeList(remote), nil
}

// newSegmentCollector is the same upload for the detached collector a hook
// wakes. It adds the memory of what was sent, kept beside Git's own files.
func newSegmentCollector(cfg config) (inbound.SegmentCollector, *gitctx.CollectorFiles, error) {
	// A run nobody waits for reads again only what changed. The cache is the
	// user's own, outside every repository and every tool's records.
	cache := ""
	if dir, err := os.UserCacheDir(); err == nil {
		cache = filepath.Join(dir, "cxthub", "session-records-v1")
	}
	service, err := newSegmentUploader(cfg, cache, true)
	if err != nil {
		return nil, nil, err
	}
	// Each run records which program made it, for doctor.
	service.WithProgram(programPath())
	files := gitctx.NewCollectorFiles()
	// Content is rebuilt when the masking policy, the document identity or
	// what the readers make of the same records changes. The identity is
	// always the whole document's, as it always was for a clone without a
	// root preference, so such a clone reads nothing again. A clone that sent
	// root documents before gets another epoch: none of the parts it
	// remembers from then is sent again.
	epoch := func(context.Context, string) string {
		policy, _ := capture.ScrubPolicyFingerprint(cfg.RepoRoot)
		return segmentContentEpoch(policy, string(domain.DocumentIdentityLegacy))
	}
	return service.WithCollectorState(files, time.Now, epoch), files, nil
}

// segmentContentEpoch is what a conversation the collector built was built
// under: the masking policy, the document identity and what this release's
// readers make of the same records. When it changes, the conversation is
// built again.
func segmentContentEpoch(policy, identity string) string {
	return policy + "\n" + identity + "\n" + sessionrecords.ContentVersion
}

// newSegmentCare wires what reads the records kept in the repository's .cxt
// folder. It needs no server and no reader of the tools' records.
func newSegmentCare() *app.SegmentCareService {
	return app.NewSegmentCareService(storage.NewSessionUploadFiles(gitctx.ContextRoot))
}

// newSegmentCareWithServer adds the repository's server and the uploader,
// for what changes a session there.
func newSegmentCareWithServer(cfg config) (*app.SegmentCareService, error) {
	uploader, err := newSegmentUploader(cfg, "", false)
	if err != nil {
		return nil, err
	}
	reporter, err := newSegmentReporter("")
	if err != nil {
		return nil, err
	}
	remote := backendclient.NewResolvedBackendClient(func() (string, string, error) { return configuredTransport(cfg) }).WithOrigin(configuredOrigin(cfg)).WithUploadToken(uploadTokenFor(cfg))
	return newSegmentCare().WithServer(remote, remotecfg.Wrap(cfg.RepoRoot, gitctx.NewGitContextAdapter()).CurrentRepo, uploader, time.Now).
		WithLocalFacts(reporter, segmentLocalFacts, gitctx.CommitsOnOrigin).WithRecentlyOnOrigin(gitctx.RecentlyOnOrigin), nil
}

// segmentLocalFacts reads what this computer says about uploading from the
// repository holding cwd: whether cxt is set up there, whether automatic
// upload is on, whether a server is configured, and the collector's memory.
func segmentLocalFacts(ctx context.Context, cwd string) app.SegmentLocalFacts {
	root, setUp := gitctx.ContextRoot(ctx, cwd)
	if !setUp {
		root = cwd
	}
	_, origin := remotecfg.Origin(root)
	facts := app.SegmentLocalFacts{SetUp: setUp, AutoOn: remotecfg.SegmentsAuto(root), Connected: origin || os.Getenv("CXT_REMOTE") != ""}
	if state, err := gitctx.NewCollectorFiles().LoadCollectorState(ctx, cwd); err == nil && state.Version == domain.CollectorStateVersion && state.EnabledAt != "" {
		facts.Collector = &state
	}
	// What this computer says about updating cxt itself, without the network.
	facts.Update = updateFacts(ctx, root, facts.Collector)
	// The folder the repository is in, on Windows and in WSL.
	facts.Host = hostcheck.Facts(root)
	// The agent hooks outside the repository: the user-level Claude Code
	// hooks and the Codex hooks.
	facts.AgentHooks = agenthooks.Facts()
	if facts.AgentHooks != nil && setUp {
		origin, _ := remotecfg.Origin(root)
		facts.AgentHooks.NotListed = !hookRepositoryListed(ctx, cwd) && !agenthooks.Listed(origin, root)
	}
	return facts
}

// segmentValueFlags are the flags of cxt segments that take a value.
var segmentValueFlags = map[string]bool{"--at": true, "--branch": true, "--to": true}

// segmentPositionals returns the arguments of cxt segments that are neither
// flags nor the value of one. They were validated before this path is
// reached.
func segmentPositionals(args []string) []string {
	var out []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case segmentValueFlags[arg]:
			index++ // its value
		case len(arg) > 0 && arg[0] != '-':
			out = append(out, arg)
		}
	}
	return out
}

// segmentFlagValue returns the value given for a flag, as "--flag value" or
// "--flag=value"; empty when it was not given.
func segmentFlagValue(args []string, name string) string {
	for index, arg := range args {
		if arg == name && index+1 < len(args) {
			return args[index+1]
		}
		if len(arg) > len(name) && arg[:len(name)+1] == name+"=" {
			return arg[len(name)+1:]
		}
	}
	return ""
}

// newSessionFork wires what a fork needs: Git for a branch, and for a
// continued conversation the repository's server and the writers of each
// tool's session files.
func newSessionFork(cfg config) *app.SessionForkService {
	remote := backendclient.NewResolvedBackendClient(func() (string, string, error) { return configuredTransport(cfg) }).WithOrigin(configuredOrigin(cfg)).WithUploadToken(uploadTokenFor(cfg))
	return app.NewSessionForkService(gitctx.NewForkBranches(), remote, remotecfg.Wrap(cfg.RepoRoot, gitctx.NewGitContextAdapter()).CurrentRepo,
		map[domain.ProviderKind]outbound.ProviderCodec{domain.ProviderClaude: codec.NewClaudeCodec(), domain.ProviderCodex: codec.NewCodexCodec()},
		map[domain.ProviderKind]outbound.SessionMaterializer{domain.ProviderClaude: adaptersession.NewClaudeMaterializer(), domain.ProviderCodex: adaptersession.NewCodexMaterializer()})
}

// uploadingPlace reads where this run is from the environment Claude Code
// gives the commands of a cloud session: CLAUDE_CODE_REMOTE is "true" there,
// CLAUDE_CODE_REMOTE_SESSION_ID names the cloud session and
// CLAUDE_CODE_SESSION_ID the session's records on this computer. Without all
// three it says nothing of a cloud session's records; CloudID, which the
// collector's report names, needs only the first two. The computer's name is
// given only when the user turned segments.computer on.
func uploadingPlace(getenv func(string) string, shareComputer bool, machine string) domain.UploadingPlace {
	var place domain.UploadingPlace
	if getenv("CLAUDE_CODE_REMOTE") == "true" {
		remote := getenv("CLAUDE_CODE_REMOTE_SESSION_ID")
		if domain.ValidCloudSessionRemoteID(remote) {
			place.CloudID = remote
		}
		link := domain.CloudSessionLinkFromRemoteID(remote)
		if id := getenv("CLAUDE_CODE_SESSION_ID"); link != "" && domain.ValidAnchoredSessionID(id) {
			place.CloudSession, place.SessionID = link, id
		}
	}
	if shareComputer {
		place.Computer = machine
	}
	return place
}
