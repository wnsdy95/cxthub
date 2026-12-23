package app

import (
	"context"
	"errors"
	"fmt"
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
	r := &uploadRun{service: s, cwd: cwd, auto: auto, only: only, dropMissing: dropMissing, refusedForGood: map[string]bool{}, skipped: map[string]bool{}, confirmed: map[int]bool{},
		result: domain.SegmentPushResult{Version: 1, Automatic: auto != nil, Sessions: []domain.SegmentPushSession{}, Unread: []domain.UnreadSessionRecord{}}}
	if s.reports == nil || s.remote == nil || s.repo == nil {
		return r.result, fmt.Errorf("session report upload unavailable")
	}
	repo, err := s.repo(ctx, cwd)
	if err != nil {
		return r.result, err
	}
	r.repoID = string(repo.ID)
	if s.branchIDs != nil && s.branchRemote != nil {
		if r.result.Branches, err = s.pushBranchIDs(ctx, cwd, r.repoID, auto); err != nil {
			return r.result, err
		}
	}
	// The send counters are read before the records: a counter that moved
	// since says another run sent the session, maybe with records this run
	// did not read (WithSessionLocks).
	r.locks = s.openLocks(ctx, cwd)
	r.inputs, err = s.reports.read(ctx, cwd)
	if err != nil {
		return r.result, err
	}
	if auto != nil && auto.state.HeldWorkRefusedSince(s.timeNow()) {
		// The server refused a link by held work not long ago.
		r.inputs.CommitFiles = nil
	}
	if s.worktreeRemote != nil {
		if r.result.Worktrees, err = s.pushWorktrees(ctx, r.repoID, r.inputs.Git.Worktrees, auto); err != nil {
			return r.result, err
		}
	}
	r.reports = &serverReports{remote: s.storedRemote, repoID: r.repoID}
	r.read, r.readRecords = domain.BuildSegmentReportWithRecords(r.inputs)
	if auto != nil {
		// The last run that sent the session left the server a report
		// built from exactly these records.
		r.sentAs = func(held domain.SessionRecordRanges) bool {
			memory := auto.state.Sessions[domain.CollectorSessionKey(held.Provider, held.ID)]
			return memory.Sent != "" && memory.ContentKey == domain.SessionContentKey(held, auto.epoch)
		}
	}
	r.report, r.records = r.read, r.readRecords
	// A list or a report that cannot be read here is read again before
	// anything is sent, and stops the run there.
	_ = r.ownedWithoutRemoved(ctx, false)
	r.folders = make(map[string]string, len(r.inputs.Sessions))
	r.aside = map[string]*domain.RecordedAside{}
	for _, recorded := range r.inputs.Sessions {
		key := domain.CollectorSessionKey(recorded.Provider, recorded.ID)
		r.folders[key] = recorded.StartFolder
		if recorded.Aside != nil {
			r.aside[key] = recorded.Aside
		}
	}
	r.maskSubject = s.subjectMask(ctx, r.inputs.Git.Root)
	r.plan = domain.BuildAnchoredUploadPlan(r.report, r.inputs.Git.Commits, r.maskSubject, s.machine, s.place)
	r.result.Unread = append(r.result.Unread, r.report.Unread...)
	r.result.AgentCallsWithoutSender = r.plan.CallsWithoutSender
	if s.usageRemote != nil {
		r.usage = &usageRun{out: &domain.SegmentPushUsage{}}
		r.result.Usage = r.usage.out
	}
	r.withoutOrigin = auto != nil && auto.state.OriginRefusedSince(s.timeNow())
	// release lets go of the lock of the session the run is on: at the end of
	// that session, however it ends, and when the run stops.
	release := func() {}
	defer func() { release() }()
	// The plan holds one upload per session of the report, in the same order.
	for index := 0; index < len(r.plan.Uploads); index++ {
		release()
		release = func() {}
		upload := r.plan.Uploads[index]
		if err := ctx.Err(); err != nil {
			return r.result, err
		}
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		if r.only != nil && !r.only[key] {
			continue
		}
		if r.auto != nil && !domain.InAutomaticScope(r.report.Sessions[index], r.auto.enabledAt) {
			r.result.BeforeAutomatic++
			continue
		}
		session := domain.SegmentPushSession{Provider: upload.Provider, ID: upload.SessionID}
		if !domain.ValidAnchoredSessionID(upload.SessionID) {
			session.State, session.Reason = domain.SegmentPushRefused, "the tool's session identifier cannot be used as a key on the server"
			r.result.Refused++
			r.refusedForGood[key] = true
			r.result.Sessions = append(r.result.Sessions, session)
			continue
		}
		// Nothing of the session is compared, sent or kept while another run
		// of this computer is on it. One that sent it after this run read the
		// records makes all this run learned of it before stale: the server
		// is asked again.
		held, err := s.lockSession(ctx, r.locks, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}, r.auto == nil)
		if err != nil {
			return r.result, r.stopped(err)
		}
		release = held.unlock
		if held.waited {
			session.State, session.Reason = domain.SegmentPushKept, lockWaitReason()
			r.result.Kept++
			r.result.Busy++
			r.result.Sessions = append(r.result.Sessions, session)
			continue
		}
		newer := held.newer
		if newer {
			r.reports.forget(domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
		}
		var remembered domain.CollectorSessionState
		if r.auto != nil {
			remembered = r.auto.state.Sessions[key]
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
			if r.auto == nil || s.uploadRecords == nil {
				return false
			}
			sessionKey := domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}
			kept, err := s.uploadRecords.ReadSessionUpload(ctx, r.cwd, sessionKey, false)
			if err != nil {
				return false
			}
			entry, until, ok := domain.PausedByRefusal(kept.Log, s.timeNow(), s.version)
			if !ok {
				return false
			}
			pausedNow = true
			if session.Content == domain.SegmentContentNotUploaded {
				r.result.ContentNotUploaded--
			}
			session.Content, session.ContentReason = "", ""
			session.State, session.Reason = domain.SegmentPushRefused, domain.PausedReason(sessionKey, entry, until)
			r.result.Refused++
			r.result.Paused++
			r.refusedForGood[key] = true
			r.result.Sessions = append(r.result.Sessions, session)
			return true
		}
		// A server that refused where reports were worked is sent them
		// without it, and they are remembered so, until it is asked again.
		if r.withoutOrigin {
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
				held, err := r.guarded(ctx, index, true)
				if err != nil {
					return storedLack{}, err
				}
				lack, err := s.lackOnServer(ctx, r.cwd, r.repoID, upload, held, heldBack, r.reports)
				if err != nil {
					return lack, err
				}
				lack.newer = newer
				compared = &lack
			}
			return *compared, nil
		}
		replacing := r.dropMissing && r.only != nil && r.only[key]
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
			held, err := r.guarded(ctx, index, false)
			if err != nil {
				return false
			}
			lack, again := s.heldBackAgain(ctx, r.cwd, upload, held, heldBack)
			if !again {
				return false
			}
			compared = &lack
			r.notReplaced(ctx, session, lack)
			return true
		}
		// What this run built of the conversation; nothing when it was not read.
		var attached attachedContent
		// readKey is the conversation's ContentKey while a summary is owed.
		readKey := ""
		if s.contentRemote != nil {
			contentKey := ""
			if r.auto != nil {
				contentKey = domain.SessionContentKey(r.records[index], r.auto.epoch)
			}
			state, reason, reused := domain.SegmentContentState(""), "", false
			if r.auto != nil && remembered.ContentKey == contentKey && !newer {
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
				if rebuilt, err := r.consider(ctx); err != nil {
					return r.result, r.stopped(err)
				} else if rebuilt {
					index--
					continue
				}
				removal, gone, removalErr := r.removalOf(ctx, key)
				if removalErr != nil {
					return r.result, r.stopped(removalErr)
				}
				if gone {
					r.notSent(ctx, session, key, removal)
					continue
				}
				if lack, err := guard(); err != nil {
					return r.result, r.stopped(err)
				} else if lack.lacking.Records > 0 && !replacing {
					r.notReplaced(ctx, session, lack)
					continue
				}
				// The parts sealed in an earlier run hold while the epoch is
				// the same: the masking and the document identity.
				var sealed []domain.SessionPartState
				if r.auto != nil && remembered.PartsEpoch == r.auto.epoch {
					sealed = remembered.Parts
				}
				attached, err = s.attachContent(ctx, r.repoID, r.inputs.Git.Root, r.records[index], &upload.Body, sealed)
				if err != nil {
					return r.result, r.stopped(err)
				}
				state, reason = attached.state, attached.reason
				remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = "", nil, nil, nil
				switch state {
				case domain.SegmentContentStored:
					remembered.ContentKey, remembered.Content, remembered.FirstEvent, remembered.Events = contentKey, upload.Body.Content, attached.first, attached.count
					remembered.PartsEpoch, remembered.Parts = "", attached.sealed
					if r.auto != nil {
						remembered.PartsEpoch = r.auto.epoch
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
				r.result.ContentNotUploaded++
			}
		}
		sent := ""
		if r.auto != nil {
			sent = domain.Fingerprint(upload.Body)
		}
		// The memory of what was sent says nothing once another run sent the
		// session: the server may hold that run's report by now.
		known := r.auto != nil && sent != "" && remembered.Sent == sent && !newer
		if known && remembered.BodyHash == "" && r.usage.wants(r.records[index]) {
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
			if rebuilt, err := r.consider(ctx); err != nil {
				return r.result, r.stopped(err)
			} else if rebuilt {
				index--
				continue
			}
			removal, gone, removalErr := r.removalOf(ctx, key)
			if removalErr != nil {
				return r.result, r.stopped(removalErr)
			}
			if gone {
				if session.Content == domain.SegmentContentNotUploaded {
					r.result.ContentNotUploaded--
				}
				r.notSent(ctx, session, key, removal)
				continue
			}
			lack, guardErr := guard()
			if guardErr != nil {
				return r.result, r.stopped(guardErr)
			}
			if lack.lacking.Records > 0 {
				if !replacing {
					r.notReplaced(ctx, session, lack)
					continue
				}
				// The person named the session and asked for it: the report
				// is replaced, and what that drops is said.
				lacking := lack.lacking
				session.Lacking = &lacking
			}
			s.sending(held, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
			receipt, err = s.remote.PutAnchoredSession(ctx, r.repoID, upload)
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
				r.withoutOrigin = true
				if r.auto != nil {
					r.auto.state.OriginRefusedAt = s.timeNow().UTC().Format(time.RFC3339Nano)
				}
			case err == nil && upload.Body.NamesOrigin() && r.auto != nil:
				r.auto.state.OriginRefusedAt = ""
			}
		}
		switch {
		case known:
			// The server already stored exactly this report.
			session.State = domain.SegmentPushUnchanged
			r.result.Unchanged++
			r.skipped[key] = true
		case err == nil && receipt.Changed:
			session.State, session.Revision = domain.SegmentPushStored, receipt.Revision
			r.result.Stored++
			remembered.Sent, remembered.BodyHash = sent, receipt.BodyHash
		case err == nil:
			session.State, session.Revision = domain.SegmentPushUnchanged, receipt.Revision
			r.result.Unchanged++
			remembered.Sent, remembered.BodyHash = sent, receipt.BodyHash
		case serverCode(err) == "conversation_kept":
			// This run could not upload the conversation, and the server
			// keeps the earlier report with its conversation rather than
			// take one without it. The next run reads the conversation again
			// and sends both.
			session.State = domain.SegmentPushKept
			session.Reason = "the server keeps the earlier report of this session and its conversation, because this run could not upload the conversation; the next run tries again"
			r.result.Kept++
			if session.Content == domain.SegmentContentNotUploaded {
				r.result.ContentNotUploaded--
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
			r.result.Refused++
			if r.auto != nil {
				session.Reason = "the server does not take a commit linked by the files the session wrote yet (holds-written-files); the next automatic runs send the report without such links"
				r.auto.state.HeldWorkRefusedAt = s.timeNow().UTC().Format(time.RFC3339Nano)
			}
			if session.Content == domain.SegmentContentNotUploaded {
				r.result.ContentNotUploaded--
			}
		case refusedSessionReport(err):
			session.State, session.Reason = domain.SegmentPushRefused, err.Error()
			r.result.Refused++
			r.refusedForGood[key] = serverCode(err) != "content_not_held"
			if r.refusedForGood[key] {
				refusal = refusalCode(err)
			}
			// The report did not go up, so it is no report on the server
			// without its conversation.
			if session.Content == domain.SegmentContentNotUploaded {
				r.result.ContentNotUploaded--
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
			if r.auto != nil {
				r.auto.state.Sessions[key] = remembered
			}
			return r.result, r.stopped(err)
		}
		// The report is on the server: its token usage goes with it, pinned
		// to the report the server holds.
		if (session.State == domain.SegmentPushStored || session.State == domain.SegmentPushUnchanged) && r.usage.wants(r.records[index]) {
			bodyHash := receipt.BodyHash
			if known {
				bodyHash = remembered.BodyHash
			}
			if err := s.sendUsage(ctx, r.repoID, upload, r.records[index].Usage, bodyHash, &remembered, r.auto != nil, r.usage, &session); err != nil {
				if r.auto != nil {
					r.auto.state.Sessions[key] = remembered
				}
				return r.result, err
			}
		}
		// The report is on the server: its summaries can be stored. They are
		// made from the conversation read in this run.
		if s.summaryRemote != nil && s.summarizer != nil && attached.whole != nil && session.State != domain.SegmentPushRefused {
			folder := r.folders[key]
			if folder == "" {
				folder = r.inputs.Git.Root
			}
			written, reason, again, err := s.pushSummaries(ctx, r.repoID, folder, upload, attached.whole, &remembered, r.auto != nil)
			session.Summaries, session.SummaryReason = written, reason
			r.result.Summaries += written
			if err != nil {
				if r.auto != nil {
					r.auto.state.Sessions[key] = remembered
				}
				return r.result, r.stopped(err)
			}
			if readKey != "" && !again {
				remembered.ContentKey = readKey
			}
		}
		if r.auto != nil {
			r.auto.state.Sessions[key] = remembered
		}
		if s.uploadRecords != nil && s.clock != nil {
			entry := domain.SessionUploadLogEntry{
				At: s.clock().UTC().Format(time.RFC3339Nano), Automatic: r.auto != nil,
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
				entry.LeftOut = domain.ReportLeavesOut(upload.Body, r.records[index].Read)
			}
			if content := upload.Body.Content; content != nil {
				entry.Doc, entry.Parts, entry.Events = content.Last(), len(content.Parts), content.Events
			}
			if r.result.LocalRecords == nil {
				r.result.LocalRecords = &domain.SegmentPushLocalRecords{}
			}
			if err := s.uploadRecords.KeepSessionUpload(context.WithoutCancel(ctx), r.cwd, upload, attached.built, entry); err != nil {
				if r.result.LocalRecords.NotKept == "" {
					r.result.LocalRecords.NotKept = err.Error()
				}
				// The copy is not whole. An automatic run builds only what
				// follows the sealed parts, so they are forgotten: the next
				// run that reads this conversation builds all of it, and
				// with it the copy.
				if r.auto != nil {
					forgotten := r.auto.state.Sessions[key]
					forgotten.Parts = nil
					r.auto.state.Sessions[key] = forgotten
				}
			} else {
				r.result.LocalRecords.Kept++
			}
		}
		r.result.Sessions = append(r.result.Sessions, session)
	}
	return r.result, nil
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
