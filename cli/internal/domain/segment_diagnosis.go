package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// SegmentFinding is one thing the diagnosis found: what is so, why it
// matters, and the command that puts it right when there is one. A finding
// with no Fix is something to know, not something to do.
type SegmentFinding struct {
	// Code names the kind of finding and does not change between versions.
	Code string `json:"code"`
	// Problem is false for a finding that only says how things are.
	Problem bool   `json:"problem"`
	What    string `json:"what"`
	Why     string `json:"why,omitempty"`
	Fix     string `json:"fix,omitempty"`
	// Session and Commit name what the finding is about, when it is about one.
	Session *SessionUploadKey `json:"session,omitempty"`
	Commit  string            `json:"commit,omitempty"`
	// Sessions names each session of a finding that counts sessions instead
	// of naming each in a finding of its own.
	Sessions []SessionUploadKey `json:"sessions,omitempty"`
}

// SegmentDiagnosis is the answer of cxt segments doctor. Checked says what
// was looked at, so that an empty list of findings means something.
type SegmentDiagnosis struct {
	Version  int              `json:"version"`
	Checked  []string         `json:"checked"`
	Problems int              `json:"problems"`
	Findings []SegmentFinding `json:"findings"`
	// AgentHookRuns says when each tool whose cxt hooks are installed last
	// ran one in a set-up repository; empty when none is to say. It is
	// neither a problem nor a finding.
	AgentHookRuns string `json:"agent_hook_runs,omitempty"`
}

// AnchoredSessionListed is one of the caller's sessions as the server lists
// it.
type AnchoredSessionListed struct {
	Provider   ProviderKind `json:"provider"`
	SessionID  string       `json:"session_id"`
	Revision   int64        `json:"revision"`
	BodyHash   ContentHash  `json:"body_hash"`
	Records    int          `json:"records"`
	Segments   int          `json:"segments"`
	Shared     bool         `json:"shared"`
	ArchivedAt string       `json:"archived_at,omitempty"`
	Commits    []struct {
		SHA      string   `json:"sha"`
		OnRemote *bool    `json:"on_remote,omitempty"`
		Copies   []string `json:"copies,omitempty"`
	} `json:"commits"`
}

// SegmentDiagnosisServer is what the server said. Sessions holds the
// caller's own sessions only.
type SegmentDiagnosisServer struct {
	Sessions []AnchoredSessionListed
	Removed  []AnchoredSessionRemoval
	// RemoteSyncedAt is when the server last finished reading the repository
	// from GitHub; empty when it never did.
	RemoteSyncedAt string
	// GitHub says whether the server reads the repository on GitHub through
	// the GitHub App.
	GitHub GitHubRepositoryConnection
	// Summarized names, for the commits that were asked about, the sessions
	// that have a summary there: commit -> "tool/session" -> true.
	Summarized map[string]map[string]bool
}

// SegmentDiagnosisInput is every fact the diagnosis looks at. Each one was
// read now: from the tools' records and Git, from the files cxt keeps on this
// computer, and from the server. None is taken from a hook having run.
type SegmentDiagnosisInput struct {
	Now time.Time
	// SetUp says cxt is set up in the repository; AutoOn that the collector
	// is not turned off; Connected that a server is configured.
	SetUp, AutoOn, Connected bool
	// Collector is the collector's memory; nil when it never ran here.
	Collector *CollectorState
	Report    SegmentReport
	Kept      []SessionUploadListing
	// OnOrigin names commits that a remote-tracking branch of origin holds
	// in this clone.
	OnOrigin map[string]bool
	// RecentlyOnOrigin names those of OnOrigin that came onto a branch of
	// origin in this clone less than PushReadGrace before Now, by the clock
	// of this computer only.
	RecentlyOnOrigin map[string]bool
	// Server is nil when the server was not read; ServerError then says why.
	Server      *SegmentDiagnosisServer
	ServerError string
	// Update is what this computer says about updating cxt; nil when it was
	// not read.
	Update *UpdateFacts
	// Host is what this computer says about the repository's folder and the
	// programs cxt needs; nil where nothing of it is read (HostFacts).
	Host *HostFacts
	// AgentHooks is what this computer says about the agent hooks cxt adds
	// outside the repository; nil when it was not read.
	AgentHooks *AgentHookFacts
}

// segmentDiagnosisListLimit bounds how many sessions one kind of finding
// names one by one; beyond it they are counted.
const segmentDiagnosisListLimit = 10

// PushReadGrace is how long after a commit came onto origin in this clone
// the server not having seen it there is not yet a problem: the server reads
// GitHub soon after it is told of a push, but not in the same moment.
const PushReadGrace = 2 * time.Minute

// collectorBehindAfter is how long after a session's last record the
// collector may still not have run before that is a finding.
const collectorBehindAfter = 10 * time.Minute

// DiagnoseSegments compares what this computer reads now with what cxt keeps
// here and what the server holds, and says each thing that does not fit, with
// the command that puts it right.
func DiagnoseSegments(in SegmentDiagnosisInput) SegmentDiagnosis {
	d := newSegmentDoctor(in)
	d.uploads()
	d.computer()
	d.unreadRecords()
	d.weakLinks()
	d.collectorBehind()
	d.copies()
	d.conversations()
	if in.Server == nil {
		// What the last upload found is all there is to go by.
		d.withoutServer()
		return d.out
	}
	d.gitHubConnection()
	d.serverSessions()
	d.convertedOnServer()
	d.differsOnServer()
	d.absentOnServer()
	d.pausedUploads()
	d.withoutCopy()
	d.onlyInCopy()
	sort.SliceStable(d.out.Findings, func(i, j int) bool { return d.out.Findings[i].Problem && !d.out.Findings[j].Problem })
	return d.out
}

// segmentDoctor is one diagnosis under way: what it was given, what it has
// found, and what its steps share. The steps run in the order in which
// DiagnoseSegments names them.
type segmentDoctor struct {
	in  SegmentDiagnosisInput
	out SegmentDiagnosis
	// lastRun is when the collector last ran; zero when it is off or never
	// did.
	lastRun time.Time
	// local holds the sessions the tools' records have, kept the copies on
	// this computer.
	local map[SessionUploadKey]SegmentedSession
	kept  map[SessionUploadKey]SessionUploadListing
	// protected holds the sessions whose last upload found that the server's
	// report holds records the tool's files here no longer have, and left it
	// as it was.
	protected map[SessionUploadKey]SessionUploadLogEntry
	// removed holds the sessions the server says were removed from it; empty
	// where it was not read, and removedHere then asks this computer's log.
	// What the last upload of a removed session lacked is not something to
	// put right: serverSessions says the removal.
	removed map[SessionUploadKey]AnchoredSessionRemoval
	// withoutConversation names the sessions conversation-not-uploaded is
	// said of.
	withoutConversation map[SessionUploadKey]bool
	// listed holds the caller's own sessions as the server lists them, and
	// keys, in order, the sessions compared with it.
	listed map[SessionUploadKey]AnchoredSessionListed
	keys   []SessionUploadKey
	// What the comparison leaves to be said together.
	absent, differs, converted []SessionUploadKey
	noCopy                     int
}

func newSegmentDoctor(in SegmentDiagnosisInput) *segmentDoctor {
	d := &segmentDoctor{in: in, out: SegmentDiagnosis{Version: 1, Checked: []string{}, Findings: []SegmentFinding{}},
		local: map[SessionUploadKey]SegmentedSession{}, kept: map[SessionUploadKey]SessionUploadListing{},
		protected: map[SessionUploadKey]SessionUploadLogEntry{}, removed: map[SessionUploadKey]AnchoredSessionRemoval{},
		withoutConversation: map[SessionUploadKey]bool{}, listed: map[SessionUploadKey]AnchoredSessionListed{}}
	for _, session := range in.Report.Sessions {
		d.local[sessionKeyOf(session.Provider, session.ID)] = session
	}
	for _, listing := range in.Kept {
		d.kept[sessionKeyOf(listing.Provider, listing.SessionID)] = listing
	}
	for key, listing := range d.kept {
		if entry, ok := LastHeldBack(listing.Log); ok {
			d.protected[key] = entry
		}
	}
	if in.Server != nil {
		for _, removal := range in.Server.Removed {
			d.removed[sessionKeyOf(removal.Provider, removal.SessionID)] = removal
		}
		for _, session := range in.Server.Sessions {
			if !session.Shared {
				d.listed[sessionKeyOf(session.Provider, session.SessionID)] = session
			}
		}
	}
	return d
}

func sessionKeyOf(provider ProviderKind, id string) SessionUploadKey {
	return SessionUploadKey{Provider: provider, SessionID: id}
}

func sessionKeyName(key SessionUploadKey) string { return string(key.Provider) + " " + key.SessionID }

func shortCommit(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func (d *segmentDoctor) add(finding SegmentFinding) {
	if finding.Problem {
		d.out.Problems++
	}
	d.out.Findings = append(d.out.Findings, finding)
}

// uploads says whether uploads happen at all.
func (d *segmentDoctor) uploads() {
	d.out.Checked = append(d.out.Checked, "set-up", "collector")
	if !d.in.SetUp {
		d.add(SegmentFinding{Code: "not-set-up", Problem: true, What: "cxt is not set up in this repository",
			Why: "the collector runs only where cxt is set up, and no copy of what is uploaded is kept here", Fix: "cxt setup"})
	}
	if !d.in.Connected {
		d.add(SegmentFinding{Code: "not-connected", Problem: true, What: "this repository is not connected to a CXTHub server",
			Why: "nothing can be uploaded", Fix: "cxt setup <server-url>"})
	}
	switch {
	case !d.in.AutoOn:
		d.add(SegmentFinding{Code: "collector-off", Problem: true, What: "automatic upload is turned off in this repository",
			Why: "sessions are uploaded only by cxt segments push", Fix: "cxt config segments.auto on"})
	case d.in.Collector == nil || d.in.Collector.LastRun == nil:
		if d.in.SetUp && d.in.Connected {
			d.add(SegmentFinding{Code: "collector-never-ran", What: "the collector has not run in this repository yet",
				Why: "it starts with the next Git or agent hook, and uploads sessions recorded from then on", Fix: "cxt segments push"})
		}
	default:
		run := d.in.Collector.LastRun
		d.lastRun, _ = time.Parse(time.RFC3339Nano, run.At)
		if run.Error != "" {
			fix := "cxt segments push"
			// The clone's repository was deleted and its address names a new
			// one: the server's answer ends with the commands that help.
			if _, reconnect, told := strings.Cut(run.Error, "to connect this clone to it, run "); told {
				fix = reconnect
			} else if strings.Contains(run.Error, "401") || strings.Contains(strings.ToLower(run.Error), "login") || strings.Contains(strings.ToLower(run.Error), "unauthorized") {
				fix = "cxt login"
			}
			failed := fmt.Sprintf("the collector's last run, at %s, failed: %s", run.At, run.Error)
			if since := d.in.Collector.FailingSince; since != "" && since != run.At {
				failed = fmt.Sprintf("every run of the collector since %s failed, the last one at %s: %s", since, run.At, run.Error)
			}
			d.add(SegmentFinding{Code: "collector-failing", Problem: true, What: failed,
				Why: "nothing is uploaded automatically while it fails; it tries again 10 minutes after a failure", Fix: fix})
		}
	}
}

// computer says what stops cxt on this computer: cxt itself, the repository's
// folder and the agent hooks outside the repository.
func (d *segmentDoctor) computer() {
	// cxt itself: whether it is the newest release, whether it can
	// update itself, and whether one program works here.
	if d.in.Update != nil {
		d.out.Checked = append(d.out.Checked, "cxt-update")
		for _, finding := range UpdateFindings(*d.in.Update) {
			d.add(finding)
		}
	}

	// The folder the repository is in, where that stops cxt.
	if d.in.Host != nil {
		d.out.Checked = append(d.out.Checked, "host")
		for _, finding := range HostFindings(*d.in.Host) {
			d.add(finding)
		}
	}

	// The agent hooks outside the repository, which wake the collector
	// for a session started above it.
	if d.in.AgentHooks != nil {
		d.out.Checked = append(d.out.Checked, "agent-hooks")
		for _, finding := range AgentHookFindings(*d.in.AgentHooks) {
			d.add(finding)
		}
		d.out.AgentHookRuns = AgentHookRuns(*d.in.AgentHooks)
	}
}

// unreadRecords says what could not be read.
func (d *segmentDoctor) unreadRecords() {
	d.out.Checked = append(d.out.Checked, "unread-records")
	for _, unread := range d.in.Report.Unread {
		fix := ""
		switch {
		case strings.Contains(unread.Reason, "sqlite3 program is not installed") && d.in.Host != nil && d.in.Host.SQLiteInstall != "":
			fix = d.in.Host.SQLiteInstall
		case strings.Contains(unread.Reason, "sqlite3 program is not installed"):
			fix = "install the sqlite3 program"
		case strings.Contains(unread.Reason, "A newer cxt is needed"):
			fix = "update cxt"
		}
		tool := ""
		if unread.Provider != "" {
			tool = "[" + string(unread.Provider) + "] "
		}
		d.add(SegmentFinding{Code: "unread-records", Problem: true, What: tool + unread.Source + ": " + unread.Reason,
			Why: "no report covers records that were not read", Fix: fix})
	}
}

// weakLinks says which links were made by a weaker rule.
func (d *segmentDoctor) weakLinks() {
	d.out.Checked = append(d.out.Checked, "links")
	for _, commit := range d.in.Report.Commits {
		for _, session := range commit.Sessions {
			if session.Rule == SegmentLinkFolderAndTime {
				key := sessionKeyOf(session.Provider, session.ID)
				d.add(SegmentFinding{Code: "weak-link", Session: &key, Commit: commit.SHA,
					What: fmt.Sprintf("commit %s is linked to %s because a command of that session was running in the same folder when the commit was made, or ran a git commit giving the commit's subject at that time, not because the session printed the commit's number", shortCommit(commit.SHA), sessionKeyName(key)),
					Why:  "another session working in the same folder at that moment could be the one that made the commit; nothing re-links a commit by hand"})
			}
			if session.Rule == SegmentLinkHeldWork {
				key := sessionKeyOf(session.Provider, session.ID)
				d.add(SegmentFinding{Code: "held-work-link", Session: &key, Commit: commit.SHA,
					What: fmt.Sprintf("commit %s is linked to %s because no session made it and it changed every file that session wrote since its last commit", shortCommit(commit.SHA), sessionKeyName(key)),
					Why:  "the commit holds the files, not necessarily what the session wrote in them; once the commit is pushed, the session's turns up to it open with it"})
			}
		}
	}
}

// notReplaced says that no upload replaces the server's report of a session,
// and what gets the missing records back.
func (d *segmentDoctor) notReplaced(key SessionUploadKey, entry SessionUploadLogEntry) {
	why := "replacing the report would drop those records from the server; if the tool's files come back, the next upload sends the session as usual, and " + DropMissingCommand(key) + " replaces the report only if losing them is what you want"
	switch remedy, allow := entry.Lacking.Remedy(), entry.Lacking.AllowAgain(); {
	case remedy != "":
		why = "replacing the report would drop those records from the server; " + remedy + ", and " + DropMissingCommand(key) + " replaces the report only if losing them is what you want"
	case allow != "":
		why = "replacing the report would drop those records from the server; " + allow + ", and " + DropMissingCommand(key) + " replaces the report only if losing them is what you want"
	case entry.Lacking.Held > 0:
		why = "replacing the report would drop those records from the server; " + DropMissingCommand(key) + " replaces the report only if losing them is what you want"
	}
	// What the log here last says of the sessions the records wait on,
	// when the server did not take them.
	for _, owner := range append(append([]string(nil), entry.Lacking.Unstored...), entry.Lacking.Refused...) {
		provider, id, named := strings.Cut(owner, " ")
		if !named {
			continue
		}
		line, ok := lastReportLine(d.kept[sessionKeyOf(ProviderKind(provider), id)].Log)
		switch {
		case !ok:
		case line.Reason != "" && (line.Report == SegmentPushRefused || line.Report == SegmentPushKept):
			why += "; the last upload of " + owner + " from this computer was " + string(line.Report) + ": " + line.Reason
		case line.Content == SegmentContentNotUploaded && line.ContentReason != "" && (line.Report == SegmentPushStored || line.Report == SegmentPushUnchanged):
			why += "; the last upload of " + owner + " from this computer was " + string(line.Report) + " without its conversation: " + line.ContentReason
		}
	}
	d.add(SegmentFinding{Code: "not-replaced", Problem: true, Session: ptrKey(key),
		What: fmt.Sprintf("the server's report of %s holds %s, so no upload replaces it and nothing of the session is sent", sessionKeyName(key), entry.Lacking.Says()),
		Why:  why, Fix: RecordsLackingFix(key, entry.Lacking)})
}

// collectorBehind compares the collector with what the tools recorded since it
// last ran.
func (d *segmentDoctor) collectorBehind() {
	if !d.lastRun.IsZero() && d.in.AutoOn {
		behind := 0
		for _, session := range d.in.Report.Sessions {
			ended, err := time.Parse(time.RFC3339Nano, session.EndedAt)
			if err == nil && ended.After(d.lastRun) && d.in.Now.Sub(ended) > collectorBehindAfter {
				behind++
			}
		}
		if behind > 0 {
			d.add(SegmentFinding{Code: "collector-behind", Problem: true,
				What: fmt.Sprintf("%d sessions have records newer than the collector's last run (%s), which is more than %s ago", behind, d.in.Collector.LastRun.At, collectorBehindAfter),
				Why:  "a hook wakes the collector; none has run since, or the collector did not start", Fix: "cxt segments push"})
		}
	}
}

// copies looks at the copies kept on this computer. A session the server says
// was removed is said as removed by serverSessions, wherever its records went.
func (d *segmentDoctor) copies() {
	if d.in.SetUp {
		d.out.Checked = append(d.out.Checked, "copies")
		gone := 0
		for key := range d.kept {
			_, held := d.local[key]
			if _, isRemoved := d.removed[key]; !held && !isRemoved {
				gone++
			}
		}
		if gone > 0 {
			d.add(SegmentFinding{Code: "records-gone", What: fmt.Sprintf("the tools no longer hold the records of %d sessions that were uploaded from this computer", gone),
				Why: "their copies under .cxt/sessions are the only ones on this computer; cxt segments resend sends such a copy again if the server lost the session"})
		}
	}
}

// removedHere says whether a session is removed from the server: by the
// server's word where it was read, else by this computer's log.
func (d *segmentDoctor) removedHere(key SessionUploadKey) bool {
	if d.in.Server != nil {
		_, gone := d.removed[key]
		return gone
	}
	return RemovedSinceLastReport(d.kept[key].Log)
}

// caughtUp says whether the server has every record this computer has of a
// session. An upload the server kept as it was leaves it what it had; where
// that is all there is, nothing is missing there until something new is
// recorded.
func (d *segmentDoctor) caughtUp(key SessionUploadKey) bool {
	if d.in.Server == nil {
		return false
	}
	for _, listed := range d.in.Server.Sessions {
		if !listed.Shared && sessionKeyOf(listed.Provider, listed.SessionID) == key {
			return listed.Records >= d.local[key].Records
		}
	}
	return false
}

// conversations names the sessions whose last upload from this computer could
// not send the conversation. The log here says why; the server only holds
// less than it could.
func (d *segmentDoctor) conversations() {
	d.out.Checked = append(d.out.Checked, "conversations")
	var lacking []SessionUploadKey
	for key := range d.local {
		if d.removedHere(key) {
			continue
		}
		if line, ok := LastWithoutConversation(d.kept[key].Log); ok {
			if line.Report == SegmentPushKept && d.caughtUp(key) {
				continue
			}
			d.withoutConversation[key] = true
			lacking = append(lacking, key)
		}
	}
	sort.Slice(lacking, func(i, j int) bool { return sessionKeyName(lacking[i]) < sessionKeyName(lacking[j]) })
	const conversationWhy = "teammates see what the server holds of the session without what was said in it since; once what stops it is put right, the next upload sends the conversation"
	if len(lacking) > segmentDiagnosisListLimit {
		d.add(SegmentFinding{Code: "conversation-not-uploaded", Problem: true, Sessions: lacking,
			What: fmt.Sprintf("the last uploads of %d sessions from this computer could not upload their conversations; cxt segments push says why for each", len(lacking)),
			Why:  conversationWhy, Fix: "cxt segments push"})
	} else {
		for _, key := range lacking {
			line, _ := LastWithoutConversation(d.kept[key].Log)
			what := fmt.Sprintf("the last upload of %s from this computer went up without its conversation: %s", sessionKeyName(key), line.ContentReason)
			if line.Report == SegmentPushKept {
				what = fmt.Sprintf("the last upload of %s from this computer could not upload its conversation, so the server keeps the report and conversation it had, and nothing recorded since then is uploaded: %s", sessionKeyName(key), line.ContentReason)
			}
			d.add(SegmentFinding{Code: "conversation-not-uploaded", Problem: true, Session: ptrKey(key), What: what,
				Why: conversationWhy, Fix: "cxt segments push " + sessionKeyName(key)})
		}
	}
}

// withoutServer says what this computer's logs tell where the server was not
// read, and why it was not.
func (d *segmentDoctor) withoutServer() {
	keys := make([]SessionUploadKey, 0, len(d.protected))
	for key := range d.protected {
		if _, held := d.local[key]; held {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return sessionKeyName(keys[i]) < sessionKeyName(keys[j]) })
	for _, key := range keys {
		d.notReplaced(key, d.protected[key])
	}
	if d.in.ServerError != "" {
		fix := ""
		lower := strings.ToLower(d.in.ServerError)
		if strings.Contains(lower, "401") || strings.Contains(lower, "login") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "token") {
			fix = "cxt login"
		}
		d.add(SegmentFinding{Code: "server-not-read", Problem: true, What: "the server could not be read: " + d.in.ServerError,
			Why: "nothing on this computer was compared with the server", Fix: fix})
	}
}

// gitHubConnection says of the connection with GitHub, where the server does.
// A server without a GitHub App, or one that does not say, is not looked at.
func (d *segmentDoctor) gitHubConnection() {
	if state := d.in.Server.GitHub.State; state == GitHubRepositoryConnected || state == GitHubRepositoryNotConnected {
		d.out.Checked = append(d.out.Checked, "github-connection")
		if state == GitHubRepositoryNotConnected {
			d.add(SegmentFinding{Code: "github-not-connected", Problem: true, What: "this repository is not connected to GitHub on the server",
				Why: "without the connection the server does not read this repository on GitHub, so no session is shown with its commits and none opens to the team",
				Fix: "pair the repository at " + d.in.Server.GitHub.ConnectURL + ", then run cxt setup again; if the repository is not in the list there, add it to the repository access of the GitHub App on GitHub"})
		}
	}
}

// serverSessions compares each session of this computer with the server.
func (d *segmentDoctor) serverSessions() {
	d.out.Checked = append(d.out.Checked, "server-sessions", "pushed-commits")
	for key := range d.local {
		d.keys = append(d.keys, key)
	}
	// A removed session whose records the tools no longer hold where they
	// were (its folder moved, or the tool removed them) is still said as
	// removed, from the copy kept here.
	for key := range d.kept {
		_, held := d.local[key]
		if _, isRemoved := d.removed[key]; isRemoved && !held {
			d.keys = append(d.keys, key)
		}
	}
	sort.Slice(d.keys, func(i, j int) bool { return sessionKeyName(d.keys[i]) < sessionKeyName(d.keys[j]) })
	for _, key := range d.keys {
		d.serverSession(key)
	}
	if len(d.in.Server.Summarized) > 0 {
		d.out.Checked = append(d.out.Checked, "summaries")
	}
}

// serverSession compares one session of this computer with the server.
func (d *segmentDoctor) serverSession(key SessionUploadKey) {
	session := d.local[key]
	if !ValidAnchoredSessionID(key.SessionID) {
		return // said by cxt segments push as refused
	}
	if removal, gone := d.removed[key]; gone {
		who := "you removed it"
		if !removal.ByYou {
			who = "someone who manages the repository removed it"
		}
		d.add(SegmentFinding{Code: "removed", Session: ptrKey(key), What: fmt.Sprintf("%s is not on the server: %s on %s", sessionKeyName(key), who, removal.RemovedAt),
			Why: "no upload sends it until it is allowed again", Fix: "cxt segments allow " + sessionKeyName(key)})
		return
	}
	server, there := d.listed[key]
	if !there {
		d.absent = append(d.absent, key)
		return
	}
	if server.ArchivedAt != "" {
		d.add(SegmentFinding{Code: "archived", Session: ptrKey(key), What: fmt.Sprintf("%s is archived on the server since %s", sessionKeyName(key), server.ArchivedAt),
			Why: "an archived session is left out of commits, the search and the summaries, for every reader", Fix: "cxt segments unarchive " + sessionKeyName(key)})
	}
	entry, held := d.protected[key]
	// Only while the server still holds the report the upload left as
	// it was; otherwise the next upload compares again.
	held = held && (entry.ServerHash == "" || entry.ServerHash == server.BodyHash)
	if held {
		d.notReplaced(key, entry)
	}
	// A session whose last upload could not send its conversation is
	// behind for that reason, which conversation-not-uploaded says.
	if server.Records < session.Records && !held && !d.withoutConversation[key] {
		d.add(SegmentFinding{Code: "server-behind", Problem: true, Session: ptrKey(key),
			What: fmt.Sprintf("the server holds %d of the %d records this computer has of %s", server.Records, session.Records, sessionKeyName(key)),
			Why:  "the collector has not sent what was recorded since, or its memory says it did", Fix: "cxt segments push " + sessionKeyName(key)})
	}
	copyOf, copied := d.kept[key]
	switch {
	case !copied && d.in.SetUp:
		d.noCopy++
	case copied:
		if sent := lastServerHash(copyOf.Log); sent != "" && sent != server.BodyHash {
			if convertedOnServer(copyOf, server) {
				d.converted = append(d.converted, key)
			} else {
				d.differs = append(d.differs, key)
			}
		}
	}
	d.pushedCommits(key, server)
	d.missingSummaries(key, session)
}

// pushedCommits names the commits of a session that this clone shows on
// origin and the server has not seen there.
func (d *segmentDoctor) pushedCommits(key SessionUploadKey, server AnchoredSessionListed) {
	for _, commit := range server.Commits {
		if d.in.OnOrigin[commit.SHA] && !SeenOnRemote(commit.OnRemote, commit.Copies) {
			read := "it never read the repository from GitHub"
			if d.in.Server.RemoteSyncedAt != "" {
				read = "its last read of GitHub was at " + d.in.Server.RemoteSyncedAt
			}
			if d.in.RecentlyOnOrigin[commit.SHA] {
				// Pushed a moment ago: the server has not read it yet,
				// which is how it should be.
				d.add(SegmentFinding{Code: "push-not-read-yet", Session: ptrKey(key), Commit: commit.SHA,
					What: fmt.Sprintf("commit %s of %s came onto origin here less than %d minutes ago, and the server has not read it from GitHub yet: %s", shortCommit(commit.SHA), sessionKeyName(key), int(PushReadGrace/time.Minute), read),
					Why:  "the server reads GitHub soon after a push, not in the same moment; the part of the session that explains the commit opens to teammates once it has, and the doctor run again in a minute says whether it has"})
				continue
			}
			d.add(SegmentFinding{Code: "push-not-seen", Problem: true, Session: ptrKey(key), Commit: commit.SHA,
				What: fmt.Sprintf("commit %s of %s is on origin here, but the server has not seen it there: %s", shortCommit(commit.SHA), sessionKeyName(key), read),
				Why:  "the part of the session that explains the commit opens to teammates only when the server sees the commit on GitHub", Fix: "cxt segments refresh"})
		}
	}
}

// missingSummaries names the commits of a session that have no summary of it on
// the server.
func (d *segmentDoctor) missingSummaries(key SessionUploadKey, session SegmentedSession) {
	for _, segment := range session.Segments {
		for _, commit := range segment.Commits {
			sessions, asked := d.in.Server.Summarized[commit.SHA]
			// A session whose conversation was not uploaded has nothing
			// to summarize from it: conversation-not-uploaded says why.
			if asked && !sessions[string(key.Provider)+"/"+key.SessionID] && !d.withoutConversation[key] {
				d.add(SegmentFinding{Code: "summary-missing", Session: ptrKey(key), Commit: commit.SHA,
					What: fmt.Sprintf("%s has no summary on the server at commit %s", sessionKeyName(key), shortCommit(commit.SHA)),
					Why:  "a session is given the summaries along its branch; a conversation that says nothing to write down has none", Fix: "cxt segments push " + sessionKeyName(key)})
			}
		}
	}
}

// convertedOnServer names the sessions whose conversations the server converted
// into the format it reads.
func (d *segmentDoctor) convertedOnServer() {
	if len(d.converted) > 0 {
		// Not a problem: the server holds the same conversations, in the
		// format it reads, and nothing there is to be done. Only the copies
		// here are out of date, and with the resend of a copy accepting a
		// manifest-root document that is exactly the one its report names,
		// they still serve. The push only brings them in line.
		d.add(SegmentFinding{Code: "converted-on-server", Sessions: d.converted,
			What: fmt.Sprintf("the server converted the conversations of %d sessions after this computer last sent them, so their reports there are not the ones this computer last sent", len(d.converted)),
			Why:  "the server converted the conversations this computer sent in the earlier manifest-root format into the format it reads; the conversations are the same, and only the copies under .cxt/sessions and their logs are out of date",
			Fix:  "cxt segments push"})
	}
}

// differsOnServer names the sessions whose report on the server is not the one
// this computer last sent.
func (d *segmentDoctor) differsOnServer() {
	if len(d.differs) > segmentDiagnosisListLimit {
		d.add(SegmentFinding{Code: "server-differs", Problem: true, Sessions: d.differs,
			What: fmt.Sprintf("the reports of %d sessions on the server are not the ones this computer last sent", len(d.differs)),
			Why:  "they were uploaded from another computer, or changed on the server since", Fix: "cxt segments push"})
	} else {
		for _, key := range d.differs {
			d.add(SegmentFinding{Code: "server-differs", Problem: true, Session: ptrKey(key),
				What: fmt.Sprintf("the report of %s on the server (revision %d) is not the one this computer last sent", sessionKeyName(key), d.listed[key].Revision),
				Why:  "it was uploaded from another computer, or changed on the server since", Fix: "cxt segments push " + sessionKeyName(key)})
		}
	}
}

// absentOnServer names the sessions of this computer the server does not have.
func (d *segmentDoctor) absentOnServer() {
	if len(d.absent) > segmentDiagnosisListLimit {
		why := "they are uploaded only on request"
		if d.in.Collector != nil && d.in.Collector.EnabledAt != "" {
			why = "sessions recorded before automatic reading began here (" + d.in.Collector.EnabledAt + ") are uploaded only on request"
		}
		d.add(SegmentFinding{Code: "not-on-server", Problem: true, Sessions: d.absent, What: fmt.Sprintf("%d sessions the tools recorded for this repository on this computer are not on the server", len(d.absent)),
			Why: why, Fix: "cxt segments push"})
	} else {
		for _, key := range d.absent {
			why, fix := "the collector uploads only sessions recorded since it first ran here, and only while it works", "cxt segments push "+sessionKeyName(key)
			if line, ok := lastReportLine(d.kept[key].Log); ok && line.Report == SegmentPushRefused && line.Reason != "" {
				// Another upload meets the same refusal, but for a part the
				// server no longer holds, which the next upload sends again.
				why = "the server refused its last upload from this computer: " + line.Reason
				if line.Refusal == RefusedOnTheWay {
					why = "its last upload from this computer did not reach the server: " + line.Reason
				} else if !strings.Contains(line.Reason, "content_not_held") {
					why, fix = why+"; another upload meets the same refusal", ""
				}
			}
			if line, until, paused := RefusalPause(d.kept[key].Log, d.in.Now); paused {
				why, fix = why+"; "+pausedWhy(line, until), "cxt segments push "+sessionKeyName(key)
			}
			d.add(SegmentFinding{Code: "not-on-server", Problem: true, Session: ptrKey(key), What: sessionKeyName(key) + " is not on the server", Why: why, Fix: fix})
		}
	}
}

// pausedUploads names the sessions the server holds an earlier report of, whose
// newer report it refused: the collector sends nothing of them for now.
func (d *segmentDoctor) pausedUploads() {
	for _, key := range d.keys {
		if _, there := d.listed[key]; !there {
			continue
		}
		if line, until, paused := RefusalPause(d.kept[key].Log, d.in.Now); paused {
			refused := " and refused the last upload from this computer: "
			if line.Refusal == RefusedOnTheWay {
				refused = "; the last upload from this computer did not reach it: "
			}
			d.add(SegmentFinding{Code: "upload-paused", Problem: true, Session: ptrKey(key),
				What: "the server keeps an earlier report of " + sessionKeyName(key) + refused + line.Reason,
				Why:  pausedWhy(line, until), Fix: "cxt segments push " + sessionKeyName(key)})
		}
	}
}

// withoutCopy says how many sessions on the server have no copy here.
func (d *segmentDoctor) withoutCopy() {
	if d.noCopy > 0 {
		d.add(SegmentFinding{Code: "no-copy", What: fmt.Sprintf("no copy is kept under .cxt/sessions for %d sessions that are on the server", d.noCopy),
			Why: "they were uploaded before copies were kept, or from another folder", Fix: "cxt segments push"})
	}
}

// onlyInCopy names the sessions this computer can only send from a copy.
func (d *segmentDoctor) onlyInCopy() {
	for key, listing := range d.kept {
		if _, held := d.local[key]; held {
			continue
		}
		if _, there := d.listed[key]; there {
			continue
		}
		if _, gone := d.removed[key]; gone || !listing.ReportKept {
			continue
		}
		d.add(SegmentFinding{Code: "only-in-copy", Problem: true, Session: ptrKey(key),
			What: sessionKeyName(key) + " is neither on the server nor among the tools' records; only the copy under .cxt/sessions is left",
			Why:  "the tool removed its files and the server no longer holds the session", Fix: "cxt segments resend " + sessionKeyName(key)})
	}
}

// pausedWhy says what the collector does with a session after its report was
// refused for a reason another upload meets again.
func pausedWhy(line SessionUploadLogEntry, until time.Time) string {
	push := "once the cause is fixed (the session's owner, its size, or the server's limit), a push by hand sends it at once"
	if line.Refusal == RefusedOnTheWay {
		push = "a push by hand tries again at once"
	}
	return "the collector uploads nothing more of it, so that no conversation document goes up that no report names, until " + until.UTC().Format(time.RFC3339) +
		" or a newer cxt; " + push
}

func ptrKey(key SessionUploadKey) *SessionUploadKey { return &key }

// SeenOnRemote says whether the server has seen a commit of a session on
// GitHub, as its session list says: the commit itself, or a copy of it there
// with the same author time, author and subject.
func SeenOnRemote(onRemote *bool, copies []string) bool {
	return (onRemote != nil && *onRemote) || len(copies) > 0
}

// convertedOnServer says whether the report the server holds of a session
// differs from the one this computer last sent only by the server's
// conversion of the documents it named in the earlier manifest-root format.
// The server converts each such document in a write of its own, which
// raises the report's revision by one and names the converted document
// instead: so the copy names k root documents, and the server's revision is
// the one it answered for the report last sent, plus k. That is inferred, not
// proven, and nothing is read or hashed for it. A report that changed in any
// other way since has its revision raised once more and stays server-differs.
func convertedOnServer(copyOf SessionUploadListing, server AnchoredSessionListed) bool {
	if copyOf.RootParts == 0 {
		return false
	}
	for index := len(copyOf.Log) - 1; index >= 0; index-- {
		if entry := copyOf.Log[index]; entry.ServerHash != "" {
			return entry.Revision > 0 && server.Revision == entry.Revision+int64(copyOf.RootParts)
		}
	}
	return false
}

// lastReportLine is the newest log line that says what happened to a report.
func lastReportLine(log []SessionUploadLogEntry) (SessionUploadLogEntry, bool) {
	for index := len(log) - 1; index >= 0; index-- {
		if log[index].Report != "" {
			return log[index], true
		}
	}
	return SessionUploadLogEntry{}, false
}

// lastServerHash is the hash the server answered for the report of the
// newest log line that sent one.
func lastServerHash(log []SessionUploadLogEntry) ContentHash {
	for index := len(log) - 1; index >= 0; index-- {
		if log[index].ServerHash != "" {
			return log[index].ServerHash
		}
	}
	return ""
}
