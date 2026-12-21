package domain

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A collector is the program of cxt that uploads sessions from one computer
// without being asked. What it tells the server about itself answers one
// question about a push that came without a session: was it made on a
// computer where cxt does not run, or on one where cxt runs and failed.
//
// Git records in a clone each push the clone made. A collector reports those
// pushes, so a push some collector named was made where cxt runs. A push no
// collector names waits for the collectors that were heard from in the
// CollectorRecentFor before it and not since: one of them may still name it.
// It waits at most the repository's wait period (PushOriginWait), and not for
// a collector someone stopped waiting for. After that it is taken to have come
// without a session, and the collectors that stayed silent are named with it.

const (
	// CollectorPushLimit bounds the pushes of one report.
	CollectorPushLimit = 200
	// CollectorErrorLimit bounds what a collector says went wrong, in bytes.
	CollectorErrorLimit   = 512
	collectorVersionLimit = 64
	// CollectorRecentFor is how long before a push a collector must have
	// been heard from for the push to wait for it. A computer that said
	// nothing for longer is not waited for.
	CollectorRecentFor = 7 * 24 * time.Hour
	// DefaultPushOriginWaitDays is how many days a push waits for its
	// collectors in a repository that did not choose; MaxPushOriginWaitDays
	// is the longest a repository may choose. 0 does not wait at all.
	DefaultPushOriginWaitDays = 3
	MaxPushOriginWaitDays     = 30
	// ShortLivedCollectorKeptFor is how long the collector of a short-lived
	// computer, such as a cloud session, is kept after it was last heard
	// from. Such a computer is gone long before; a week of it is all a push
	// waits for anyway.
	ShortLivedCollectorKeptFor = 30 * 24 * time.Hour
	// CollectorNameLimit bounds the name a member gives a collector, in bytes.
	CollectorNameLimit = 80
	// PushOriginLimit bounds the pushes one answer says the origin of.
	PushOriginLimit = 500
)

// CollectorPush is a push as the clone recorded it. At is the clone's own
// clock, in seconds.
type CollectorPush struct {
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
	At     int64  `json:"at"`
}

// CloudProviderClaude names Claude Code on the web, the one kind of cloud
// session a collector runs in that the server knows.
const CloudProviderClaude = "claude"

var collectorCloudSessionID = regexp.MustCompile(`^cse_[A-Za-z0-9]{1,64}$`)

// cloudCollectorPrefix starts the key of a cloud session's collector. A
// machine label never starts so: a host name has no colon.
const cloudCollectorPrefix = "cloud-session:"

// CollectorCloudSession is the cloud session a collector runs in. A cloud
// session runs on a computer of its own that goes away with it, and every
// such computer is called the same, so the collector is told apart by its
// session. ID is the session's identifier in its environment ("cse_..."),
// Transcript the identifier its conversation is uploaded under, when known.
type CollectorCloudSession struct {
	Provider   string `json:"provider"`
	ID         string `json:"id"`
	Transcript string `json:"transcript,omitempty"`
}

func (c *CollectorCloudSession) valid() bool {
	return c == nil || (c.Provider == CloudProviderClaude && collectorCloudSessionID.MatchString(c.ID) &&
		(c.Transcript == "" || ValidAnchoredSessionKey(ProviderClaude, c.Transcript)))
}

// key is what the collector is stored under, in place of a machine label.
func (c CollectorCloudSession) key() string { return cloudCollectorPrefix + c.Provider + ":" + c.ID }

// Short is the part of the session's identifier a reader is shown.
func (c CollectorCloudSession) Short() string {
	id := strings.TrimPrefix(c.ID, "cse_")
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

// CollectorReport is what a collector sends: the newest pushes of its clone,
// and what went wrong in its run, empty when nothing did. A collector in a
// cloud session names the session, and says that its computer is short-lived.
type CollectorReport struct {
	Machine    string                 `json:"machine,omitempty"`
	Version    string                 `json:"cxt_version,omitempty"`
	RunError   string                 `json:"run_error,omitempty"`
	Cloud      *CollectorCloudSession `json:"cloud_session,omitempty"`
	ShortLived bool                   `json:"short_lived,omitempty"`
	Pushes     []CollectorPush        `json:"pushes"`
}

func collectorInvalid(what string) error {
	return fmt.Errorf("%w: collector report: %s", ErrValidation, what)
}

// Validate checks a report a CLI sent.
func (r CollectorReport) Validate() error {
	if !anchoredText(r.Machine, anchoredNameLimit, false) || strings.HasPrefix(r.Machine, cloudCollectorPrefix) {
		return collectorInvalid("machine label is not plain text")
	}
	if !r.Cloud.valid() {
		return collectorInvalid("cloud session is not one the server knows")
	}
	if !anchoredText(r.Version, collectorVersionLimit, false) || !anchoredText(r.RunError, CollectorErrorLimit, false) {
		return collectorInvalid("version or error is not plain text")
	}
	if len(r.Pushes) > CollectorPushLimit {
		return collectorInvalid("too many pushes")
	}
	for _, push := range r.Pushes {
		if (RemoteBranch{Name: push.Branch, SHA: push.SHA}).Validate() != nil || push.At <= 0 {
			return collectorInvalid("a push needs its branch, its commit and its time")
		}
	}
	return nil
}

// ReportedCollector is the last thing one collector said. A member's
// collectors are told apart by Machine: the machine's label, or for a
// collector in a cloud session a key made of the session. StoppedAt is set
// when someone stopped waiting for the collector in the repository; the
// collector's next report clears it.
type ReportedCollector struct {
	Account    string                 `json:"account"`
	Machine    string                 `json:"machine,omitempty"`
	Version    string                 `json:"cxt_version,omitempty"`
	RunError   string                 `json:"run_error,omitempty"`
	HeardAt    time.Time              `json:"heard_at"`
	Cloud      *CollectorCloudSession `json:"cloud_session,omitempty"`
	ShortLived bool                   `json:"short_lived,omitempty"`
	StoppedAt  *time.Time             `json:"stopped_at,omitempty"`
	StoppedBy  string                 `json:"stopped_by,omitempty"`
}

// Validate checks a collector before it is stored.
func (c ReportedCollector) Validate() error {
	machine := c.Machine
	if c.Cloud != nil {
		if machine != c.Cloud.key() {
			return fmt.Errorf("%w: stored collector", ErrValidation)
		}
		machine = ""
	}
	if !anchoredText(c.Account, anchoredNameLimit, true) || c.HeardAt.IsZero() ||
		(CollectorReport{Machine: machine, Version: c.Version, RunError: c.RunError, Cloud: c.Cloud}).Validate() != nil ||
		(c.StoppedAt == nil) != (c.StoppedBy == "") || (c.StoppedBy != "" && !anchoredText(c.StoppedBy, anchoredNameLimit, true)) {
		return fmt.Errorf("%w: stored collector", ErrValidation)
	}
	return nil
}

// Forgotten reports whether the collector is one of a short-lived computer
// not heard from for ShortLivedCollectorKeptFor before now: the server
// deletes it.
func (c ReportedCollector) Forgotten(now time.Time) bool {
	return c.ShortLived && now.Sub(c.HeardAt) > ShortLivedCollectorKeptFor
}

// ID is the ID the collector is told by to readers (ComputerNames.CollectorID).
func (c ReportedCollector) ID(computers ComputerNames) string {
	return computers.CollectorID(c.Account, c.Machine)
}

// ValidCollectorID reports whether id has the form ComputerNames.CollectorID
// gives.
func ValidCollectorID(id string) bool {
	if len(id) != 20 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

// ValidPushOriginWaitDays reports whether days is a wait period a repository
// may choose.
func ValidPushOriginWaitDays(days int) bool { return days >= 0 && days <= MaxPushOriginWaitDays }

// CollectorName is the name a member gave one of their collectors. It is the
// member's own, and holds in every repository the collector reports to.
type CollectorName struct {
	Account string `json:"account"`
	Machine string `json:"machine"`
	Name    string `json:"name"`
}

// ValidCollectorName reports whether name is one a member may give a
// collector: one line of plain text. The empty name removes the name.
func ValidCollectorName(name string) bool {
	return anchoredText(name, CollectorNameLimit, false)
}

// ClaimedPush is a push a collector said its clone made. Clean is true once
// a run of that collector ended well after the push: whatever session there
// was of it has been uploaded since.
type ClaimedPush struct {
	Branch    string    `json:"branch"`
	SHA       string    `json:"sha"`
	Account   string    `json:"account"`
	Machine   string    `json:"machine,omitempty"`
	PushedAt  time.Time `json:"pushed_at"`
	ClaimedAt time.Time `json:"claimed_at"`
	Clean     bool      `json:"clean"`
}

// Validate checks a claimed push before it is stored.
func (p ClaimedPush) Validate() error {
	if (RemoteBranch{Name: p.Branch, SHA: p.SHA}).Validate() != nil || !anchoredText(p.Account, anchoredNameLimit, true) ||
		!anchoredText(p.Machine, anchoredNameLimit, false) || p.PushedAt.IsZero() || p.ClaimedAt.IsZero() {
		return fmt.Errorf("%w: claimed push", ErrValidation)
	}
	return nil
}

// Heard turns a report an account sent at a moment into what is stored of
// it: the collector as it is now, and the pushes it claims. A clone that
// pushed the same commit to the same branch more than once claims it once, at
// the earliest of those times.
func (r CollectorReport) Heard(account string, at time.Time) (ReportedCollector, []ClaimedPush) {
	at = at.UTC()
	machine := r.Machine
	var cloud *CollectorCloudSession
	if r.Cloud != nil {
		copied := *r.Cloud
		cloud, machine = &copied, copied.key()
	}
	collector := ReportedCollector{Account: account, Machine: machine, Version: r.Version, RunError: r.RunError, HeardAt: at,
		Cloud: cloud, ShortLived: r.ShortLived || cloud != nil}
	claims := make([]ClaimedPush, 0, len(r.Pushes))
	named := make(map[[2]string]int, len(r.Pushes))
	for _, push := range r.Pushes {
		pushed := time.Unix(push.At, 0).UTC()
		if index, again := named[[2]string{push.Branch, push.SHA}]; again {
			if pushed.Before(claims[index].PushedAt) {
				claims[index].PushedAt = pushed
			}
			continue
		}
		named[[2]string{push.Branch, push.SHA}] = len(claims)
		claims = append(claims, ClaimedPush{Branch: push.Branch, SHA: push.SHA, Account: account, Machine: machine,
			PushedAt: pushed, ClaimedAt: at, Clean: r.RunError == ""})
	}
	return collector, claims
}

// MergeClaimedPush is the one rule for a push that is claimed again. Who
// claimed it first, and when, stays. It becomes clean when the later claim is
// clean, and never the other way round.
func MergeClaimedPush(stored, later ClaimedPush) ClaimedPush {
	stored.Clean = stored.Clean || later.Clean
	return stored
}

// PushOriginState says where a push came from, as far as the server knows.
type PushOriginState string

const (
	// PushByCollector: a computer where cxt runs made the push, and its
	// collector has ended a run well since.
	PushByCollector PushOriginState = "cxt"
	// PushByFailingCollector: a computer where cxt runs made the push, and
	// its collector has reported only failed runs since.
	PushByFailingCollector PushOriginState = "cxt_error"
	// PushWithoutCollector: no collector claims the push, and none is waited
	// for any more. Silent names the collectors that were heard from in the
	// week before the push and have not been since: the push may still have
	// come from one of them, whose cxt did not report.
	PushWithoutCollector PushOriginState = "no_cxt"
	// PushOriginNotKnown: no collector claims the push yet, and it still
	// waits for the collectors in Waiting, until WaitUntil.
	PushOriginNotKnown PushOriginState = "unknown"
)

// PushOrigin is one push and where it came from. Collector, Waiting and
// Silent are positions in the list of collectors the origins were computed
// with.
type PushOrigin struct {
	Branch string          `json:"branch"`
	SHA    string          `json:"sha"`
	At     time.Time       `json:"at"`
	State  PushOriginState `json:"state"`
	// Collector is the collector that claimed the push.
	Collector *int       `json:"collector,omitempty"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
	// Waiting names the collectors the push still waits for, and WaitUntil
	// when it stops waiting for them.
	Waiting   []int      `json:"waiting,omitempty"`
	WaitUntil *time.Time `json:"wait_until,omitempty"`
	// Silent names, for a push no collector claimed, the collectors it
	// waited for or would have, that have not been heard from since.
	Silent []int `json:"silent,omitempty"`
}

// PushOriginWait is how long an unclaimed push seen at pushed waits, in a
// repository whose wait period is days.
func PushOriginWait(pushed time.Time, days int) time.Time {
	return pushed.UTC().Add(time.Duration(days) * 24 * time.Hour)
}

// PushOrigins says where the pushes came from: the pushes collectors claimed
// and the pushes the server saw on the Git host, each once, the newest first.
// A claimed push is dated by the clone that made it, another one by the
// moment the server saw it. waitDays is the repository's wait period.
func PushOrigins(seen []RemoteBranchPush, claims []ClaimedPush, collectors []ReportedCollector, waitDays int, now time.Time) []PushOrigin {
	type key struct{ branch, sha string }
	type owner struct{ account, machine string }
	position := make(map[owner]int, len(collectors))
	for index, collector := range collectors {
		position[owner{collector.Account, collector.Machine}] = index
	}
	origins := make([]PushOrigin, 0, len(seen)+len(claims))
	claimed := make(map[key]struct{}, len(claims))
	for _, claim := range claims {
		if _, twice := claimed[key{claim.Branch, claim.SHA}]; twice {
			continue
		}
		claimed[key{claim.Branch, claim.SHA}] = struct{}{}
		at := claim.ClaimedAt.UTC()
		origin := PushOrigin{Branch: claim.Branch, SHA: claim.SHA, At: claim.PushedAt.UTC(), State: PushByFailingCollector, ClaimedAt: &at}
		if claim.Clean {
			origin.State = PushByCollector
		}
		if index, known := position[owner{claim.Account, claim.Machine}]; known {
			origin.Collector = &index
		}
		origins = append(origins, origin)
	}
	for _, push := range seen {
		if _, done := claimed[key{push.Branch, push.SHA}]; done {
			continue
		}
		claimed[key{push.Branch, push.SHA}] = struct{}{}
		origins = append(origins, unclaimedPushOrigin(push, collectors, waitDays, now))
	}
	sort.SliceStable(origins, func(left, right int) bool { return origins[left].At.After(origins[right].At) })
	if len(origins) > PushOriginLimit {
		origins = origins[:PushOriginLimit]
	}
	return origins
}

// unclaimedPushOrigin is where a push no collector claimed came from. It
// waits for each collector heard from in the CollectorRecentFor before it
// and not since, unless someone stopped waiting for that collector, for
// waitDays after it was seen.
func unclaimedPushOrigin(push RemoteBranchPush, collectors []ReportedCollector, waitDays int, now time.Time) PushOrigin {
	pushed := push.SeenAt.UTC()
	origin := PushOrigin{Branch: push.Branch, SHA: push.SHA, At: pushed, State: PushWithoutCollector}
	var waiting []int
	for index, collector := range collectors {
		if collector.HeardAt.After(pushed) || pushed.Sub(collector.HeardAt) > CollectorRecentFor || collector.Forgotten(now) {
			continue
		}
		origin.Silent = append(origin.Silent, index)
		if collector.StoppedAt == nil {
			waiting = append(waiting, index)
		}
	}
	until := PushOriginWait(pushed, waitDays)
	if len(waiting) > 0 && now.Before(until) {
		origin.State, origin.Waiting, origin.WaitUntil, origin.Silent = PushOriginNotKnown, waiting, &until, nil
	}
	return origin
}

// NamedCollectors keeps of the collectors those a reader is told of: the ones
// the origins name, as the claimer, waited for or silent, and the reader's own
// that are not forgotten, so that a member whose collector fails is told. The
// positions in the origins are moved to the kept list. A repository whose
// cloud sessions each left a collector is not read whole by every reader.
func NamedCollectors(origins []PushOrigin, collectors []ReportedCollector, reader string, now time.Time) ([]ReportedCollector, []PushOrigin) {
	keep := make([]bool, len(collectors))
	for _, origin := range origins {
		if origin.Collector != nil && *origin.Collector < len(keep) {
			keep[*origin.Collector] = true
		}
		for _, index := range append(append([]int{}, origin.Waiting...), origin.Silent...) {
			if index < len(keep) {
				keep[index] = true
			}
		}
	}
	moved := make([]int, len(collectors))
	kept := make([]ReportedCollector, 0, len(collectors))
	for index, collector := range collectors {
		moved[index] = -1
		if keep[index] || (reader != "" && collector.Account == reader && !collector.Forgotten(now)) {
			moved[index] = len(kept)
			kept = append(kept, collector)
		}
	}
	remap := func(positions []int) []int {
		if positions == nil {
			return nil
		}
		out := make([]int, 0, len(positions))
		for _, index := range positions {
			if index < len(moved) && moved[index] >= 0 {
				out = append(out, moved[index])
			}
		}
		return out
	}
	told := make([]PushOrigin, len(origins))
	for position, origin := range origins {
		if origin.Collector != nil {
			index := moved[*origin.Collector]
			origin.Collector = &index
		}
		origin.Waiting, origin.Silent = remap(origin.Waiting), remap(origin.Silent)
		told[position] = origin
	}
	return kept, told
}

// Label is how an audit entry names a collector: its cloud session's
// short identifier, or that it runs on a computer. The computer's name is not
// written: an audit entry is read by others, and is not changed when the
// collector's account later hides its computers' names.
func (c ReportedCollector) Label() string {
	if c.Cloud != nil {
		return "cloud session " + c.Cloud.Short()
	}
	return "a computer"
}

// PushCollector is a collector as a reader of the repository is told of it.
// What went wrong in its run is told to the member whose collector it is, and
// to nobody else. A reader who is not signed in is told neither whose it is,
// nor on which machine, nor what it is called.
//
// The collector is named, by whoever shows it, by the first of: Name, the
// name its member gave it; the title of Session, the cloud session it runs
// in, as the reader's list of sessions shows it; Machine, what the reader is
// told of its computer (ComputerNames.Label: its name, or a hidden computer
// shown with By), or for a collector in a cloud session "Cloud session" and
// Cloud.
type PushCollector struct {
	ID string `json:"id,omitempty"`
	By string `json:"by,omitempty"`
	// ByName is the name By's profile shows, given with By.
	ByName  string    `json:"by_name,omitempty"`
	Name    string    `json:"name,omitempty"`
	Machine string    `json:"machine,omitempty"`
	Version string    `json:"cxt_version,omitempty"`
	HeardAt time.Time `json:"heard_at"`
	// Cloud is the short identifier of the cloud session the collector runs
	// in; Session is that session as uploaded in the repository, given only
	// when the reader may read it.
	Cloud      string                `json:"cloud,omitempty"`
	Session    *PushCollectorSession `json:"session,omitempty"`
	ShortLived bool                  `json:"short_lived,omitempty"`
	// Stopped is set while nobody waits for the collector in the repository.
	Stopped  bool   `json:"stopped,omitempty"`
	Failing  bool   `json:"failing"`
	RunError string `json:"run_error,omitempty"`
	Own      bool   `json:"own"`
}

// PushCollectorSession names an uploaded session.
type PushCollectorSession struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
}

// PushOriginView is what the Sessions tab reads: the collectors of the
// repository, where its newest pushes came from, and how many days an
// unclaimed push waits for its collectors.
type PushOriginView struct {
	Collectors []PushCollector `json:"collectors"`
	Pushes     []PushOrigin    `json:"pushes"`
	WaitDays   int             `json:"wait_days"`
}

// PushCollectors turns the stored collectors into what one reader is told.
// computers says who reads (empty for a reader who is not signed in) and what
// that reader is told of each account's computers; handles holds the public
// handle of each account that has one, shown the name its profile shows, and
// names the name each member gave a collector, by its ID.
func PushCollectors(collectors []ReportedCollector, computers ComputerNames, handles, shown map[string]string, names map[string]string) []PushCollector {
	reader := computers.Reader
	told := make([]PushCollector, 0, len(collectors))
	for _, collector := range collectors {
		entry := PushCollector{HeardAt: collector.HeardAt.UTC(), Failing: collector.RunError != "", ShortLived: collector.ShortLived,
			Stopped: collector.StoppedAt != nil}
		if reader != "" {
			id := collector.ID(computers)
			entry.ID, entry.By, entry.ByName, entry.Version = id, handles[collector.Account], shown[collector.Account], collector.Version
			if id != "" {
				entry.Name = names[id]
			}
			if collector.Cloud != nil {
				entry.Cloud = collector.Cloud.Short()
			} else {
				entry.Machine = computers.Label(collector.Account, collector.Machine)
			}
			if entry.Own = reader == collector.Account; entry.Own {
				entry.RunError = collector.RunError
			}
		}
		told = append(told, entry)
	}
	return told
}
