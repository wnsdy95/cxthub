package domain

import (
	"regexp"
	"strings"
)

// SessionOrigin is the kind of place a part of a session was worked in.
type SessionOrigin string

const (
	// SessionOriginCloud is a Claude Code session on the web, run in a cloud
	// container.
	SessionOriginCloud SessionOrigin = "cloud"
	// SessionOriginLocal is Claude Code on a computer of the user's: the
	// terminal, the desktop app or an editor.
	SessionOriginLocal SessionOrigin = "local"
	// SessionOriginCodex is a Codex session.
	SessionOriginCodex SessionOrigin = "codex"
	// SessionOriginUnknown is a part whose records do not say where it was
	// worked.
	SessionOriginUnknown SessionOrigin = "unknown"
)

// SessionOriginOf says where a range of a session was worked from what its
// records say. A Codex session is Codex. A Claude Code range is where its
// last record that says so was written, the record nearest the commit it
// ends at; a range none of whose records says is unknown. Nothing is guessed.
func SessionOriginOf(provider ProviderKind, records []SessionOrigin) SessionOrigin {
	if provider == ProviderCodex {
		return SessionOriginCodex
	}
	for index := len(records) - 1; index >= 0; index-- {
		if records[index] == SessionOriginCloud || records[index] == SessionOriginLocal {
			return records[index]
		}
	}
	return SessionOriginUnknown
}

// cloudSessionLink is the address of a Claude Code session on the web.
var cloudSessionLink = regexp.MustCompile(`^https://claude\.ai/code/session_[A-Za-z0-9]{1,64}$`)

// CloudSessionLink checks a link to a Claude Code session on the web and
// answers it, or "" when it is not one. Nothing else is ever sent as one.
func CloudSessionLink(link string) string {
	link = strings.TrimSpace(link)
	if !cloudSessionLink.MatchString(link) {
		return ""
	}
	return link
}

// CommitSessionLink reads the Claude-Session trailers of a commit, as Git
// gave them separated by \x1e, and answers the one cloud session they name.
// Trailers that name more than one session, or none, name none.
func CommitSessionLink(trailers string) string {
	found := ""
	for _, value := range strings.Split(trailers, "\x1e") {
		link := CloudSessionLink(value)
		switch {
		case link == "":
			continue
		case found != "" && found != link:
			return ""
		}
		found = link
	}
	return found
}

// ValidCloudSessionRemoteID reports whether id has the form of the
// identifier a cloud session gives itself in its environment.
func ValidCloudSessionRemoteID(id string) bool { return cloudSessionRemoteID.MatchString(id) }

// CollectorCloudSession is the cloud session a collector runs in, as its
// report names it: the session's identifier in its environment, and the
// identifier its conversation is uploaded under, when known.
type CollectorCloudSession struct {
	Provider   string `json:"provider"`
	ID         string `json:"id"`
	Transcript string `json:"transcript,omitempty"`
}

// CollectorCloud is the cloud session the place names for a collector
// report, nil outside one.
func (p UploadingPlace) CollectorCloud() *CollectorCloudSession {
	if !ValidCloudSessionRemoteID(p.CloudID) {
		return nil
	}
	return &CollectorCloudSession{Provider: CloudProviderClaude, ID: p.CloudID, Transcript: p.SessionID}
}

// CloudSessionLinkFromRemoteID turns the identifier a cloud session gives
// itself in its environment ("cse_" and the session's own identifier) into
// the session's address. Anything else gives "".
func CloudSessionLinkFromRemoteID(id string) string {
	rest, ok := strings.CutPrefix(id, "cse_")
	if !ok {
		return ""
	}
	return CloudSessionLink("https://claude.ai/code/session_" + rest)
}

// cloudSessionRemoteID is the form of the identifier a cloud session gives
// itself in its environment, as the server takes it in a collector report.
var cloudSessionRemoteID = regexp.MustCompile(`^cse_[A-Za-z0-9]{1,64}$`)

// CloudProviderClaude names Claude Code on the web in a collector report.
const CloudProviderClaude = "claude"

// UploadingPlace is what the uploading run knows of where it runs. All of it
// is optional.
type UploadingPlace struct {
	// CloudID is the identifier the cloud session the run is part of gives
	// itself in its environment ("cse_..."). It is read only to be sent in
	// the collector's report, which tells the collector of this short-lived
	// computer apart from those of other cloud sessions.
	CloudID string
	// CloudSession is the address of the cloud session the run is part of,
	// and SessionID that session's identifier on this computer: the
	// records of that session, and of the sessions it spawned, were worked
	// in it.
	CloudSession string
	SessionID    string
	// Computer is the computer's name, set only when the user chose to
	// share it (`cxt config set share_computer_name true`).
	Computer string
}

// AnchoredOrigin is where a segment, or the uncommitted part, was worked.
type AnchoredOrigin struct {
	Kind SessionOrigin `json:"kind"`
	// Session is the address of the cloud session, for a cloud part whose
	// session the uploading run is part of.
	Session string `json:"session,omitempty"`
	// Computer is the name of the computer, for a part worked on the
	// uploading computer, only when its user chose to share it.
	Computer string `json:"computer,omitempty"`
}

// anchoredOrigin is the origin a range of a session is sent with.
func anchoredOrigin(kind SessionOrigin, session, parent string, place UploadingPlace) *AnchoredOrigin {
	if kind == "" {
		return nil
	}
	out := &AnchoredOrigin{Kind: kind}
	switch kind {
	case SessionOriginCloud:
		if place.CloudSession != "" && place.SessionID != "" && (session == place.SessionID || parent == place.SessionID) {
			out.Session = place.CloudSession
		}
	case SessionOriginLocal, SessionOriginCodex:
		// A local or Codex record was written on the computer that reads
		// it; a cloud container's name says nothing of use.
		out.Computer = place.Computer
	}
	return out
}
