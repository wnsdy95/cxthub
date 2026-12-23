package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SegmentUploadService uploads the report SegmentReportService computes, one
// report per session. Like the report it reads everything again on each call.
// What it writes on this computer is said by its options: branch IDs in Git's
// configuration, the collector's memory, and a copy of what it sent.
type SegmentUploadService struct {
	reports *SegmentReportService
	remote  outbound.AnchoredSessionRemote
	repo    func(ctx context.Context, cwd string) (domain.Repo, error)
	machine string
	// place is what the run knows of where it runs, for where each range
	// was worked.
	place domain.UploadingPlace
	// contentRemote and content are set together by WithSessionContent.
	contentRemote outbound.SessionContentRemote
	content       map[domain.ProviderKind]outbound.SessionContentSource
	// branchIDs, branchRemote and newBranchID are set together by WithBranchIDs.
	branchIDs    outbound.BranchIDStore
	branchRemote outbound.BranchLedgerRemote
	newBranchID  func() (string, error)
	// worktreeRemote is set by WithWorktreeList.
	worktreeRemote outbound.WorktreeListRemote
	// summaryRemote and summarizer are set together by WithSummaries.
	summaryRemote outbound.AnchoredSummaryRemote
	summarizer    outbound.SessionSummarizer
	// removalRemote is set by WithRemovals.
	removalRemote outbound.AnchoredRemovalRemote
	// storedRemote is set by WithRecordGuard.
	storedRemote outbound.AnchoredStoredRemote
	// uploadRecords and clock are set by WithUploadRecords.
	uploadRecords outbound.SessionUploadRecords
	clock         func() time.Time
	// locks and lockNotice are set together by WithSessionLocks.
	locks      outbound.SessionUploadLocks
	lockNotice func(message string)
	// originBranches and requestRemoteRead are set together by
	// WithRemoteReadRequests.
	originBranches    func(ctx context.Context, cwd string) (string, error)
	requestRemoteRead func(ctx context.Context, repoID string) error
	// collectorRemote, originPushes and version are set together by
	// WithCollectorReports.
	collectorRemote outbound.CollectorReportRemote
	originPushes    func(ctx context.Context, cwd string) ([]domain.RecordedPush, error)
	version         string
	// program is the path of the running cxt, set by WithProgram.
	program string
	// usageRemote is set by WithUsage.
	usageRemote outbound.AnchoredUsageRemote
	// state, now and contentEpoch are set together by WithCollectorState.
	state        outbound.CollectorStateStore
	now          func() time.Time
	contentEpoch func(ctx context.Context, cwd string) string
	// takeAnswers applies what a person answered about suspected strings
	// (WithSuspectedAnswers).
	takeAnswers func(ctx context.Context, cwd string)
	// subjects masks the commit subjects of a repository (WithSubjectMask).
	subjects func(ctx context.Context, folder string) (func(string) string, error)
}

// timeNow is the collector's time, or the computer's without a collector
// state.
func (s *SegmentUploadService) timeNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// WithPlace sets what the run knows of where it runs.
func (s *SegmentUploadService) WithPlace(place domain.UploadingPlace) *SegmentUploadService {
	s.place = place
	return s
}

// WithSubjectMask has the subjects of the commits a report names masked before
// it is sent. open answers what masks them for the repository that holds
// folder. Without it, or while it fails, as when .cxtsecrets cannot be read, a
// report is sent without them.
func (s *SegmentUploadService) WithSubjectMask(open func(ctx context.Context, folder string) (func(string) string, error)) *SegmentUploadService {
	s.subjects = open
	return s
}

// subjectMask is what masks the subjects of one run, or nil when they are to
// be left out.
func (s *SegmentUploadService) subjectMask(ctx context.Context, folder string) func(string) string {
	if s.subjects == nil {
		return nil
	}
	mask, err := s.subjects(ctx, folder)
	if err != nil {
		return nil
	}
	return mask
}

// NewSegmentUploadService creates the service. machine is the label the
// uploader's own computers are told apart by; it may be empty.
func NewSegmentUploadService(reports *SegmentReportService, remote outbound.AnchoredSessionRemote, repo func(context.Context, string) (domain.Repo, error), machine string) *SegmentUploadService {
	return &SegmentUploadService{reports: reports, remote: remote, repo: repo, machine: machine}
}

// WithSessionContent also uploads the conversation of each session's own
// records, read back by the given tool's source, and names it in the report.
// A tool without a source gets its report without content, and says so.
func (s *SegmentUploadService) WithSessionContent(remote outbound.SessionContentRemote, sources map[domain.ProviderKind]outbound.SessionContentSource) *SegmentUploadService {
	s.contentRemote, s.content = remote, sources
	return s
}

// WithSummaries also writes each session down at the commits it made and
// stores those summaries on the server, after the session's report. A summary
// is made from the conversation up to the commit, so it needs WithSessionContent.
func (s *SegmentUploadService) WithSummaries(remote outbound.AnchoredSummaryRemote, summarizer outbound.SessionSummarizer) *SegmentUploadService {
	s.summaryRemote, s.summarizer = remote, summarizer
	return s
}

// WithBranchIDs also gives every branch of the repository an ID in Git's own
// branch configuration, and registers with the server the IDs of branches
// Git's records show on origin. This is the one thing a run writes on this
// computer.
func (s *SegmentUploadService) WithBranchIDs(store outbound.BranchIDStore, remote outbound.BranchLedgerRemote, newID func() (string, error)) *SegmentUploadService {
	s.branchIDs, s.branchRemote, s.newBranchID = store, remote, newID
	return s
}

// WithRemovals makes every run ask the server which of the caller's sessions
// were removed from it, and send nothing of those: neither the report nor the
// conversation. A removed session is uploaded again only after it is allowed
// again.
func (s *SegmentUploadService) WithRemovals(remote outbound.AnchoredRemovalRemote) *SegmentUploadService {
	s.removalRemote = remote
	return s
}

// WithRecordGuard makes every run compare, before it sends anything of a
// session, the report the server holds of the session with the records the
// run read, and send nothing of a session whose report there holds records
// the report built now would not keep on the server: replacing it would drop
// them. A run reads the server's report of each session it is about to send;
// a run that sends many reads one listing of the caller's reports instead,
// and the copy kept under .cxt/sessions then stands for the server's report
// when the log says it is the report the server last took from here and the
// listing says the server still holds it. A session is held back only after
// the server's report was read, except by an automatic run that reads the
// same records as the run that held it back before. A resend of a copy reads
// the server's report too.
func (s *SegmentUploadService) WithRecordGuard(remote outbound.AnchoredStoredRemote) *SegmentUploadService {
	s.storedRemote = remote
	return s
}

// WithUploadRecords also keeps, in the repository's .cxt folder, a copy of
// what is sent for each session and a log of the uploads. The copies are a
// record to compare the server with. The collector reads only the log, for a
// refusal that pauses a session (domain.PausedByRefusal).
func (s *SegmentUploadService) WithUploadRecords(records outbound.SessionUploadRecords, clock func() time.Time) *SegmentUploadService {
	s.uploadRecords, s.clock = records, clock
	return s
}

// WithSessionLocks makes every run hold the session's lock while it
// compares, sends and keeps the copy of one session, so that two runs on this
// computer, a person's push or resend and the automatic collector, never
// interleave on the same session, from whichever worktree.
//
// The lock alone does not order them: a run that read the tools' records
// before another run sent the session may hold records older than the report
// the server took since. Each session therefore has a send counter that a
// run moves, under the lock, just before it sends the session's report. A
// run reads every counter before it reads the records; once it holds a
// session's lock and finds the counter moved since, it trusts nothing it
// learned of the session before (its memory of what it sent, a report of the
// server's it read, the listing's hash, the copy) and reads the server's
// report again, and the record guard (WithRecordGuard) keeps the newer
// report when this run's records lack some of it.
//
// A run a person started waits at most sessionLockWait for a session another
// run is on, and says so through notice when it starts waiting; a session it
// could not lock in time is not sent, and the run goes on. Where the locks
// cannot be made at all (a folder it may not write, a file system without
// locks), notice says so and the run goes on without them, as runs did
// before there were locks.
func (s *SegmentUploadService) WithSessionLocks(locks outbound.SessionUploadLocks, notice func(message string)) *SegmentUploadService {
	s.locks, s.lockNotice = locks, notice
	return s
}

// sessionLockWait is how long a run a person started waits for a session
// that another run of this computer is uploading.
var sessionLockWait = 3 * time.Minute

// notice tells the person, when there is a way to.
func (s *SegmentUploadService) notice(message string) {
	if s.lockNotice != nil {
		s.lockNotice(message)
	}
}

// runLocks is the session locks of one run: nil fields when there are none.
// A lock that cannot be taken for a reason other than the run's end turns
// the locks off for the rest of the run, said once.
type runLocks struct {
	place outbound.SessionLockPlace
	// sends is every session's send counter as it was before the run read
	// the records.
	sends func(domain.SessionUploadKey) uint64
}

// openLocks opens the run's session locks and reads the send counters. It
// is called before the records are read.
func (s *SegmentUploadService) openLocks(ctx context.Context, cwd string) *runLocks {
	if s.locks == nil {
		return &runLocks{}
	}
	place, err := s.locks.OpenSessionLocks(ctx, cwd)
	if err == nil {
		var sends func(domain.SessionUploadKey) uint64
		if sends, err = place.Sends(); err == nil {
			return &runLocks{place: place, sends: sends}
		}
	}
	s.notice(fmt.Sprintf("cxt: the session locks cannot be used here (%v); uploading without them, so a run started at the same time may send an older report of a session", err))
	return &runLocks{}
}

// heldSession is the outcome of taking one session's lock.
type heldSession struct {
	// lock is nil when the run goes on without one.
	lock outbound.SessionLock
	// newer says that another run sent the session since this run read
	// the records.
	newer bool
	// waited says that a run a person started gave up waiting for it.
	waited bool
}

// unlock lets the lock go, when one is held.
func (h heldSession) unlock() {
	if h.lock != nil {
		h.lock.Unlock()
	}
}

// sending moves the session's send counter before its report is sent.
func (s *SegmentUploadService) sending(h heldSession, key domain.SessionUploadKey) {
	if h.lock != nil {
		if err := h.lock.Sending(); err != nil {
			s.notice(fmt.Sprintf("cxt: the send counter of %s %s could not be written (%v); a run started at the same time may not see this upload", key.Provider, key.SessionID, err))
		}
	}
}

// lockSession takes a session's lock. Only the end of ctx is an error. A
// run a person started (manual) waits at most sessionLockWait; a lock that
// cannot be made is said and the run goes on without it.
func (s *SegmentUploadService) lockSession(ctx context.Context, locks *runLocks, key domain.SessionUploadKey, manual bool) (heldSession, error) {
	if locks.place == nil {
		return heldSession{}, nil
	}
	wait, cancel := ctx, context.CancelFunc(func() {})
	if manual {
		wait, cancel = context.WithTimeout(ctx, sessionLockWait)
	}
	defer cancel()
	lock, err := locks.place.Lock(wait, key, func() {
		s.notice(fmt.Sprintf("cxt: another cxt on this computer is uploading %s %s; waiting for it to finish", key.Provider, key.SessionID))
	})
	switch {
	case err == nil:
		return heldSession{lock: lock, newer: locks.sends != nil && lock.Sends() != locks.sends(key)}, nil
	case ctx.Err() != nil:
		return heldSession{}, ctx.Err()
	case wait.Err() != nil:
		return heldSession{waited: true}, nil
	}
	// What keeps one lock from being taken keeps the others: the run goes on
	// without locks, and says so once.
	locks.place, locks.sends = nil, nil
	s.notice(fmt.Sprintf("cxt: the lock of %s %s cannot be taken (%v); uploading without the session locks for the rest of this run, so a run started at the same time may send an older report of a session", key.Provider, key.SessionID, err))
	return heldSession{}, nil
}

// lockWaitReason says why a session a person asked for was not sent.
func lockWaitReason() string {
	return fmt.Sprintf("another cxt on this computer was uploading this session for %s; nothing of it was sent by this run, and the server keeps what it holds. Run the command again once that upload ended", sessionLockWait)
}

// WithWorktreeList also tells the server which worktrees the repository has
// on this computer: each folder's name and the branch checked out in it.
func (s *SegmentUploadService) WithWorktreeList(remote outbound.WorktreeListRemote) *SegmentUploadService {
	s.worktreeRemote = remote
	return s
}

// pushWorktrees reports the worktree list. It does not stop the run: what
// did not happen is said in the result and the next run tries again.
func (s *SegmentUploadService) pushWorktrees(ctx context.Context, repoID string, worktrees []domain.RecordedWorktree, auto *collectorRun) (*domain.SegmentPushWorktrees, error) {
	registrations := domain.WorktreeRegistrations(worktrees)
	out := &domain.SegmentPushWorktrees{Listed: len(registrations)}
	sent := ""
	if auto != nil {
		// An automatic run reports again only when the list differs from
		// what it last reported.
		if sent = domain.Fingerprint(struct {
			Machine   string                        `json:"machine"`
			Worktrees []domain.WorktreeRegistration `json:"worktrees"`
		}{s.machine, registrations}); sent == auto.state.Worktrees {
			out.Reported = true
			return out, nil
		}
	}
	err := s.worktreeRemote.ReportWorktrees(ctx, repoID, s.machine, registrations)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}
	if err != nil {
		out.NotReported = err.Error()
		return out, nil
	}
	out.Reported = true
	if auto != nil {
		auto.state.Worktrees = sent
	}
	return out, nil
}

// pushBranchIDs assigns and registers branch IDs. Neither step stops the
// run: what did not happen is said in the result and the next run fills it.
func (s *SegmentUploadService) pushBranchIDs(ctx context.Context, cwd, repoID string, auto *collectorRun) (*domain.SegmentPushBranches, error) {
	out := &domain.SegmentPushBranches{}
	branches, assigned, err := EnsureBranchIDs(ctx, s.branchIDs, cwd, s.newBranchID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}
	out.Assigned = assigned
	if err != nil {
		out.NotAssigned = err.Error()
		// What Git holds is still worth registering.
		err = s.branchIDs.WithBranchIDLock(ctx, cwd, func() error {
			var readErr error
			branches, readErr = s.branchIDs.LocalBranches(ctx, cwd)
			return readErr
		})
		if err != nil {
			out.NotRegistered = "the repository's branches could not be read"
			return out, nil
		}
	}
	for _, branch := range branches {
		if domain.ValidBranchID(branch.ID) {
			out.WithID++
		}
	}
	registrations := domain.BranchRegistrations(branches)
	out.OnOrigin = len(registrations)
	if len(registrations) == 0 {
		return out, nil
	}
	sent := ""
	if auto != nil {
		// An automatic run registers again only when the branches or their
		// IDs differ from what it last registered.
		if sent = domain.Fingerprint(registrations); sent == auto.state.Branches {
			out.Registered = len(registrations)
			return out, nil
		}
	}
	results, err := s.branchRemote.RegisterBranchIDs(ctx, repoID, registrations)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}
	if err != nil {
		out.NotRegistered = err.Error()
		return out, nil
	}
	out.Registered = len(results)
	if auto != nil {
		auto.state.Branches = sent
	}
	return out, nil
}

// WithCollectorState enables CollectSegments. state is the memory of what
// was sent; contentEpoch names the masking policy and the document identity
// content is built with, so that a change of either rebuilds it.
func (s *SegmentUploadService) WithCollectorState(state outbound.CollectorStateStore, now func() time.Time, contentEpoch func(ctx context.Context, cwd string) string) *SegmentUploadService {
	s.state, s.now, s.contentEpoch = state, now, contentEpoch
	return s
}

// WithSuspectedAnswers applies, before a run reads any conversation, what a
// person answered in an agent session about strings masked as suspected
// secrets. It never fails the run: without it they stay masked.
func (s *SegmentUploadService) WithSuspectedAnswers(take func(ctx context.Context, cwd string)) *SegmentUploadService {
	s.takeAnswers = take
	return s
}

// WithRemoteReadRequests makes an automatic run ask the server to read the
// repository from its Git host when origin's branches, as this clone holds
// them, are not what they were when it last asked: this computer pushed or
// fetched. The server opens a part of a session once it has seen its commit
// on the host, and without being asked it reads the host only every few
// hours. branches reads Git's own records and asks no remote.
func (s *SegmentUploadService) WithRemoteReadRequests(branches func(ctx context.Context, cwd string) (string, error), request func(ctx context.Context, repoID string) error) *SegmentUploadService {
	s.originBranches, s.requestRemoteRead = branches, request
	return s
}

// askForRemoteRead asks the server to read the remote when origin's branches
// changed in this clone since it was last asked. It never fails the run. The
// branches are remembered once the server answered: it took the request, or
// it said that it knows no Git host for the repository, which it would say
// again about the same branches. A request that got no such answer is made
// again by the next run. A clone that holds no branch of origin has nothing
// the server could read, and asks nothing.
func (s *SegmentUploadService) askForRemoteRead(ctx context.Context, cwd, repoID string, state *domain.CollectorState) {
	if s.originBranches == nil || s.requestRemoteRead == nil {
		return
	}
	branches, err := s.originBranches(ctx, cwd)
	if err != nil || strings.TrimSpace(branches) == "" {
		return
	}
	held := domain.Fingerprint(branches)
	if held == state.OriginBranches {
		return
	}
	if err := s.requestRemoteRead(ctx, repoID); err != nil && !noGitHostToRead(err) {
		return
	}
	state.OriginBranches = held
}

// WithCollectorReports makes an automatic run tell the server about the
// collector itself: the pushes this clone made, as Git recorded them, and
// what went wrong in the run. The server uses it to say of a push that came
// without a session whether it was made where cxt runs. pushes reads Git's
// own records and asks no remote; version is the version of this program.
func (s *SegmentUploadService) WithCollectorReports(remote outbound.CollectorReportRemote, pushes func(ctx context.Context, cwd string) ([]domain.RecordedPush, error), version string) *SegmentUploadService {
	s.collectorRemote, s.originPushes, s.version = remote, pushes, version
	return s
}

// WithProgram names the file of the running cxt, which an automatic run
// records with its version, so that doctor can tell when more than one cxt
// program works in a repository.
func (s *SegmentUploadService) WithProgram(path string) *SegmentUploadService {
	s.program = path
	return s
}

// reportCollector tells the server about the collector when there is
// something to say that the server was not told yet: this clone pushed or
// fetched, so origin's branches as it holds them are other ones, or its run
// ended otherwise than the last one it reported. A run with nothing new
// sends nothing. It never fails the run; what the server did not take is
// sent again by the next run.
func (s *SegmentUploadService) reportCollector(ctx context.Context, cwd, repoID string, state *domain.CollectorState, runErr error) {
	if s.collectorRemote == nil || s.originPushes == nil || ctx.Err() != nil {
		return
	}
	report := domain.CollectorReport{Machine: s.machine, Version: domain.CollectorLine(s.version, domain.CollectorVersionLimit), RunError: domain.CollectorRunError(runErr),
		Cloud: s.place.CollectorCloud()}
	report.ShortLived = report.Cloud != nil
	branches := ""
	if s.originBranches != nil {
		branches, _ = s.originBranches(ctx, cwd)
	}
	about := domain.Fingerprint(struct {
		Report   domain.CollectorReport `json:"report"`
		Branches string                 `json:"branches"`
	}{report, branches})
	if about == state.Reported {
		return
	}
	pushes, err := s.originPushes(ctx, cwd)
	if err != nil {
		return
	}
	report.Pushes = pushes
	if s.collectorRemote.ReportCollector(ctx, repoID, report) == nil {
		state.Reported = about
	}
}

// noGitHostToRead reports the server's answer that the repository has no Git
// origin it could read.
func noGitHostToRead(err error) bool {
	var status statusCodeError
	return errors.As(err, &status) && status.StatusCode() == 409
}

var _ inbound.SegmentUploader = (*SegmentUploadService)(nil)
var _ inbound.SegmentCollector = (*SegmentUploadService)(nil)

// refusedSessionReport reports whether the server refused this one report
// rather than the caller: the identifier belongs to another account, or the
// report is too large or not well formed. Other sessions can still be stored.
func refusedSessionReport(err error) bool {
	var status statusCodeError
	if !errors.As(err, &status) {
		return false
	}
	code := status.StatusCode()
	return code == 409 || code == 413 || code == 422
}

// refusalCode names a refusal of a report for the session's log: the
// server's code, or its HTTP status when it gave none.
func refusalCode(err error) string {
	if code := serverCode(err); code != "" {
		return code
	}
	var status statusCodeError
	if errors.As(err, &status) {
		return fmt.Sprintf("status %d", status.StatusCode())
	}
	return "refused"
}

// refusesHeldWork reports whether a server from before
// domain.SegmentLinkHeldWork refused a report that names a commit linked by
// it, for that rule: it names no other rule it does not know.
func refusesHeldWork(err error, body domain.AnchoredSessionBody) bool {
	return serverCode(err) == "validation" && strings.Contains(err.Error(), "names a commit without a full number or a known rule") && body.NamesHeldWork()
}

// serverCode is the server's code for a refusal, such as content_not_held
// (the report names a conversation document the repository does not hold) or
// conversation_kept (a report without the conversation was not taken over one
// with it). It is empty for an error that carries none.
func serverCode(err error) string {
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ErrorCode()
	}
	return ""
}

// PushSegments uploads every session of the repository holding cwd. It is
// the run a person asks for: it reads everything, sends every report and lets
// the server say what changed.
func (s *SegmentUploadService) PushSegments(ctx context.Context, cwd string) (domain.SegmentPushResult, error) {
	if s.takeAnswers != nil {
		s.takeAnswers(ctx, cwd)
	}
	return s.push(ctx, cwd, nil, nil, false)
}

// PushSegmentsOf uploads only the named sessions, by the same rules as
// PushSegments: everything is read again, and the report, the conversation
// and the summaries of each named session are sent. A session the tools'
// records on this computer do not hold is named in the result.
func (s *SegmentUploadService) PushSegmentsOf(ctx context.Context, cwd string, keys []domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return s.pushNamed(ctx, cwd, keys, false)
}

// PushSessionDroppingMissing uploads one named session by the same rules as
// PushSegmentsOf, and replaces the report the server holds of it even when
// that report holds records the tool's files on this computer no longer
// have. Those records are then no longer on the server; the result and the
// session's log say how many, and from when to when.
func (s *SegmentUploadService) PushSessionDroppingMissing(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return s.pushNamed(ctx, cwd, []domain.SessionUploadKey{key}, true)
}

func (s *SegmentUploadService) pushNamed(ctx context.Context, cwd string, keys []domain.SessionUploadKey, dropMissing bool) (domain.SegmentPushResult, error) {
	if s.takeAnswers != nil {
		s.takeAnswers(ctx, cwd)
	}
	only := make(map[string]bool, len(keys))
	for _, key := range keys {
		only[domain.CollectorSessionKey(key.Provider, key.SessionID)] = true
	}
	result, err := s.push(ctx, cwd, nil, only, dropMissing)
	if err != nil {
		return result, err
	}
	handled := map[string]bool{}
	for _, session := range result.Sessions {
		handled[domain.CollectorSessionKey(session.Provider, session.ID)] = true
	}
	for _, key := range keys {
		if !handled[domain.CollectorSessionKey(key.Provider, key.SessionID)] {
			result.NotFound = append(result.NotFound, key)
		}
	}
	return result, nil
}

// CollectSegments is the run that needs nobody to ask for it. It reads the
// same records by the same rules, and differs from PushSegments in two ways
// only: it leaves out sessions whose records all lie before automatic reading
// began in this repository, and it remembers what it sent so that it sends
// only what changed since.
func (s *SegmentUploadService) CollectSegments(ctx context.Context, cwd string) (domain.SegmentPushResult, error) {
	if s.state == nil || s.now == nil {
		return domain.SegmentPushResult{}, fmt.Errorf("automatic session report upload unavailable")
	}
	repo, err := s.repo(ctx, cwd)
	if err != nil {
		return domain.SegmentPushResult{}, err
	}
	state, err := s.state.LoadCollectorState(ctx, cwd)
	if err != nil {
		return domain.SegmentPushResult{}, err
	}
	now := s.now().UTC()
	if state.Version != domain.CollectorStateVersion || state.EnabledAt == "" {
		// Automatic reading begins now. Earlier sessions wait for a request.
		state = domain.CollectorState{Version: domain.CollectorStateVersion, EnabledAt: now.Format(time.RFC3339Nano)}
	}
	// What was sent was sent to one repository on one server.
	if target := string(repo.ID) + "\n" + repo.RemoteURL; state.Target != target {
		state.Target, state.Sessions, state.Branches, state.Worktrees, state.OriginBranches, state.Reported = target, nil, "", "", "", ""
	}
	if state.Sessions == nil {
		state.Sessions = map[string]domain.CollectorSessionState{}
	}
	enabledAt, err := time.Parse(time.RFC3339Nano, state.EnabledAt)
	if err != nil {
		enabledAt = now
		state.EnabledAt = now.Format(time.RFC3339Nano)
	}
	run := &collectorRun{state: &state, enabledAt: enabledAt}
	// Before the epoch, which an answer changes.
	if s.takeAnswers != nil {
		s.takeAnswers(ctx, cwd)
	}
	if s.contentEpoch != nil {
		run.epoch = s.contentEpoch(ctx, cwd)
	}
	result, runErr := s.push(ctx, cwd, run, nil, false)
	if runErr == nil {
		// After the uploads: the server reads the host with the reports it
		// was just given.
		s.askForRemoteRead(ctx, cwd, string(repo.ID), &state)
	}
	// Whether the run ended well or not: the server is told which pushes
	// this clone made, and what went wrong.
	s.reportCollector(ctx, cwd, string(repo.ID), &state, runErr)
	state.LastRun = &domain.CollectorRun{At: now.Format(time.RFC3339Nano), Millis: s.now().UTC().Sub(now).Milliseconds(), Stored: result.Stored, Unchanged: result.Unchanged, Refused: result.Refused, Kept: result.Kept, Protected: result.Protected,
		Version: domain.CollectorLine(s.version, domain.CollectorVersionLimit), Path: s.program}
	if result.Usage != nil {
		state.LastRun.UsageNotSent, state.LastRun.UsageRefused = result.Usage.NotSent, result.Usage.Refused
	}
	if runErr != nil {
		state.LastRun.Error = runErr.Error()
	}
	// What was sent before a failure was still sent.
	if err := s.state.SaveCollectorState(context.WithoutCancel(ctx), cwd, state); err != nil && runErr == nil {
		runErr = err
	}
	return result, runErr
}

// collectorRun carries the memory of an automatic run.
type collectorRun struct {
	state     *domain.CollectorState
	enabledAt time.Time
	epoch     string
}

// push is one run. auto carries the memory of an automatic run and is nil for
// a run a person asked for; only, when it is not nil, names the sessions the
// run is for. dropMissing, for a run a person asked for by naming sessions,
// replaces their reports even where the server holds records this computer
// no longer has.
func (s *SegmentUploadService) push(ctx context.Context, cwd string, auto *collectorRun, only map[string]bool, dropMissing bool) (domain.SegmentPushResult, error) {
	result := domain.SegmentPushResult{Version: 1, Automatic: auto != nil, Sessions: []domain.SegmentPushSession{}, Unread: []domain.UnreadSessionRecord{}}
	if s.reports == nil || s.remote == nil || s.repo == nil {
		return result, fmt.Errorf("session report upload unavailable")
	}
	repo, err := s.repo(ctx, cwd)
	if err != nil {
		return result, err
	}
	if s.branchIDs != nil && s.branchRemote != nil {
		if result.Branches, err = s.pushBranchIDs(ctx, cwd, string(repo.ID), auto); err != nil {
			return result, err
		}
	}
	// The send counters are read before the records: a counter that moved
	// since says another run sent the session, maybe with records this run
	// did not read (WithSessionLocks).
	locks := s.openLocks(ctx, cwd)
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return result, err
	}
	if auto != nil && auto.state.HeldWorkRefusedSince(s.timeNow()) {
		// The server refused a link by held work not long ago.
		inputs.CommitFiles = nil
	}
	if s.worktreeRemote != nil {
		if result.Worktrees, err = s.pushWorktrees(ctx, string(repo.ID), inputs.Git.Worktrees, auto); err != nil {
			return result, err
		}
	}
	// Sessions that were removed from the server are not sent. The server
	// would refuse their report; asking first keeps their conversation from
	// being uploaded before that refusal. The server is asked once, and only
	// when the run is about to send something, or to build the report of a
	// session that holds copies of another's records.
	var removed map[string]domain.AnchoredSessionRemoval
	listRemoved := func() (map[string]domain.AnchoredSessionRemoval, error) {
		if s.removalRemote == nil {
			return nil, nil
		}
		if removed == nil {
			listed, err := s.removalRemote.ListRemovedAnchoredSessions(ctx, string(repo.ID))
			if err != nil {
				return nil, err
			}
			removed = make(map[string]domain.AnchoredSessionRemoval, len(listed))
			for _, removal := range listed {
				removed[domain.CollectorSessionKey(removal.Provider, removal.SessionID)] = removal
			}
		}
		return removed, nil
	}
	removalOf := func(key string) (domain.AnchoredSessionRemoval, bool, error) {
		listed, err := listRemoved()
		if err != nil {
			return domain.AnchoredSessionRemoval{}, false, err
		}
		removal, gone := listed[key]
		return removal, gone, nil
	}
	reports := &serverReports{remote: s.storedRemote, repoID: string(repo.ID)}
	read, readRecords := domain.BuildSegmentReportWithRecords(inputs)
	var sentAs func(held domain.SessionRecordRanges) bool
	if auto != nil {
		// The last run that sent the session left the server a report
		// built from exactly these records.
		sentAs = func(held domain.SessionRecordRanges) bool {
			memory := auto.state.Sessions[domain.CollectorSessionKey(held.Provider, held.ID)]
			return memory.Sent != "" && memory.ContentKey == domain.SessionContentKey(held, auto.epoch)
		}
	}
	// wanted names the sessions the run reads again. An automatic run reads
	// a session again only when its records changed since it was sent.
	// Records a removed session held change the report of the session that
	// holds them, so it is read again in every run while it holds them.
	wanted := func(index int) bool {
		session := read.Sessions[index]
		key := domain.CollectorSessionKey(session.Provider, session.ID)
		if only != nil && !only[key] {
			return false
		}
		return auto == nil || domain.InAutomaticScope(session, auto.enabledAt) && auto.state.Sessions[key].ContentKey != domain.SessionContentKey(readRecords[index], auto.epoch)
	}
	// A session the collector held back is held back again from its log
	// line while it reads the same records, without asking the server
	// anything: it alone does not make the run ask which sessions are
	// removed. Should it not be held back again, the run asks before it
	// compares it (see below).
	heldBefore := func(index int) bool {
		session := read.Sessions[index]
		return auto != nil && auto.state.Sessions[domain.CollectorSessionKey(session.Provider, session.ID)].HeldBack != ""
	}
	report, records := read, readRecords
	var removedHeld removedRecords
	// considered says that the records of removed sessions were looked for
	// before the reports were built: the run asked which sessions are
	// removed. It did unless every session it reads again was held back, or
	// the list could not be read.
	considered := false
	ownedWithoutRemoved := func(ask bool) error {
		var err error
		report, records, removedHeld, considered, err = s.withoutRemovedOwners(ctx, cwd, inputs, read, readRecords, wanted, func(index int) bool {
			return ask || wanted(index) && !heldBefore(index)
		}, listRemoved, reports, sentAs)
		return err
	}
	// A list or a report that cannot be read here is read again before
	// anything is sent, and stops the run there.
	_ = ownedWithoutRemoved(false)
	// The tool's own memory is read for the folder a session started in.
	folders := make(map[string]string, len(inputs.Sessions))
	for _, recorded := range inputs.Sessions {
		folders[domain.CollectorSessionKey(recorded.Provider, recorded.ID)] = recorded.StartFolder
	}
	maskSubject := s.subjectMask(ctx, inputs.Git.Root)
	plan := domain.BuildAnchoredUploadPlan(report, inputs.Git.Commits, maskSubject, s.machine, s.place)
	result.Unread = append(result.Unread, report.Unread...)
	result.AgentCallsWithoutSender = plan.CallsWithoutSender
	// owners names the session of the report each record belongs to. It is
	// built only for a session whose files hold copies of other sessions'
	// records.
	var owners map[recordOwnerKey]int
	// consider looks for the records of removed sessions before a session is
	// compared and anything of it may be sent, when the reports were built
	// without: every session the run read again was held back before. It
	// says whether the reports were built again; the sessions keep their
	// order, and the one about to be sent is taken up again from the start.
	consider := func() (bool, error) {
		if considered {
			return false, nil
		}
		if err := ownedWithoutRemoved(true); err != nil {
			return false, err
		}
		plan = domain.BuildAnchoredUploadPlan(report, inputs.Git.Commits, maskSubject, s.machine, s.place)
		result.AgentCallsWithoutSender = plan.CallsWithoutSender
		owners = nil
		return true, nil
	}
	stopped := func(err error) error {
		return fmt.Errorf("stopped after %d of %d session reports: %w", len(result.Sessions), len(plan.Uploads), err)
	}
	// Token usage goes up after each report, and never stops the run.
	var usage *usageRun
	if s.usageRemote != nil {
		usage = &usageRun{out: &domain.SegmentPushUsage{}}
		result.Usage = usage.out
	}
	// notSent records a removed session in the result, in the collector's
	// memory and in the session's log.
	notSent := func(session domain.SegmentPushSession, key string, removal domain.AnchoredSessionRemoval) {
		session.State, session.Reason = domain.SegmentPushRemoved, removedSessionReason(removal)
		session.Content, session.ContentReason = "", ""
		result.Removed++
		if auto != nil {
			// What was sent is no longer on the server.
			delete(auto.state.Sessions, key)
		}
		if s.uploadRecords != nil && s.clock != nil {
			_ = s.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), cwd, domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID},
				domain.SessionUploadLogEntry{At: s.clock().UTC().Format(time.RFC3339Nano), Automatic: auto != nil, Action: domain.SessionActionNotSent, Reason: session.Reason})
		}
		result.Sessions = append(result.Sessions, session)
	}
	// What the files set aside of a session hold, by session.
	aside := map[string]*domain.RecordedAside{}
	for _, recorded := range inputs.Sessions {
		if recorded.Aside != nil {
			aside[domain.CollectorSessionKey(recorded.Provider, recorded.ID)] = recorded.Aside
		}
	}
	ownerOf := func(provider domain.ProviderKind, id string) (int, bool) {
		if owners == nil {
			owners = map[recordOwnerKey]int{}
			for owner, held := range records {
				for _, ids := range held.Ranges {
					for _, record := range ids {
						owners[recordOwnerKey{held.Provider, record}] = owner
					}
				}
			}
		}
		owner, ok := owners[recordOwnerKey{provider, id}]
		return owner, ok
	}
	// refusedForGood names the sessions whose report the server refused in
	// this run for a reason another upload meets again: all but a report
	// naming a part the server no longer holds, which the next run uploads
	// again.
	refusedForGood := map[string]bool{}
	// withoutOrigin is set once the server refused where reports were worked,
	// in this run or, for an automatic run, less than a day ago.
	withoutOrigin := auto != nil && auto.state.OriginRefusedSince(s.timeNow())
	// skipped names the sessions an automatic run took as unchanged without
	// asking the server, as their report is the one it last sent. The server
	// may hold another report of such a session by now: one sent from
	// another computer or by a person's push, or none after a removal taken
	// back. confirmed says, once asked, whether it still holds the one sent.
	skipped := map[string]bool{}
	confirmed := map[int]bool{}
	// confirm asks the server whether it still holds the report the
	// collector last sent of the session at index, which it skipped. When it
	// does not, the collector forgets that it sent it, so that the next run
	// compares and sends it.
	confirm := func(index int) bool {
		if done, asked := confirmed[index]; asked {
			return done
		}
		upload := plan.Uploads[index]
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		memory := auto.state.Sessions[key]
		stored, found, err := reports.get(ctx, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
		done := err == nil && found && memory.BodyHash != "" && stored.BodyHash == memory.BodyHash
		if !done {
			memory.Sent, memory.BodyHash = "", ""
			auto.state.Sessions[key] = memory
		}
		confirmed[index] = done
		return done
	}
	// stores says what becomes, once this run is done, of the records that
	// belong to the session at index: kept on the server when the run is for
	// that session and the server stored its report in this run, or holds
	// it unchanged, with its conversation. A record's owner comes before the
	// other sessions that hold it, but for one that took it back from a
	// removed session, so its upload is normally over by the time the guard
	// of another session asks; one that has not been uploaded yet is not
	// stored. A record taken back from the report the server holds of its
	// owner is not asked about (removedRecords.fromServer). ask says
	// whether the server may be asked which sessions are removed; without
	// it, only a list this run already read says so. A removed session is
	// said as such before anything else, whether or not the run is for it:
	// no run sends it.
	stores := func(index int, ask bool) (ownerOutcome, error) {
		upload := plan.Uploads[index]
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		if ask || removed != nil {
			if _, gone, err := removalOf(key); err != nil {
				return ownerUnstored, err
			} else if gone {
				return ownerRemoved, nil
			}
		}
		if only != nil && !only[key] || auto != nil && !domain.InAutomaticScope(report.Sessions[index], auto.enabledAt) {
			return ownerUnsent, nil
		}
		for _, done := range result.Sessions {
			if done.Provider == upload.Provider && done.ID == upload.SessionID {
				stored := done.State == domain.SegmentPushStored || done.State == domain.SegmentPushUnchanged
				switch {
				case stored && done.Content == domain.SegmentContentNotUploaded:
					// The server holds its report without its conversation:
					// the records are in no conversation there.
					return ownerUnstored, nil
				case done.State == domain.SegmentPushUnchanged && skipped[key]:
					return ownerSkipped, nil
				case stored:
					return ownerStored, nil
				case done.State == domain.SegmentPushRemoved:
					return ownerRemoved, nil
				case done.State == domain.SegmentPushRefused && refusedForGood[key]:
					return ownerRefused, nil
				}
				return ownerUnstored, nil
			}
		}
		return ownerUnstored, nil
	}
	// guarded is what the guard compares of the session at index: its
	// records, which of them are on the server once the run is done, and the
	// sessions its copies belong to whose report does not hold them there.
	guarded := func(index int, ask bool) (recordGuard, error) {
		held := records[index]
		guard := recordGuard{read: held.Read, aside: aside[domain.CollectorSessionKey(held.Provider, held.ID)]}
		var copyOwner map[int]int
		sent := map[int]bool{}
		named := map[string]bool{}
		removedOwner := func(name string) {
			if !named[name] {
				named[name] = true
				guard.owners.Removed = append(guard.owners.Removed, name)
			}
		}
		for position, record := range held.Read {
			if !record.Copy {
				continue
			}
			if copyOwner == nil {
				copyOwner = map[int]int{}
			}
			owner, ok := ownerOf(held.Provider, record.ID)
			if !ok {
				// A record a removed session held belongs to no session.
				copyOwner[position] = -1
				if session, isWithheld := removedHeld.withheld[held.Provider][record.ID]; isWithheld {
					removedOwner(string(held.Provider) + " " + session)
				}
				continue
			}
			if removedHeld.fromServer[domain.CollectorSessionKey(records[owner].Provider, records[owner].ID)][record.ID] {
				// Its owner took it back from the report the server holds of
				// that owner: whatever becomes of that owner's upload in this
				// run, a report of it holds the record once the run is done.
				continue
			}
			copyOwner[position] = owner
			if _, known := sent[owner]; known {
				continue
			}
			outcome, err := stores(owner, ask)
			if err != nil {
				return guard, err
			}
			sent[owner] = outcome == ownerStored || outcome == ownerSkipped
			name := string(records[owner].Provider) + " " + records[owner].ID
			switch outcome {
			case ownerSkipped:
				guard.unconfirmed = append(guard.unconfirmed, owner)
			case ownerUnsent:
				guard.owners.Unsent = append(guard.owners.Unsent, name)
			case ownerUnstored:
				guard.owners.Unstored = append(guard.owners.Unstored, name)
			case ownerRefused:
				guard.owners.Refused = append(guard.owners.Refused, name)
			case ownerRemoved:
				removedOwner(name)
			}
		}
		if copyOwner != nil {
			guard.kept = func(position int) bool {
				owner, copied := copyOwner[position]
				return !copied || owner >= 0 && sent[owner]
			}
		}
		if len(guard.unconfirmed) > 0 {
			skippedOwner := make(map[int]bool, len(guard.unconfirmed))
			for _, owner := range guard.unconfirmed {
				skippedOwner[owner] = true
			}
			guard.strict = func(position int) bool {
				owner, copied := copyOwner[position]
				return !copied || owner >= 0 && sent[owner] && !skippedOwner[owner]
			}
			guard.confirm = func(owner int) (string, bool) {
				if confirm(owner) {
					return "", true
				}
				sent[owner] = false
				return string(records[owner].Provider) + " " + records[owner].ID, false
			}
		}
		if auto != nil {
			guard.fingerprint = domain.RecordsReadFingerprint(guard.read, guard.kept)
		}
		return guard, nil
	}
	// notReplaced records a session whose report on the server holds records
	// this computer no longer has: nothing of it is sent, the server keeps
	// its report, and the run goes on with the other sessions. The
	// collector's memory of what was sent stays as it was, so that the next
	// run compares again; it only remembers which records this run read, so
	// that a run that reads the same ones holds the session back without
	// asking the server again.
	notReplaced := func(session domain.SegmentPushSession, lack storedLack) {
		if auto != nil {
			key := domain.CollectorSessionKey(session.Provider, session.ID)
			memory := auto.state.Sessions[key]
			memory.HeldBack = lack.fingerprint
			auto.state.Sessions[key] = memory
		}
		lacking := lack.lacking
		session.State, session.Revision, session.Lacking = domain.SegmentPushProtected, lack.revision, &lacking
		session.Reason = domain.RecordsLackingReason(domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID}, lacking)
		if lack.newer {
			session.Reason = domain.NewerReportReason(lacking)
		}
		if session.Content == domain.SegmentContentNotUploaded {
			result.ContentNotUploaded--
		}
		session.Content, session.ContentReason = "", ""
		result.Protected++
		if s.uploadRecords != nil && s.clock != nil {
			_ = s.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), cwd, domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID},
				domain.SessionUploadLogEntry{At: s.clock().UTC().Format(time.RFC3339Nano), Automatic: auto != nil, Report: domain.SegmentPushProtected,
					Revision: lack.revision, ServerHash: lack.hash, Reason: session.Reason, Lacking: lacking})
		}
		result.Sessions = append(result.Sessions, session)
	}
	// release lets go of the lock of the session the run is on: at the end of
	// that session, however it ends, and when the run stops.
	release := func() {}
	defer func() { release() }()
	// The plan holds one upload per session of the report, in the same order.
	for index := 0; index < len(plan.Uploads); index++ {
		release()
		release = func() {}
		upload := plan.Uploads[index]
		if err := ctx.Err(); err != nil {
			return result, err
		}
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		if only != nil && !only[key] {
			continue
		}
		if auto != nil && !domain.InAutomaticScope(report.Sessions[index], auto.enabledAt) {
			result.BeforeAutomatic++
			continue
		}
		session := domain.SegmentPushSession{Provider: upload.Provider, ID: upload.SessionID}
		if !domain.ValidAnchoredSessionID(upload.SessionID) {
			session.State, session.Reason = domain.SegmentPushRefused, "the tool's session identifier cannot be used as a key on the server"
			result.Refused++
			refusedForGood[key] = true
			result.Sessions = append(result.Sessions, session)
			continue
		}
		// Nothing of the session is compared, sent or kept while another run
		// of this computer is on it. One that sent it after this run read the
		// records makes all this run learned of it before stale: the server
		// is asked again.
		held, err := s.lockSession(ctx, locks, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}, auto == nil)
		if err != nil {
			return result, stopped(err)
		}
		release = held.unlock
		if held.waited {
			session.State, session.Reason = domain.SegmentPushKept, lockWaitReason()
			result.Kept++
			result.Busy++
			result.Sessions = append(result.Sessions, session)
			continue
		}
		newer := held.newer
		if newer {
			reports.forget(domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
		}
		var remembered domain.CollectorSessionState
		if auto != nil {
			remembered = auto.state.Sessions[key]
		}
		// refusal is the server's code for a refusal of the report that
		// another upload meets again, which the session's log keeps.
		refusal := ""
		// paused holds the session back, before anything of it is sent, when
		// the run is automatic and the session's log says the server refused
		// its report for a reason another upload meets again: uploading its
		// conversation again would only leave documents on the server that
		// no report names (domain.PausedByRefusal).
		pausedAsked, pausedNow := false, false
		paused := func() bool {
			if pausedAsked {
				return pausedNow
			}
			pausedAsked = true
			if auto == nil || s.uploadRecords == nil {
				return false
			}
			sessionKey := domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}
			kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, sessionKey, false)
			if err != nil {
				return false
			}
			entry, until, ok := domain.PausedByRefusal(kept.Log, s.timeNow(), s.version)
			if !ok {
				return false
			}
			pausedNow = true
			if session.Content == domain.SegmentContentNotUploaded {
				result.ContentNotUploaded--
			}
			session.Content, session.ContentReason = "", ""
			session.State, session.Reason = domain.SegmentPushRefused, domain.PausedReason(sessionKey, entry, until)
			result.Refused++
			result.Paused++
			refusedForGood[key] = true
			result.Sessions = append(result.Sessions, session)
			return true
		}
		// A server that refused where reports were worked is sent them
		// without it, and they are remembered so, until it is asked again.
		if withoutOrigin {
			upload.Body = upload.Body.WithoutOrigin()
		}
		// Whether the last run held the session back is for the guard only:
		// a run that does not hold it back forgets it. After another run sent
		// the session it says nothing.
		heldBack := remembered.HeldBack
		remembered.HeldBack = ""
		if newer {
			heldBack = ""
		}
		// The report the server holds of the session is compared with the
		// records read now once, before the first thing of the session is
		// sent: its conversation, or else its report.
		var compared *storedLack
		guard := func() (storedLack, error) {
			if compared == nil {
				held, err := guarded(index, true)
				if err != nil {
					return storedLack{}, err
				}
				lack, err := s.lackOnServer(ctx, cwd, string(repo.ID), upload, held, heldBack, reports)
				if err != nil {
					return lack, err
				}
				lack.newer = newer
				compared = &lack
			}
			return *compared, nil
		}
		replacing := dropMissing && only != nil && only[key]
		// heldAgain holds the session back again, before the server is asked
		// anything, when the run is automatic and reads the very records the
		// run that last held it back read, as its log line says: nothing it
		// could send is new. Which sessions are removed is taken from a list
		// this run already read, if any; a removal made since is found by the
		// run that next finds the session changed.
		heldAgain := func() bool {
			if heldBack == "" || replacing || compared != nil {
				return false
			}
			held, err := guarded(index, false)
			if err != nil {
				return false
			}
			lack, again := s.heldBackAgain(ctx, cwd, upload, held, heldBack)
			if !again {
				return false
			}
			compared = &lack
			notReplaced(session, lack)
			return true
		}
		// What this run built of the conversation; nothing when it was not read.
		var attached attachedContent
		// readKey is the conversation's ContentKey while a summary is owed.
		readKey := ""
		if s.contentRemote != nil {
			contentKey := ""
			if auto != nil {
				contentKey = domain.SessionContentKey(records[index], auto.epoch)
			}
			state, reason, reused := domain.SegmentContentState(""), "", false
			if auto != nil && remembered.ContentKey == contentKey && !newer {
				// The same records in the same epoch: the same document.
				switch {
				case remembered.Content == nil:
					state, reused = domain.SegmentContentNone, true
				case upload.Body.AttachContent(remembered.Content.Parts, remembered.FirstEvent, remembered.Events):
					state, reused = domain.SegmentContentStored, true
				}
			}
			if !reused {
				// The conversation is about to be read back and sent.
				if paused() || heldAgain() {
					continue
				}
				if rebuilt, err := consider(); err != nil {
					return result, stopped(err)
				} else if rebuilt {
					index--
					continue
				}
				removal, gone, removalErr := removalOf(key)
				if removalErr != nil {
					return result, stopped(removalErr)
				}
				if gone {
					notSent(session, key, removal)
					continue
				}
				if lack, err := guard(); err != nil {
					return result, stopped(err)
				} else if lack.lacking.Records > 0 && !replacing {
					notReplaced(session, lack)
					continue
				}
				// The parts sealed in an earlier run hold while the epoch is
				// the same: the masking and the document identity.
				var sealed []domain.SessionPartState
				if auto != nil && remembered.PartsEpoch == auto.epoch {
					sealed = remembered.Parts
				}
				attached, err = s.attachContent(ctx, string(repo.ID), inputs.Git.Root, records[index], &upload.Body, sealed)
				if err != nil {
					return result, stopped(err)
				}
				state, reason = attached.state, attached.reason
				remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = "", nil, nil, nil
				switch state {
				case domain.SegmentContentStored:
					remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = contentKey, upload.Body.Content, attached.first, attached.count
					remembered.PartsEpoch, remembered.Parts = "", attached.sealed
					if auto != nil {
						remembered.PartsEpoch = auto.epoch
					}
				case domain.SegmentContentNone:
					remembered.ContentKey = contentKey
				}
			}
			if attached.whole != nil && s.summaryRemote != nil && s.summarizer != nil && domain.AnchoredSummaryOwed(upload.Body, remembered.Summarized) {
				// Until its summaries are settled the conversation is one the
				// next run reads again, however this one ends: they are
				// written only by a run that reads it.
				readKey, remembered.ContentKey = remembered.ContentKey, ""
			}
			session.Content, session.ContentReason = state, reason
			if state == domain.SegmentContentNotUploaded {
				result.ContentNotUploaded++
			}
		}
		sent := ""
		if auto != nil {
			sent = domain.Fingerprint(upload.Body)
		}
		// The memory of what was sent says nothing once another run sent the
		// session: the server may hold that run's report by now.
		known := auto != nil && sent != "" && remembered.Sent == sent && !newer
		if known && remembered.BodyHash == "" && usage.wants(records[index]) {
			// The usage is pinned to the server's hash of the report, which an
			// earlier cxt did not keep: the report is sent again, unchanged,
			// and the server names it.
			known = false
		}
		var receipt domain.AnchoredSessionReceipt
		if !known {
			// The report is about to be sent.
			if paused() || heldAgain() {
				continue
			}
			if rebuilt, err := consider(); err != nil {
				return result, stopped(err)
			} else if rebuilt {
				index--
				continue
			}
			removal, gone, removalErr := removalOf(key)
			if removalErr != nil {
				return result, stopped(removalErr)
			}
			if gone {
				if session.Content == domain.SegmentContentNotUploaded {
					result.ContentNotUploaded--
				}
				notSent(session, key, removal)
				continue
			}
			lack, guardErr := guard()
			if guardErr != nil {
				return result, stopped(guardErr)
			}
			if lack.lacking.Records > 0 {
				if !replacing {
					notReplaced(session, lack)
					continue
				}
				// The person named the session and asked for it: the report
				// is replaced, and what that drops is said.
				lacking := lack.lacking
				session.Lacking = &lacking
			}
			s.sending(held, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
			receipt, err = s.remote.PutAnchoredSession(ctx, string(repo.ID), upload)
			remembered.Sent, remembered.BodyHash = "", ""
			if err == nil && (receipt.WithoutSpawnCall || receipt.WithoutOrigin) {
				// The server took the report only without the spawning
				// call's identifier, or without where it was worked. What it
				// holds is what was sent and is remembered, so a later run
				// offers them again.
				upload.Body = receipt.Sent(upload.Body)
				if sent != "" {
					sent = domain.Fingerprint(upload.Body)
				}
			}
			switch {
			case err == nil && receipt.WithoutOrigin:
				withoutOrigin = true
				if auto != nil {
					auto.state.OriginRefusedAt = s.timeNow().UTC().Format(time.RFC3339Nano)
				}
			case err == nil && upload.Body.NamesOrigin() && auto != nil:
				auto.state.OriginRefusedAt = ""
			}
		}
		switch {
		case known:
			// The server already stored exactly this report.
			session.State = domain.SegmentPushUnchanged
			result.Unchanged++
			skipped[key] = true
		case err == nil && receipt.Changed:
			session.State, session.Revision = domain.SegmentPushStored, receipt.Revision
			result.Stored++
			remembered.Sent, remembered.BodyHash = sent, receipt.BodyHash
		case err == nil:
			session.State, session.Revision = domain.SegmentPushUnchanged, receipt.Revision
			result.Unchanged++
			remembered.Sent, remembered.BodyHash = sent, receipt.BodyHash
		case serverCode(err) == "conversation_kept":
			// This run could not upload the conversation, and the server
			// keeps the earlier report with its conversation rather than
			// take one without it. The next run reads the conversation again
			// and sends both.
			session.State = domain.SegmentPushKept
			session.Reason = "the server keeps the earlier report of this session and its conversation, because this run could not upload the conversation; the next run tries again"
			result.Kept++
			if session.Content == domain.SegmentContentNotUploaded {
				result.ContentNotUploaded--
			}
			if session.ContentReason == "" {
				session.ContentReason = "this run found no conversation in the session's records"
			}
			// Whatever this run made of the records, the next one reads
			// them again.
			remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = "", nil, nil, nil
		case refusesHeldWork(err, upload.Body):
			// A server from before the rule refuses the whole report. It is
			// not refused for good: runs build reports without the rule for
			// a while (CollectorState.HeldWorkRefusedAt) and send it again.
			session.State, session.Reason = domain.SegmentPushRefused, "the server does not take a commit linked by the files the session wrote yet (holds-written-files); it needs a newer server"
			result.Refused++
			if auto != nil {
				session.Reason = "the server does not take a commit linked by the files the session wrote yet (holds-written-files); the next automatic runs send the report without such links"
				auto.state.HeldWorkRefusedAt = s.timeNow().UTC().Format(time.RFC3339Nano)
			}
			if session.Content == domain.SegmentContentNotUploaded {
				result.ContentNotUploaded--
			}
		case refusedSessionReport(err):
			session.State, session.Reason = domain.SegmentPushRefused, err.Error()
			result.Refused++
			refusedForGood[key] = serverCode(err) != "content_not_held"
			if refusedForGood[key] {
				refusal = refusalCode(err)
			}
			// The report did not go up, so it is no report on the server
			// without its conversation.
			if session.Content == domain.SegmentContentNotUploaded {
				result.ContentNotUploaded--
			}
			if serverCode(err) == "content_not_held" {
				// The report named a part sealed in an earlier run, which
				// this run did not upload again, and the server no longer
				// holds it. The next run reads the whole conversation and
				// uploads every part.
				remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = "", nil, nil, nil
				remembered.PartsEpoch, remembered.Parts = "", nil
			}
		default:
			// Not signed in, not a member, or the server cannot be reached:
			// the remaining sessions would fail the same way.
			if auto != nil {
				auto.state.Sessions[key] = remembered
			}
			return result, stopped(err)
		}
		// The report is on the server: its token usage goes with it, pinned
		// to the report the server holds.
		if (session.State == domain.SegmentPushStored || session.State == domain.SegmentPushUnchanged) && usage.wants(records[index]) {
			bodyHash := receipt.BodyHash
			if known {
				bodyHash = remembered.BodyHash
			}
			if err := s.sendUsage(ctx, string(repo.ID), upload, records[index].Usage, bodyHash, &remembered, auto != nil, usage, &session); err != nil {
				if auto != nil {
					auto.state.Sessions[key] = remembered
				}
				return result, err
			}
		}
		// The report is on the server: its summaries can be stored. They are
		// made from the conversation read in this run.
		if s.summaryRemote != nil && s.summarizer != nil && attached.whole != nil && session.State != domain.SegmentPushRefused {
			folder := folders[key]
			if folder == "" {
				folder = inputs.Git.Root
			}
			written, reason, again, err := s.pushSummaries(ctx, string(repo.ID), folder, upload, attached.whole, &remembered, auto != nil)
			session.Summaries, session.SummaryReason = written, reason
			result.Summaries += written
			if err != nil {
				if auto != nil {
					auto.state.Sessions[key] = remembered
				}
				return result, stopped(err)
			}
			if readKey != "" && !again {
				remembered.ContentKey = readKey
			}
		}
		if auto != nil {
			auto.state.Sessions[key] = remembered
		}
		if s.uploadRecords != nil && s.clock != nil {
			entry := domain.SessionUploadLogEntry{
				At: s.clock().UTC().Format(time.RFC3339Nano), Automatic: auto != nil,
				Report: session.State, Revision: session.Revision, ReportHash: domain.Fingerprint(upload.Body), ServerHash: receipt.BodyHash, Reason: session.Reason,
				Content: session.Content, ContentReason: session.ContentReason, Summaries: session.Summaries, SummaryReason: session.SummaryReason,
			}
			if refusal != "" {
				entry.Refusal, entry.Cxt = refusal, s.version
			}
			if session.Lacking != nil && (session.State == domain.SegmentPushStored || session.State == domain.SegmentPushUnchanged) {
				// What replacing the report dropped from the server.
				entry.Lacking = *session.Lacking
			}
			if session.State == domain.SegmentPushStored || session.State == domain.SegmentPushUnchanged {
				// What the report leaves out between the ends of its ranges,
				// so that a later run does not take it for records the report
				// holds.
				entry.LeftOut = domain.ReportLeavesOut(upload.Body, records[index].Read)
			}
			if content := upload.Body.Content; content != nil {
				entry.Doc, entry.Parts, entry.Events = content.Last(), len(content.Parts), content.Events
			}
			if result.LocalRecords == nil {
				result.LocalRecords = &domain.SegmentPushLocalRecords{}
			}
			if err := s.uploadRecords.KeepSessionUpload(context.WithoutCancel(ctx), cwd, upload, attached.built, entry); err != nil {
				if result.LocalRecords.NotKept == "" {
					result.LocalRecords.NotKept = err.Error()
				}
				// The copy is not whole. An automatic run builds only what
				// follows the sealed parts, so they are forgotten: the next
				// run that reads this conversation builds all of it, and
				// with it the copy.
				if auto != nil {
					forgotten := auto.state.Sessions[key]
					forgotten.Parts = nil
					auto.state.Sessions[key] = forgotten
				}
			} else {
				result.LocalRecords.Kept++
			}
		}
		result.Sessions = append(result.Sessions, session)
	}
	return result, nil
}

// ownerOutcome is what becomes, once a run is done, of the records that
// belong to one session, for the guard of another session whose files hold
// copies of them.
type ownerOutcome int

const (
	// ownerStored: the server stored the session's report in the run, or
	// holds it unchanged, and keeps the records with it.
	ownerStored ownerOutcome = iota
	// ownerSkipped: an automatic run took the session's report as the one
	// it last sent and sent nothing of it; the server may hold another by
	// now, and is asked when a copy of its records decides the comparison.
	ownerSkipped
	// ownerUnsent: the run is not for the session.
	ownerUnsent
	// ownerUnstored: the run sent the session and the server did not store
	// it, for a reason the next upload or the session's own fix puts right,
	// or the run has not come to it yet.
	ownerUnstored
	// ownerRefused: the server refused the session's report for a reason
	// another upload meets again.
	ownerRefused
	// ownerRemoved: the session was removed from the server.
	ownerRemoved
)

// removedRecords is what a run withholds of the sessions removed from the
// server, and what other sessions take back of it.
type removedRecords struct {
	// withheld names, by tool and record identifier, the removed session a
	// withheld record is withheld for (SegmentInputs.Withheld).
	withheld map[domain.ProviderKind]map[string]string
	// fromServer names, by CollectorSessionKey of a session, the withheld
	// records it took back from the report the server holds of it, as this
	// run read it. Whatever becomes of that session's upload in the run, a
	// report of it holds them on the server once the run is done: the one it
	// is stored with, which holds them as its own, or else the one the server
	// keeps.
	fromServer map[string]map[string]bool
}

// recordOwnerKey names a record among the sessions of one run.
type recordOwnerKey struct {
	provider domain.ProviderKind
	id       string
}

// recordGuard is what a run compares of one session with the report the
// server holds of it.
type recordGuard struct {
	// read lists the session's records, its own and the copies its files
	// hold, in the order of its files.
	read []domain.SessionRecordRead
	// kept says whether the record at a position of read is on the server
	// once the run is done; nil when every one of them is.
	kept func(position int) bool
	// owners names, by why, the sessions some of those copies belong to
	// whose report does not hold them on the server once the run is done.
	owners domain.CopyOwners
	// aside is what the reader set aside of the session's files.
	aside *domain.RecordedAside
	// fingerprint is the RecordsReadFingerprint of read and kept, in an
	// automatic run.
	fingerprint string
	// unconfirmed names the sessions whose copies kept counts as kept only
	// because an automatic run took their report as the one it last sent,
	// without asking the server (ownerSkipped). strict is kept without them.
	// confirm asks the server about one of them: when it no longer holds that
	// report, its copies are no longer kept, and confirm names it.
	unconfirmed []int
	strict      func(position int) bool
	confirm     func(owner int) (name string, ok bool)
}

// strictly is kept without the copies of sessions the run did not ask
// about (unconfirmed).
func (g recordGuard) strictly() func(position int) bool {
	if g.strict != nil {
		return g.strict
	}
	return g.kept
}

// storedLack is what the report the server holds of a session has that the
// records read now lack, and which report that is.
type storedLack struct {
	lacking  domain.RecordsLacking
	revision int64
	hash     domain.ContentHash
	// fingerprint names the records compared, in an automatic run.
	fingerprint string
	// newer says that another run of this computer logged the session after
	// this run read its records (WithSessionLocks): what the server's report
	// holds that this run lacks is most likely what that run read since.
	newer bool
}

// guardListingAfter is how many sessions a run compares with the server's
// report of each by reading that report, before it reads one listing of the
// caller's reports instead. A report is a few kilobytes; the listing names
// every session of the repository the caller may read, other members' too,
// and costs about as much as a hundred reports, so it pays off only for a
// run that compares many sessions, as a push of every session.
const guardListingAfter = 8

// serverReports is what one run knows of the reports the server holds of
// the caller's sessions: the reports it read, each read once, and, from the
// session after the first guardListingAfter it compares, one listing of the
// caller's reports with the server's hash of each instead of reading each.
type serverReports struct {
	remote   outbound.AnchoredStoredRemote
	repoID   string
	compared int
	read     bool
	hashes   map[domain.SessionUploadKey]domain.ContentHash
	// stale names the sessions another run sent after this run read the
	// records (forget): the listing says nothing of them.
	stale map[domain.SessionUploadKey]bool
	// bodies holds the reports read in the run; found is false for a
	// session the server holds no report of.
	bodies map[domain.SessionUploadKey]storedReport
}

// storedReport is one report the server answered in the run.
type storedReport struct {
	stored domain.AnchoredSessionStored
	found  bool
}

// answered gives a report the run has read already: ok is false when it
// has not.
func (r *serverReports) answered(key domain.SessionUploadKey) (stored domain.AnchoredSessionStored, found, ok bool) {
	report, ok := r.bodies[key]
	return report.stored, report.found, ok
}

// get reads the report the server holds of a session, once in a run. found
// is false when the server holds none (404); any other answer is an error,
// and is not kept.
func (r *serverReports) get(ctx context.Context, key domain.SessionUploadKey) (domain.AnchoredSessionStored, bool, error) {
	if stored, found, ok := r.answered(key); ok {
		return stored, found, nil
	}
	stored, err := r.remote.GetStoredAnchoredSession(ctx, r.repoID, key.Provider, key.SessionID)
	var status statusCodeError
	switch {
	case errors.As(err, &status) && status.StatusCode() == 404:
		stored = domain.AnchoredSessionStored{}
	case err != nil:
		return domain.AnchoredSessionStored{}, false, err
	}
	if r.bodies == nil {
		r.bodies = map[domain.SessionUploadKey]storedReport{}
	}
	r.bodies[key] = storedReport{stored: stored, found: err == nil}
	return stored, err == nil, nil
}

// forget drops what the run read of the report the server holds of a
// session: another run sent the session since (WithSessionLocks). The report
// is read again when it is next asked for.
func (r *serverReports) forget(key domain.SessionUploadKey) {
	delete(r.bodies, key)
	if r.stale == nil {
		r.stale = map[domain.SessionUploadKey]bool{}
	}
	r.stale[key] = true
}

// hash counts one more session compared and answers the server's hash of
// its report from the listing. ok is false while the run has no listing: it
// has compared too few sessions for one, or the listing could not be read,
// and each report is then read itself. listed is false when the listing
// names no report of the session: the server holds none.
func (r *serverReports) hash(ctx context.Context, key domain.SessionUploadKey) (hash domain.ContentHash, listed, ok bool) {
	r.compared++
	if !r.read && r.compared > guardListingAfter {
		r.read = true
		if sessions, err := r.remote.ListAnchoredSessions(ctx, r.repoID); err == nil {
			r.hashes = make(map[domain.SessionUploadKey]domain.ContentHash, len(sessions))
			for _, session := range sessions {
				if !session.Shared {
					r.hashes[domain.SessionUploadKey{Provider: session.Provider, SessionID: session.SessionID}] = session.BodyHash
				}
			}
		}
	}
	if r.hashes == nil || r.stale[key] {
		return "", false, false
	}
	hash, listed = r.hashes[key]
	return hash, listed, true
}

// withoutRemovedOwners builds the report again with the records of the
// sessions removed from the server withheld (SegmentInputs.Withheld): every
// record a removed session owns, and every record the last report this
// computer sent of it holds as far as it can be told, in its own files and
// in another session's, whoever started first; every record its files hold
// when that report is not known here. Such a record goes into no report and
// no conversation, so that removing a session never brings what it held back
// under another, as a fork's or a resumed session's file holds the earlier
// conversation. The one exception is a session whose report on the server
// holds the record already, as the history of the session a fork took over
// before the fork was removed: the record is then that session's
// (SegmentInputs.Reclaimed), so that its report keeps it on the server
// rather than dropping it.
//
// The removed sessions are asked for only when trigger names a session; it
// answers considered false when it names none, or when the list could not
// be read (err), and the report is then built as if no session were
// removed: the run asks again before it compares any session it may send.
// The report of each session that holds withheld records is read once
// (reports keeps it for the guard), for wanted sessions and, in an automatic
// run, for others; an automatic run does not read it when sentAs says the
// run that last sent the session left the server a report built with every
// withheld record it holds or with none of them. A report that names no
// conversation takes nothing. Within one that does, the ends of its ranges
// are records it holds, and a range whose two ends are read holds what lies
// between them when it counts as many records as StoredRecordsWithin counts
// there: when the report is the one this computer last sent and the server
// holds it, every record read but those its log line names as left out
// (SessionUploadRecord.LeftOutOf), and every record read otherwise. A record
// that log line names is never taken from it. A report that cannot be read
// takes nothing: the guard reads it again before the session is sent, and
// stops there, or holds the session back.
func (s *SegmentUploadService) withoutRemovedOwners(ctx context.Context, cwd string, inputs domain.SegmentInputs, report domain.SegmentReport, records []domain.SessionRecordRanges, wanted, trigger func(index int) bool,
	listRemoved func() (map[string]domain.AnchoredSessionRemoval, error), reports *serverReports, sentAs func(held domain.SessionRecordRanges) bool) (domain.SegmentReport, []domain.SessionRecordRanges, removedRecords, bool, error) {
	if s.storedRemote == nil {
		return report, records, removedRecords{}, true, nil
	}
	triggered := false
	for index := range records {
		if trigger(index) {
			triggered = true
			break
		}
	}
	if !triggered {
		return report, records, removedRecords{}, false, nil
	}
	removed, err := listRemoved()
	if err != nil {
		return report, records, removedRecords{}, false, err
	}
	if len(removed) == 0 {
		return report, records, removedRecords{}, true, nil
	}
	gone := func(session domain.SessionRecordRanges) bool {
		_, isGone := removed[domain.CollectorSessionKey(session.Provider, session.ID)]
		return isGone
	}
	// The owner of each record, as if no session were removed.
	owners := map[recordOwnerKey]int{}
	for owner, held := range records {
		for _, ids := range held.Ranges {
			for _, record := range ids {
				owners[recordOwnerKey{held.Provider, record}] = owner
			}
		}
	}
	withheld := map[domain.ProviderKind]map[string]string{}
	// counted names the records of a session that a report of it is built
	// from: its own, the copies of records whose owner was removed, and the
	// withheld records it may have taken back, but not the copies of a kept
	// session's records.
	counted := func(session domain.SessionRecordRanges) func(position int) bool {
		return func(position int) bool {
			record := session.Read[position]
			if !record.Copy {
				return true
			}
			if _, isWithheld := withheld[session.Provider][record.ID]; isWithheld {
				return true
			}
			owner, ok := owners[recordOwnerKey{session.Provider, record.ID}]
			return ok && gone(records[owner])
		}
	}
	withhold := func(provider domain.ProviderKind, id, session string) {
		if id == "" {
			return
		}
		if withheld[provider] == nil {
			withheld[provider] = map[string]string{}
		}
		if _, known := withheld[provider][id]; !known {
			withheld[provider][id] = session
		}
	}
	// The last report this computer sent of each removed session, as kept
	// under .cxt/sessions.
	keys := make([]string, 0, len(removed))
	for key := range removed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	copies := map[string]domain.SessionUploadRecord{}
	if s.uploadRecords != nil {
		for _, key := range keys {
			removal := removed[key]
			if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, domain.SessionUploadKey{Provider: removal.Provider, SessionID: removal.SessionID}, false); err == nil && kept.Report != nil {
				copies[key] = kept
			}
		}
	}
	// What a removed session's files hold: every record it owns, and the
	// records within the ranges of the report it last sent. Of the copies of
	// earlier sessions' records its files hold, that report names those it
	// held; the others stay their sessions', so that removing a session that
	// resumed or forked another takes nothing of the other's own. Only when
	// this computer does not know that report is every record of its files
	// withheld: no copy is kept here, or the copy is not the report the server
	// held when this computer last learned what it held, as when another
	// computer or clone sent the session since.
	for _, session := range records {
		if !gone(session) {
			continue
		}
		var within []bool
		if kept, has := copies[domain.CollectorSessionKey(session.Provider, session.ID)]; has && kept.LastKnownReport() {
			within = domain.StoredRangePositions(*kept.Report, session.Read)
		}
		for position, record := range session.Read {
			if within == nil || !record.Copy || within[position] {
				withhold(session.Provider, record.ID, session.ID)
			}
		}
	}
	// What the last report this computer sent of a removed session names in
	// another session's files, as after the removed session's file was begun
	// anew or deleted. The time of each record read places the records of a
	// copy of part of one of its ranges.
	times := map[recordOwnerKey]int64{}
	for _, recorded := range inputs.Sessions {
		for _, item := range recorded.Items {
			if item.ID != "" {
				times[recordOwnerKey{recorded.Provider, item.ID}] = item.AtMs
			}
		}
	}
	files := map[string]map[string]bool{}
	for _, session := range records {
		if gone(session) {
			key := domain.CollectorSessionKey(session.Provider, session.ID)
			files[key] = make(map[string]bool, len(session.Read))
			for _, record := range session.Read {
				files[key][record.ID] = true
			}
		}
	}
	for _, key := range keys {
		kept, has := copies[key]
		if !has {
			continue
		}
		removal := removed[key]
		// The times of the conversation that report named, read once a
		// session holds a record within one of its ranges that it names by
		// nothing else: a copy keeps the time of its record, and only a copy
		// has the time of one of that conversation's events.
		var events map[int64]bool
		asked := false
		copied := func(ms int64) bool {
			if !asked {
				asked = true
				events = s.conversationTimes(ctx, cwd, domain.SessionUploadKey{Provider: removal.Provider, SessionID: removal.SessionID})
			}
			return events == nil || events[ms]
		}
		for _, session := range records {
			if session.Provider != removal.Provider || gone(session) {
				continue
			}
			at := func(position int) (int64, bool) {
				ms, ok := times[recordOwnerKey{session.Provider, session.Read[position].ID}]
				return ms, ok
			}
			still := func(id string) bool { return files[key][id] }
			for id := range domain.StoredRecordsNamed(*kept.Report, session.Read, counted(session), at, still, copied) {
				withhold(session.Provider, id, removal.SessionID)
			}
		}
	}
	// What each session that is not removed holds of the withheld records,
	// by its key: of the sessions the run reads again, and, in an automatic
	// run, of every session, since one it does not read again is sent again
	// when its report changes.
	held := map[string][]string{}
	sessions := map[string]int{}
	holds := false
	for index, session := range records {
		if gone(session) {
			continue
		}
		key := domain.CollectorSessionKey(session.Provider, session.ID)
		for _, record := range session.Read {
			if _, isWithheld := withheld[session.Provider][record.ID]; !isWithheld {
				continue
			}
			holds = true
			if wanted(index) || sentAs != nil {
				held[key] = append(held[key], record.ID)
				sessions[key] = index
			}
		}
	}
	if !holds {
		// No session that may be sent holds any of them: the reports are
		// as they were.
		return report, records, removedRecords{withheld: withheld}, true, nil
	}
	build := func(take map[string][]string) (domain.SegmentReport, []domain.SessionRecordRanges) {
		inputs.Withheld = withheld
		inputs.Reclaimed = make(map[string]map[string]bool, len(take))
		for key, ids := range take {
			inputs.Reclaimed[key] = make(map[string]bool, len(ids))
			for _, id := range ids {
				inputs.Reclaimed[key][id] = true
			}
		}
		return domain.BuildSegmentReportWithRecords(inputs)
	}
	take := map[string][]string{}
	if sentAs != nil && len(held) > 0 {
		_, whole := build(held)
		_, none := build(nil)
		for index, session := range whole {
			key := domain.CollectorSessionKey(session.Provider, session.ID)
			ids, holder := held[key]
			if !holder {
				continue
			}
			switch {
			case sentAs(session):
				// What it owns so, and nothing that went to another that
				// holds it too.
				owned := map[string]bool{}
				for _, ranges := range session.Ranges {
					for _, id := range ranges {
						owned[id] = true
					}
				}
				take[key] = []string{}
				for _, id := range ids {
					if owned[id] {
						take[key] = append(take[key], id)
					}
				}
			case sentAs(none[index]):
				// The report sent last held none of them.
				take[key] = []string{}
			}
		}
	}
	holders := make([]string, 0, len(held))
	for key := range held {
		holders = append(holders, key)
	}
	sort.Strings(holders)
	fromServer := map[string]map[string]bool{}
	for _, key := range holders {
		if _, settled := take[key]; settled {
			continue
		}
		session := records[sessions[key]]
		sessionKey := domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID}
		stored, found, err := reports.get(ctx, sessionKey)
		if err != nil || !found || !stored.Body.NamesConversation() {
			// A report without its conversation holds none of the records
			// its ranges name on the server: what it names is not taken.
			continue
		}
		// Of a report this computer built, which the server still holds,
		// its log line names what it left out between the ends of its
		// ranges: every other record read between them was one of its own,
		// and a range whose count those fit holds them. Of any other report,
		// only a range whose count every record read between its ends fits
		// is taken as held, since nothing tells which of them it counted.
		var fit func(position int) bool
		leftOut := map[string]bool{}
		if s.uploadRecords != nil {
			if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, sessionKey, false); err == nil {
				if ids, built := kept.LeftOutOf(stored.BodyHash); built {
					for _, id := range ids {
						leftOut[id] = true
					}
					read := session.Read
					fit = func(position int) bool { return !leftOut[read[position].ID] }
				}
			}
		}
		within := domain.StoredRecordsNamed(stored.Body, session.Read, fit, nil, nil, nil)
		for _, id := range held[key] {
			if within[id] && !leftOut[id] {
				take[key] = append(take[key], id)
				if fromServer[key] == nil {
					fromServer[key] = map[string]bool{}
				}
				fromServer[key][id] = true
			}
		}
	}
	report, records = build(take)
	return report, records, removedRecords{withheld: withheld, fromServer: fromServer}, true, nil
}

// conversationTimes gives the time of every event of the conversation kept
// under .cxt/sessions with the last report of a session sent from this
// computer, to the millisecond; nil when no conversation is kept with it, or
// its events give no time.
func (s *SegmentUploadService) conversationTimes(ctx context.Context, cwd string, key domain.SessionUploadKey) map[int64]bool {
	record, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, key, true)
	if err != nil || !record.ConversationKept {
		return nil
	}
	times := map[int64]bool{}
	for _, part := range record.Parts {
		for _, event := range part.Document.Events {
			if at, err := time.Parse(time.RFC3339Nano, event.Ts); err == nil {
				times[at.UnixMilli()] = true
			}
		}
	}
	if len(times) == 0 {
		return nil
	}
	return times
}

// lackOnServer compares the report the server holds of a session with the
// records this run read of it. It answers nothing lacking when the guard is
// not set up, when the server holds no report of the session, or when every
// record of that report is still read here and kept on the server.
//
// The server's own report is read and decides, but for three cases that
// settle it without reading it:
//
//   - An automatic run whose records read are those the run that last held
//     the session back read (heldBack) holds it back again as that run's
//     log line says. Nothing is sent, so nothing can be lost by it.
//   - Once the run has a listing of the caller's reports (see
//     serverReports), a session it does not name has no report there.
//   - With that listing, the copy under .cxt/sessions settles it when the
//     log says it is the report the server last took from here, the copy
//     lacks nothing of what the run read, and the listing gives it the hash
//     the server answered for that report then: the server holds the copy.
//
// The report is read in every other case: when there is no such copy (a
// fresh clone, a deleted .cxt, a copy that could not be written), when the
// server holds another report by now (uploaded from another computer or
// clone, or changed on the server), and when the copy itself names records
// this run lacks, since the server may hold none by now, as after a removal
// that was taken back. A server that answers anything but the report or
// 404, or cannot be reached, is an error: the run stops before anything more
// is sent, and the next run compares again.
func (s *SegmentUploadService) lackOnServer(ctx context.Context, cwd, repoID string, upload domain.AnchoredSessionUpload, held recordGuard, heldBack string, reports *serverReports) (storedLack, error) {
	if s.storedRemote == nil {
		return storedLack{}, nil
	}
	key := domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}
	if lack, again := s.heldBackAgain(ctx, cwd, upload, held, heldBack); again {
		return lack, nil
	}
	var record *domain.SessionUploadRecord
	if s.uploadRecords != nil {
		if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, key, false); err == nil {
			record = &kept
		}
	}
	// read is held.read, but for the withheld records the report this
	// computer last sent leaves out, while the server holds that report.
	read := func(hash domain.ContentHash) []domain.SessionRecordRead {
		if record != nil {
			if ids, built := record.LeftOutOf(hash); built {
				return domain.LeftOut(held.read, ids)
			}
		}
		return held.read
	}
	stored, found, answered := reports.answered(key)
	if !answered {
		hash, listed, ok := reports.hash(ctx, key)
		if ok && !listed {
			// The listing names no report of the session: nothing is replaced.
			return storedLack{}, nil
		}
		if ok && record != nil {
			if taken, isCopy := record.TakenCopy(); isCopy && taken != "" && taken == hash && domain.StoredRecordsLacking(*record.Report, read(hash), held.strictly()).Records == 0 {
				return storedLack{}, nil
			}
		}
		var err error
		stored, found, err = reports.get(ctx, key)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return storedLack{}, ctxErr
		}
		if err != nil {
			return storedLack{}, fmt.Errorf("the report the server holds of %s %s could not be read to compare it with this computer's records: %w", upload.Provider, upload.SessionID, err)
		}
	}
	if !found {
		// The server holds no report of the session: nothing is replaced.
		return storedLack{}, nil
	}
	held.read = read(stored.BodyHash)
	lacking := domain.StoredRecordsLacking(stored.Body, held.read, held.kept)
	if len(held.unconfirmed) > 0 && domain.StoredRecordsLacking(stored.Body, held.read, held.strict).Records > lacking.Records {
		// Copies of a session the run did not ask about decide it: the
		// server is asked whether it still holds that session's report, and
		// the copies of one it does not hold are not kept.
		withdrawn := false
		for _, owner := range held.unconfirmed {
			if name, ok := held.confirm(owner); !ok {
				held.owners.Unstored = append(held.owners.Unstored, name)
				withdrawn = true
			}
		}
		if withdrawn {
			lacking = domain.StoredRecordsLacking(stored.Body, held.read, held.kept)
			if held.fingerprint != "" {
				held.fingerprint = domain.RecordsReadFingerprint(held.read, held.kept)
			}
		}
	}
	lacking = domain.ExplainRecordsLacking(stored.Body, lacking, held.read, held.owners, held.aside)
	return storedLack{lacking: lacking, revision: stored.Revision, hash: stored.BodyHash, fingerprint: held.fingerprint}, nil
}

// heldBackAgain holds a session back again without reading the server's
// report, in an automatic run that reads the very records the run that last
// held the session back read (heldBack): it answers what that run's log line
// says. Nothing such a run could send is new, so nothing is lost by it.
func (s *SegmentUploadService) heldBackAgain(ctx context.Context, cwd string, upload domain.AnchoredSessionUpload, held recordGuard, heldBack string) (storedLack, bool) {
	if heldBack == "" || heldBack != held.fingerprint || s.uploadRecords == nil {
		return storedLack{}, false
	}
	record, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}, false)
	if err != nil {
		return storedLack{}, false
	}
	entry, ok := domain.LastHeldBack(record.Log)
	if !ok || entry.Lacking.Records == 0 {
		return storedLack{}, false
	}
	return storedLack{lacking: entry.Lacking, revision: entry.Revision, hash: entry.ServerHash, fingerprint: held.fingerprint}, true
}

// attachedContent is what one run built of a session's conversation.
type attachedContent struct {
	state  domain.SegmentContentState
	reason string
	// first and count place the report's ranges in the conversation.
	first, count []int
	// built holds the documents this run built and sent: the parts that
	// follow the sealed ones it went on from.
	built []domain.SessionPartDocument
	// sealed is what the next run goes on from.
	sealed []domain.SessionPartState
	// whole reads the conversation from its start, for what is made from all
	// of it. It is nil when no conversation is stored.
	whole func() (domain.CIRDocument, error)
}

// attachContent uploads the conversation of one session's own records and
// names it in body. The conversation is kept in parts: the sealed parts an
// earlier run remembered, as far as they still hold the same records, are
// neither read nor sent again, and what follows them is. A session whose
// content cannot be read back or is refused keeps its report without content
// and a reason; an error is returned only for what would stop every session.
func (s *SegmentUploadService) attachContent(ctx context.Context, repoID, repoRoot string, records domain.SessionRecordRanges, body *domain.AnchoredSessionBody, remembered []domain.SessionPartState) (attachedContent, error) {
	notUploaded := func(reason string) (attachedContent, error) {
		return attachedContent{state: domain.SegmentContentNotUploaded, reason: reason}, nil
	}
	if body.Records == 0 {
		return attachedContent{state: domain.SegmentContentNone}, nil
	}
	source := s.content[records.Provider]
	if source == nil {
		return notUploaded("the conversation of this tool's records is not read yet")
	}
	var ids []string
	for _, held := range records.Ranges {
		ids = append(ids, held...)
	}
	sealed := remembered[:domain.KeptSessionParts(remembered, ids)]
	from, at, chain := domain.SessionPartResume{}, 0, ""
	var parts []domain.AnchoredContentPart
	var counts []int
	for _, part := range sealed {
		from, at, chain = part.Resume, at+part.Records(), part.Chain
		counts = append(counts, part.Counts...)
		if part.Part.Events > 0 {
			parts = append(parts, part.Part)
		}
	}
	read, err := source.ReadSessionParts(ctx, repoRoot, records, ids[at:], from)
	if err == nil && read.Again {
		// The parts sealed before hold a string that is masked now.
		sealed, from, at, chain, parts, counts = nil, domain.SessionPartResume{}, 0, "", nil, nil
		read, err = source.ReadSessionParts(ctx, repoRoot, records, ids, from)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return attachedContent{}, ctxErr
	}
	if err != nil {
		return notUploaded(err.Error())
	}
	if len(read.Missing) > 0 {
		return notUploaded(fmt.Sprintf("%d records changed while they were read; the next run uploads the conversation", len(read.Missing)))
	}
	// Every range of the report is placed before anything is sent: what was
	// read holds a count for exactly the records it was asked for, or nothing
	// of it is used.
	for _, part := range read.Parts {
		counts = append(counts, part.Counts...)
	}
	first, count, placed := domain.SessionRangeEvents(records.Ranges, counts)
	if !placed {
		return notUploaded("the conversation was read in other ranges than the report has")
	}
	out := attachedContent{sealed: append([]domain.SessionPartState(nil), sealed...)}
	if held := len(out.sealed); held > 0 {
		// The parts sealed before were looked through for these too.
		out.sealed[held-1].Resume.Suspected = read.Suspected
	}
	events := from.Events
	documents := newPartDocuments(ctx, s.contentRemote, repoID, read.Parts)
	defer documents.stop()
	for index, part := range read.Parts {
		// A part whose records gave no event is no document; its records
		// still have their place among the others.
		named := domain.AnchoredContentPart{}
		if len(part.Events) > 0 {
			doc := part.Document()
			ref, err := documents.put(index)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return attachedContent{}, ctxErr
			}
			switch {
			case err == nil:
			case refusedSessionReport(err), errors.Is(err, domain.ErrInvalidCIR), errors.Is(err, domain.ErrConversationManifest), errors.Is(err, domain.ErrSessionContentNotAccepted):
				// This one document was refused or cannot be built; others can be.
				return notUploaded(err.Error())
			default:
				return attachedContent{}, err
			}
			named = domain.AnchoredContentPart{Doc: ref.Hash, Identity: ref.Identity, Events: len(part.Events)}
			parts = append(parts, named)
			out.built = append(out.built, domain.SessionPartDocument{Doc: ref.Hash, Document: doc})
		}
		chain = domain.SessionRecordChain(chain, ids[at:at+part.Records()])
		at, events = at+part.Records(), events+len(part.Events)
		if part.Sealed {
			out.sealed = append(out.sealed, domain.SessionPartState{Chain: chain, Counts: part.Counts, Part: named,
				Resume: domain.SessionPartResume{Envelope: part.Envelope, Events: events, Token: part.Token, Suspected: read.Suspected}})
		}
	}
	if len(parts) == 0 {
		return attachedContent{state: domain.SegmentContentNone}, nil
	}
	if !body.AttachContent(parts, first, count) {
		return notUploaded("the conversation was read in other ranges than the report has")
	}
	out.state, out.first, out.count = domain.SegmentContentStored, first, count
	out.whole = func() (domain.CIRDocument, error) {
		if len(sealed) == 0 {
			// This run read the conversation from its start.
			return domain.SessionPartsConversation(read.Parts), nil
		}
		all, err := source.ReadSessionParts(ctx, repoRoot, records, ids, domain.SessionPartResume{})
		if err != nil {
			return domain.CIRDocument{}, err
		}
		if len(all.Missing) > 0 {
			return domain.CIRDocument{}, fmt.Errorf("%d records changed while they were read", len(all.Missing))
		}
		return domain.SessionPartsConversation(all.Parts), nil
	}
	return out, nil
}

// pushSummaries writes down, at each commit the session made, what the
// segment that ends at it did, and stores the summaries. An automatic run
// leaves out the commits it already summarized; a run a person asked for
// writes every one again. A summary that could not be made or stored is said
// in reason. again says that the next automatic run is to read the
// conversation and try once more; one the server does not take is tried again
// only when the session goes on, or when a person asks. An error is returned
// only when the run was cancelled.
func (s *SegmentUploadService) pushSummaries(ctx context.Context, repoID, folder string, upload domain.AnchoredSessionUpload, whole func() (domain.CIRDocument, error), remembered *domain.CollectorSessionState, automatic bool) (written int, reason string, again bool, err error) {
	points := domain.AnchoredSummaryPoints(upload.Body)
	done := map[string]struct{}{}
	if automatic {
		for _, commit := range remembered.Summarized {
			done[commit] = struct{}{}
		}
	}
	var wanted []domain.AnchoredSummaryPoint
	var spans []domain.EventSpan
	for _, point := range points {
		for _, commit := range point.Commits {
			if _, ok := done[commit]; !ok {
				wanted, spans = append(wanted, point), append(spans, point.EventSpan)
				break
			}
		}
	}
	if len(wanted) > 0 {
		// The conversation is read from its start only now, when a summary
		// is to be written: a run that goes on from sealed parts holds only
		// what follows them.
		conversation, err := whole()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return written, reason, true, ctxErr
		}
		var digests []domain.MemoryDigest
		if err == nil {
			digests, err = s.summarizer.Summarize(ctx, folder, upload.Provider, upload.SessionID, conversation, spans)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return written, reason, true, ctxErr
		}
		switch {
		case err != nil:
			reason, again = err.Error(), true
		case len(digests) != len(wanted):
			reason, again = "the summaries do not match the commits they were asked for", true
		default:
			for index, point := range wanted {
				body, said := domain.AnchoredSummaryOf(digests[index])
				for _, commit := range point.Commits {
					if _, ok := done[commit]; ok {
						continue
					}
					if said {
						err := s.summaryRemote.PutAnchoredSummary(ctx, repoID, upload.Provider, upload.SessionID, commit, body)
						if ctxErr := ctx.Err(); ctxErr != nil {
							return written, reason, true, ctxErr
						}
						if err != nil {
							reason, again = err.Error(), again || !summaryNotTaken(err)
							continue
						}
						written++
					}
					// A conversation that gives nothing to write down is not asked again.
					done[commit] = struct{}{}
				}
			}
		}
	}
	remembered.Summarized = domain.AnchoredSummaryRemembered(points, done)
	return written, reason, again, nil
}

// summaryNotTaken reports whether the server would not take the summary again
// either: it has no such route, or refuses this one.
func summaryNotTaken(err error) bool {
	var status statusCodeError
	if !errors.As(err, &status) {
		return errors.Is(err, domain.ErrInvalidRef)
	}
	switch code := status.StatusCode(); code {
	case 401, 408, 425, 429:
		return false
	default:
		return code >= 400 && code < 500 || code == 501
	}
}

// ResendSession sends again what was last sent for a session, from the copy
// kept in the repository's .cxt folder: the conversation document and the
// report, and the summaries written anew from that conversation. It is for a
// session whose records the tool no longer holds; nothing is read from the
// tool, and nothing is computed anew but the summaries.
//
// A document an earlier cxt sent in the manifest-root format is sent in the
// format the server reads, as every upload sends it now, when the copy is
// exactly the root document its report names; the report then names the
// document that upload returns, as the server's conversion of the root
// document did, and the copy and the log are kept as an upload keeps them.
//
// The copy is for a server that lost the session. With the record guard set
// up, the report the server holds of the session is read first, and a copy
// is not sent over a report that holds records the copy does not have, as
// one uploaded from another computer or clone since: the session is then
// protected, and nothing is sent.
func (s *SegmentUploadService) ResendSession(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return s.resend(ctx, cwd, key, false)
}

// ResendSessionDroppingMissing sends the copy again as ResendSession does,
// even over a report on the server that holds records the copy does not
// have. Those records are then no longer on the server; the result and the
// session's log say how many, and from when to when.
func (s *SegmentUploadService) ResendSessionDroppingMissing(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return s.resend(ctx, cwd, key, true)
}

func (s *SegmentUploadService) resend(ctx context.Context, cwd string, key domain.SessionUploadKey, dropMissing bool) (domain.SegmentPushResult, error) {
	result := domain.SegmentPushResult{Version: 1, Sessions: []domain.SegmentPushSession{}, Unread: []domain.UnreadSessionRecord{}}
	if s.remote == nil || s.repo == nil || s.uploadRecords == nil || s.clock == nil {
		return result, fmt.Errorf("session report upload unavailable")
	}
	name := string(key.Provider) + " " + key.SessionID
	// The copy is read, compared with the server's report and sent while no
	// other run of this computer is on the session (WithSessionLocks).
	held, err := s.lockSession(ctx, s.openLocks(ctx, cwd), key, true)
	if err != nil {
		return result, err
	}
	defer held.unlock()
	if held.waited {
		session := domain.SegmentPushSession{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushKept, Reason: lockWaitReason()}
		result.Kept, result.Busy, result.Sessions = 1, 1, append(result.Sessions, session)
		return result, nil
	}
	record, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, key, true)
	if err != nil {
		return result, fmt.Errorf("no copy of %s is kept under .cxt/sessions: %w", name, err)
	}
	if record.Report == nil {
		return result, fmt.Errorf("no copy of the report of %s is kept under .cxt/sessions", name)
	}
	repo, err := s.repo(ctx, cwd)
	if err != nil {
		return result, err
	}
	upload := domain.AnchoredSessionUpload{Provider: key.Provider, SessionID: key.SessionID, Body: *record.Report}
	// A copy an earlier cxt kept has the subjects as Git has them, and a value
	// may have been listed since: they are masked as in every upload.
	remasked := false
	if s.subjects != nil {
		mask, err := s.subjects(ctx, cwd)
		if err != nil {
			return result, err
		}
		upload.Body, remasked = upload.Body.WithSubjects(mask)
	}
	session := domain.SegmentPushSession{Provider: key.Provider, ID: key.SessionID}
	var removals []domain.AnchoredSessionRemoval
	if s.removalRemote != nil {
		removals, err = s.removalRemote.ListRemovedAnchoredSessions(ctx, string(repo.ID))
		if err != nil {
			return result, err
		}
		for _, removal := range removals {
			if removal.Provider == key.Provider && removal.SessionID == key.SessionID {
				session.State, session.Reason = domain.SegmentPushRemoved, removedSessionReason(removal)
				result.Removed, result.Sessions = 1, append(result.Sessions, session)
				return result, nil
			}
		}
	}
	// The report the server holds is compared with the copy before anything
	// is sent. A server that holds none lost the session, which is what the
	// copy is for.
	holds := false
	if s.storedRemote != nil {
		stored, err := s.storedRemote.GetStoredAnchoredSession(ctx, string(repo.ID), key.Provider, key.SessionID)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result, ctxErr
		}
		var status statusCodeError
		switch {
		case errors.As(err, &status) && status.StatusCode() == 404:
		case err != nil:
			return result, fmt.Errorf("the report the server holds of %s could not be read to compare it with the copy: %w", name, err)
		default:
			taken, isCopy := record.TakenCopy()
			holds = isCopy && taken != "" && taken == stored.BodyHash
			lacking := domain.StoredRecordsLacking(stored.Body, domain.AnchoredSessionRecordsNamed(*record.Report), nil)
			if lacking.Records > 0 && !dropMissing {
				session.State, session.Revision, session.Lacking = domain.SegmentPushProtected, stored.Revision, &lacking
				session.Reason = domain.ResendLackingReason(key, stored.Revision, lacking)
				result.Protected, result.Sessions = 1, append(result.Sessions, session)
				_ = s.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), cwd, key, domain.SessionUploadLogEntry{At: s.clock().UTC().Format(time.RFC3339Nano),
					Action: "not sent again from the copy", Revision: stored.Revision, ServerHash: stored.BodyHash, Reason: session.Reason, Lacking: lacking})
				return result, nil
			}
			if lacking.Records > 0 {
				// The person asked for it: the copy replaces the report, and
				// what that drops is said.
				session.Lacking = &lacking
			}
		}
	}
	// A copy never puts back on the server what only a session removed from
	// it held: a copy that holds records of another removed session, as this
	// computer knows them, is not sent, unless the server holds this very
	// copy already.
	if !holds {
		if names := s.copyHoldsRemoved(ctx, cwd, key, record, removals); len(names) > 0 {
			session.State, session.Reason = domain.SegmentPushProtected, domain.ResendRemovedReason(names)
			result.Protected, result.Sessions = 1, append(result.Sessions, session)
			_ = s.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), cwd, key, domain.SessionUploadLogEntry{At: s.clock().UTC().Format(time.RFC3339Nano),
				Action: "not sent again from the copy", Reason: session.Reason})
			return result, nil
		}
	}
	// The conversation first, as in every upload: the report may only name
	// documents the repository holds. Each document of the copy is sent, and
	// each must be the one the report names in its place.
	var built []domain.SessionPartDocument
	repointed := false
	if content := upload.Body.Content; content != nil {
		if len(record.Parts) != len(content.Parts) || len(record.Parts) == 0 || s.contentRemote == nil {
			return result, fmt.Errorf("the report of %s names a conversation, and no copy of it is kept under .cxt/sessions", name)
		}
		notNamed := fmt.Errorf("the copy of the conversation of %s is not the document its report names; nothing was sent of the report", name)
		parts := append([]domain.AnchoredContentPart(nil), content.Parts...)
		for index, part := range record.Parts {
			named := content.Parts[index]
			// A root document is checked before anything is sent: the copy
			// is the document the report names only when its manifest hash
			// is exactly that name.
			if named.Identity == domain.DocumentIdentityRootV1 && !isRootDocument(part.Document, named.Doc) {
				return result, notNamed
			}
			ref, err := s.contentRemote.PutSessionContent(ctx, string(repo.ID), part.Document)
			if err != nil {
				return result, fmt.Errorf("the copy of the conversation of %s was not taken: %w", name, err)
			}
			switch {
			case ref.Hash == named.Doc:
			case named.Identity == domain.DocumentIdentityRootV1 && ref.Identity == domain.DocumentIdentityLegacy:
				parts[index], repointed = domain.AnchoredContentPart{Doc: ref.Hash, Identity: ref.Identity, Events: named.Events}, true
			default:
				return result, notNamed
			}
			built = append(built, domain.SessionPartDocument{Doc: parts[index].Doc, Document: part.Document})
		}
		if repointed {
			resent := *content
			resent.Parts = parts
			upload.Body.Content = &resent
		}
		session.Content = domain.SegmentContentStored
	}
	s.sending(held, key)
	receipt, err := s.remote.PutAnchoredSession(ctx, string(repo.ID), upload)
	if err == nil && (receipt.WithoutSpawnCall || receipt.WithoutOrigin) {
		upload.Body = receipt.Sent(upload.Body)
	}
	switch {
	case err == nil && receipt.Changed:
		session.State, session.Revision, result.Stored = domain.SegmentPushStored, receipt.Revision, 1
	case err == nil:
		session.State, session.Revision, result.Unchanged = domain.SegmentPushUnchanged, receipt.Revision, 1
	case serverCode(err) == "conversation_kept":
		// The copy has no conversation, and the server holds a report of
		// this session with one: it keeps that one, and nothing needs to be
		// sent again.
		session.State, session.Reason, result.Kept = domain.SegmentPushKept, "the server holds a report of this session with its conversation and keeps it; the copy, which has none, was not taken", 1
	case refusedSessionReport(err):
		session.State, session.Reason, result.Refused = domain.SegmentPushRefused, err.Error(), 1
	default:
		return result, err
	}
	// A run cancelled while the summaries are written stops after the report
	// was taken: what the server holds is still kept and logged below, and
	// the error is returned after that.
	var stoppedErr error
	if s.summaryRemote != nil && s.summarizer != nil && len(record.Parts) > 0 && session.State != domain.SegmentPushRefused && session.State != domain.SegmentPushKept {
		remembered := domain.CollectorSessionState{}
		whole := func() (domain.CIRDocument, error) { return domain.SessionDocumentsConversation(record.Parts), nil }
		written, reason, _, err := s.pushSummaries(ctx, string(repo.ID), cwd, upload, whole, &remembered, false)
		session.Summaries, session.SummaryReason, result.Summaries = written, reason, written
		stoppedErr = err
	}
	entry := domain.SessionUploadLogEntry{At: s.clock().UTC().Format(time.RFC3339Nano), Report: session.State, Revision: session.Revision,
		ReportHash: domain.Fingerprint(upload.Body), ServerHash: receipt.BodyHash, Reason: session.Reason, Content: session.Content,
		Summaries: session.Summaries, SummaryReason: session.SummaryReason, Action: "sent again from the copy"}
	if session.Lacking != nil && (session.State == domain.SegmentPushStored || session.State == domain.SegmentPushUnchanged) {
		// What replacing the report dropped from the server.
		entry.Lacking = *session.Lacking
		if entry.Reason == "" {
			entry.Reason = fmt.Sprintf("replaced as asked, dropping %s, %s, that the copy did not have from the server", domain.RecordCount(session.Lacking.Records), session.Lacking.Span())
		}
	}
	if content := upload.Body.Content; content != nil {
		entry.Doc, entry.Parts, entry.Events = content.Last(), len(content.Parts), content.Events
	}
	if repointed || remasked {
		// The report now names other documents than the copy, or masked
		// subjects: the copy
		// becomes the report sent and the documents it names, as after an
		// upload, the documents before the report that names them. A report
		// the server did not take leaves the copy as it was. A copy that
		// cannot be written stays the one kept before, which is sent again
		// the same way, and the log says what the server holds.
		result.LocalRecords = &domain.SegmentPushLocalRecords{}
		if err := s.uploadRecords.KeepSessionUpload(context.WithoutCancel(ctx), cwd, upload, built, entry); err != nil {
			result.LocalRecords.NotKept = err.Error()
		} else {
			result.LocalRecords.Kept = 1
		}
	} else {
		_ = s.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), cwd, key, entry)
	}
	result.Sessions = append(result.Sessions, session)
	return result, stoppedErr
}

// isRootDocument reports whether doc is the manifest-root document named
// root: whether the manifest an earlier cxt built of it hashes to root.
func isRootDocument(doc domain.CIRDocument, root domain.ContentHash) bool {
	manifest, _, err := domain.ConversationManifestForCIR(doc)
	if err != nil {
		return false
	}
	hash, err := domain.ConversationManifestHash(manifest)
	return err == nil && hash == root
}

// removedSessionReason says why a removed session is not sent and what
// brings it back.
func removedSessionReason(removal domain.AnchoredSessionRemoval) string {
	who := "you removed it from the server"
	if !removal.ByYou {
		who = "someone who manages the repository removed it from the server"
	}
	when := ""
	if removal.RemovedAt != "" {
		when = " on " + removal.RemovedAt
	}
	return fmt.Sprintf("%s%s; cxt segments allow %s %s lets it be uploaded again", who, when, removal.Provider, removal.SessionID)
}

// copyHoldsRemoved names the sessions removed from the server, other than the
// one of the copy, that held records the copy of a session holds, as far as
// this computer knows them: the records the last report it sent of such a
// session names, by the ends of its ranges and the times of its
// conversation's events, or, when no such report is known here, the records
// of its files. A copy of a record keeps its time, so the time of an event
// of both conversations is a record of both.
func (s *SegmentUploadService) copyHoldsRemoved(ctx context.Context, cwd string, key domain.SessionUploadKey, sent domain.SessionUploadRecord, removals []domain.AnchoredSessionRemoval) []string {
	ends := map[string]bool{}
	for _, record := range domain.AnchoredSessionRecordsNamed(*sent.Report) {
		if record.ID != "" && !strings.HasPrefix(record.ID, "\x00") {
			ends[record.ID] = true
		}
	}
	times := map[int64]bool{}
	for _, part := range sent.Parts {
		for _, event := range part.Document.Events {
			if at, err := time.Parse(time.RFC3339Nano, event.Ts); err == nil {
				times[at.UnixMilli()] = true
			}
		}
	}
	var files *domain.SegmentInputs
	var names []string
	for _, removal := range removals {
		if removal.Provider != key.Provider || removal.SessionID == key.SessionID {
			continue
		}
		other := domain.SessionUploadKey{Provider: removal.Provider, SessionID: removal.SessionID}
		shared, known := false, false
		if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, other, false); err == nil && kept.Report != nil {
			_, known = kept.TakenCopy()
			for _, record := range domain.AnchoredSessionRecordsNamed(*kept.Report) {
				shared = shared || ends[record.ID]
			}
			for at := range s.conversationTimes(ctx, cwd, other) {
				shared = shared || times[at]
			}
		}
		if !shared && !known && s.reports != nil {
			if files == nil {
				inputs, err := s.reports.read(ctx, cwd)
				if err != nil {
					// The files cannot be read: what they hold is not known,
					// and the copy is not sent.
					names = append(names, string(removal.Provider)+" "+removal.SessionID)
					continue
				}
				files = &inputs
			}
			for _, recorded := range files.Sessions {
				if recorded.Provider == removal.Provider && recorded.ID == removal.SessionID {
					for _, item := range recorded.Items {
						shared = shared || ends[item.ID] || times[item.AtMs]
					}
				}
			}
		}
		if shared {
			names = append(names, string(removal.Provider)+" "+removal.SessionID)
		}
	}
	return names
}

// partDocuments sends the documents of a run's parts in their order. When the
// remote can prepare a document apart from sending it, the document of the
// next part is prepared while the server takes the one before: encoded, cut
// into chunks, hashed and compressed. At most that one document is prepared
// ahead, and a document counts as sent only once put answered for it.
type partDocuments struct {
	remote   outbound.SessionContentRemote
	preparer outbound.SessionContentPreparer
	ctx      context.Context
	repoID   string
	parts    []domain.SessionPartRead
	// cancel stops a preparation nobody will send; ahead is the one under
	// way, for the part at aheadOf.
	cancel  context.CancelFunc
	ahead   chan preparedPart
	aheadOf int
}

// preparedPart is the outcome of preparing one part's document. A panic in
// the preparation is carried here and raised again in the run's goroutine,
// where a preparation in turn would have raised it, so that whatever
// recovers there (the collector's crash note) still sees it.
type preparedPart struct {
	prepared outbound.PreparedSessionContent
	err      error
	panicked bool
	value    any
}

// result is the prepared document, or the preparation's panic raised again.
func (p preparedPart) result() (outbound.PreparedSessionContent, error) {
	if p.panicked {
		panic(p.value)
	}
	return p.prepared, p.err
}

func newPartDocuments(ctx context.Context, remote outbound.SessionContentRemote, repoID string, parts []domain.SessionPartRead) *partDocuments {
	documents := &partDocuments{remote: remote, ctx: ctx, repoID: repoID, parts: parts, aheadOf: -1}
	if preparer, ok := remote.(outbound.SessionContentPreparer); ok {
		documents.preparer = preparer
		documents.ctx, documents.cancel = context.WithCancel(ctx)
	}
	return documents
}

// prepare starts preparing the document of the part at index.
func (d *partDocuments) prepare(index int) {
	done := make(chan preparedPart, 1)
	go func(doc domain.CIRDocument) {
		defer func() {
			if r := recover(); r != nil {
				done <- preparedPart{panicked: true, value: r}
			}
		}()
		prepared, err := d.preparer.PrepareSessionContent(d.ctx, doc)
		done <- preparedPart{prepared: prepared, err: err}
	}(d.parts[index].Document())
	d.ahead, d.aheadOf = done, index
}

// put sends the document of the part at index, which has events, and
// answers what the remote answered. Parts are put in their order.
func (d *partDocuments) put(index int) (domain.DocumentRef, error) {
	if d.preparer == nil {
		return d.remote.PutSessionContent(d.ctx, d.repoID, d.parts[index].Document())
	}
	if d.aheadOf != index {
		d.drop()
		d.prepare(index)
	}
	got := <-d.ahead
	d.ahead, d.aheadOf = nil, -1
	prepared, err := got.result()
	if err != nil {
		return domain.DocumentRef{}, err
	}
	for next := index + 1; next < len(d.parts); next++ {
		if len(d.parts[next].Events) > 0 {
			d.prepare(next)
			break
		}
	}
	return d.preparer.PutPreparedSessionContent(d.ctx, d.repoID, prepared)
}

// drop waits for a preparation under way and forgets it; a panic in it is
// raised again.
func (d *partDocuments) drop() {
	if d.ahead != nil {
		got := <-d.ahead
		d.ahead, d.aheadOf = nil, -1
		_, _ = got.result()
	}
}

// stop ends a preparation nobody will send, and returns once it ended: no
// preparation outlives the run that started it.
func (d *partDocuments) stop() {
	if d.cancel != nil {
		d.cancel()
	}
	d.drop()
}
