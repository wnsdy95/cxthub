package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// WithUsage also sends the token usage of each session's own records after
// its report: per answer of the model, counted once, in 15-minute slots of
// UTC time split at the report's ranges. It is sent pinned to the report the
// server holds, by the server's hash of it. Only a tool whose reader reads
// its usage has any to send; for now that is Claude Code.
//
// Usage never stops a run. When the server does not take it, the run says
// why once, sends no more usage, and goes on with every report. The next run
// tries again, except usage the server refused as it is, which an automatic
// run sends again only once the session or its report changed.
func (s *SegmentUploadService) WithUsage(remote outbound.AnchoredUsageRemote) *SegmentUploadService {
	s.usageRemote = remote
	return s
}

// usageRun is what one run did about token usage.
type usageRun struct {
	out *domain.SegmentPushUsage
	// stopped is set by the first error; nothing more is sent in the run.
	stopped bool
}

// wants reports whether the run would send usage for a session whose records
// it read: the run sends usage, has not stopped sending it, and the tool's
// usage was read.
func (u *usageRun) wants(records domain.SessionRecordRanges) bool {
	return u != nil && !u.stopped && records.Usage != nil
}

// usageStatus is the status a usage upload was answered with, or 0 when no
// answer came.
func usageStatus(err error) int {
	var status statusCodeError
	if errors.As(err, &status) {
		return status.StatusCode()
	}
	return 0
}

// noUsageRoute reports whether the server answered that it has no route for
// token usage. A server from before token usage answers 404 from its router,
// in plain text and with no code. A server that takes usage answers 404 with
// its own code (not_found) only when it holds no such session.
func noUsageRoute(err error) bool {
	return usageStatus(err) == 404 && serverCode(err) == ""
}

// refusedUsage reports whether the server refused these counts as they are,
// so that it would refuse them again for the same report.
func refusedUsage(status int) bool {
	return status == 400 || status == 413 || status == 422
}

// sendUsage sends one session's usage after its report, pinned to bodyHash,
// the server's hash of the report it holds. An automatic run sends it only
// when it differs from what the server last stored for that report, and
// from what the server refused for it. An error stops the usage of the rest
// of the run and is said once in the result; only a cancelled run is
// returned as an error.
func (s *SegmentUploadService) sendUsage(ctx context.Context, repoID string, upload domain.AnchoredSessionUpload, slots []domain.AnchoredUsageSlot, bodyHash domain.ContentHash,
	remembered *domain.CollectorSessionState, automatic bool, run *usageRun, session *domain.SegmentPushSession) error {
	if bodyHash == "" {
		// A server that names no hash for its report cannot be told which
		// report the usage was counted against.
		return nil
	}
	usage := domain.AnchoredSessionUsage{RuleVersion: domain.AnchoredUsageRuleVersion, BodyHash: bodyHash, Slots: slots}
	sent := ""
	if automatic {
		switch sent = domain.Fingerprint(usage); sent {
		case remembered.UsageSent:
			session.Usage = domain.SegmentUsageUnchanged
			run.out.Unchanged++
			return nil
		case remembered.UsageRefused:
			// The server refused these counts for this report in an
			// earlier run, and would again.
			session.Usage = domain.SegmentUsageRefused
			run.out.Refused++
			return nil
		}
	}
	_, err := s.usageRemote.PutAnchoredSessionUsage(ctx, repoID, upload.Provider, upload.SessionID, usage)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err == nil {
		session.Usage = domain.SegmentUsageStored
		run.out.Stored++
		remembered.UsageSent, remembered.UsageRefused = sent, ""
		return nil
	}
	session.Usage = domain.SegmentUsageNotSent
	run.stopped = true
	named := string(upload.Provider) + " " + upload.SessionID
	switch status := usageStatus(err); {
	case noUsageRoute(err):
		run.out.NotSent = "the server does not take token counts yet (it has no such route and answered 404); the reports were sent, and the next run tries the counts again"
	case status == 404:
		// The server holds no such session any more: it was removed since
		// its report was sent, as on the web. What was sent of it is
		// forgotten, so the next run asks which sessions were removed
		// before it sends anything of this one, and the counts of the
		// sessions after it go up then. This run sends no more counts all
		// the same, as after any error: were the server to answer so for
		// every session, the next run would send every report again.
		session.Usage = domain.SegmentUsageNotOnServer
		remembered.Sent, remembered.BodyHash, remembered.UsageSent, remembered.UsageRefused = "", "", "", ""
		run.out.NotSent = fmt.Sprintf("the server holds no report of %s any more, as when the session was removed: %v; the reports were sent, and the next run sends the token counts of the sessions after it", named, err)
	case status == 409:
		// The server holds another report than the one the usage was
		// pinned to, as after `cxt segments resend` replaced it. The next
		// run sends the report again and pins the usage to it.
		remembered.Sent, remembered.BodyHash, remembered.UsageSent, remembered.UsageRefused = "", "", "", ""
		run.out.NotSent = fmt.Sprintf("token counts were not sent for %s and the sessions after it in this run: %v; the reports were sent, and the next run sends this session's report again and then the counts", named, err)
	case refusedUsage(status):
		session.Usage = domain.SegmentUsageRefused
		run.out.Refused++
		if !automatic {
			run.out.NotSent = fmt.Sprintf("the server refused the token counts of %s: %v; the reports were sent, and the counts of the sessions after it were not sent in this run", named, err)
			break
		}
		// The server would refuse these counts for this report again. They
		// are remembered apart from what it stored, so that they do not
		// keep the usage of other sessions from going up, and so that each
		// run says they were refused.
		remembered.UsageRefused = sent
		run.out.NotSent = fmt.Sprintf("the server refused the token counts of %s: %v. They are not sent again until the session or its report changes; the reports were sent, and the next run sends the counts of the sessions after it", named, err)
	default:
		run.out.NotSent = fmt.Sprintf("token counts were not sent for %s and the sessions after it in this run: %v; the reports were sent, and the next run tries the counts again", named, err)
	}
	return nil
}

// PushUsage sends the token usage of sessions whose report the server already
// holds, every session of the repository or the ones keys names, and nothing
// else: no report, no conversation, no summary. It is for the sessions an
// earlier cxt uploaded without their usage. A session's usage is counted from
// this computer's records and pinned to the server's report only when that
// report cuts the same records into the same ranges; a session whose report
// the server holds otherwise is listed, and `cxt segments push` sends both.
func (s *SegmentUploadService) PushUsage(ctx context.Context, cwd string, keys []domain.SessionUploadKey) (domain.SegmentUsageResult, error) {
	result := domain.SegmentUsageResult{Version: 1, Sessions: []domain.SegmentUsageSession{}, Unread: []domain.UnreadSessionRecord{}}
	if s.reports == nil || s.usageRemote == nil || s.repo == nil {
		return result, fmt.Errorf("token count upload unavailable")
	}
	repo, err := s.repo(ctx, cwd)
	if err != nil {
		return result, err
	}
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return result, err
	}
	report, records := domain.BuildSegmentReportWithRecords(inputs)
	plan := domain.BuildAnchoredUploadPlan(report, inputs.Git.Commits, s.subjectMask(ctx, inputs.Git.Root), s.machine, s.place)
	result.Unread = append(result.Unread, report.Unread...)
	var only map[string]bool
	if keys != nil {
		only = make(map[string]bool, len(keys))
		for _, key := range keys {
			only[domain.CollectorSessionKey(key.Provider, key.SessionID)] = true
		}
	}
	held := map[string]bool{}
	for _, upload := range plan.Uploads {
		held[domain.CollectorSessionKey(upload.Provider, upload.SessionID)] = true
	}
	for _, key := range keys {
		if !held[domain.CollectorSessionKey(key.Provider, key.SessionID)] {
			result.NotFound = append(result.NotFound, key)
		}
	}
	// The server is asked once which sessions are yours on it, and only
	// when there is usage to send.
	var yours map[string]domain.AnchoredSessionListed
	for index, upload := range plan.Uploads {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		if only != nil && !only[key] {
			continue
		}
		session := domain.SegmentUsageSession{Provider: upload.Provider, ID: upload.SessionID}
		listed := func(state domain.SegmentUsageState, reason string) {
			session.State, session.Reason = state, reason
			result.Sessions = append(result.Sessions, session)
		}
		slots := records[index].Usage
		if slots == nil {
			result.NotRead++
			listed(domain.SegmentUsageNotRead, "cxt does not read this tool's token counts yet")
			continue
		}
		if yours == nil {
			sessions, err := s.usageRemote.ListAnchoredSessions(ctx, string(repo.ID))
			if err != nil {
				return result, err
			}
			yours = make(map[string]domain.AnchoredSessionListed, len(sessions))
			for _, entry := range sessions {
				if !entry.Shared {
					yours[domain.CollectorSessionKey(entry.Provider, entry.SessionID)] = entry
				}
			}
		}
		notOnServer := "the server holds no report of this session of yours; cxt segments push " + string(upload.Provider) + " " + upload.SessionID + " uploads it with its conversation"
		if _, ok := yours[key]; !ok || !domain.ValidAnchoredSessionID(upload.SessionID) {
			result.NotOnServer++
			listed(domain.SegmentUsageNotOnServer, notOnServer)
			continue
		}
		stored, err := s.usageRemote.GetStoredAnchoredSession(ctx, string(repo.ID), upload.Provider, upload.SessionID)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result, ctxErr
		}
		switch {
		case err != nil && usageStatus(err) == 404:
			result.NotOnServer++
			listed(domain.SegmentUsageNotOnServer, notOnServer)
			continue
		case err != nil:
			result.NotSent = fmt.Sprintf("the report of %s %s could not be read from the server: %v", upload.Provider, upload.SessionID, err)
			return result, nil
		case !stored.Body.SameRanges(upload.Body):
			result.OtherReport++
			listed(domain.SegmentUsageOtherReport, "the report on the server was cut from other records than this computer holds now; cxt segments push "+string(upload.Provider)+" "+upload.SessionID+" sends the report, its conversation and its token counts")
			continue
		}
		usage := domain.AnchoredSessionUsage{RuleVersion: domain.AnchoredUsageRuleVersion, BodyHash: stored.BodyHash, Slots: slots}
		_, err = s.usageRemote.PutAnchoredSessionUsage(ctx, string(repo.ID), upload.Provider, upload.SessionID, usage)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result, ctxErr
		}
		switch status := usageStatus(err); {
		case err == nil:
			session.Slots, session.OutputTokens = len(slots), domain.UsageOutput(slots)
			result.Stored++
			listed(domain.SegmentUsageStored, "")
		case noUsageRoute(err):
			result.NotSent = "the server does not take token counts yet (it has no such route and answered 404)"
			return result, nil
		case status == 404:
			// The session was removed since its report was read.
			result.NotOnServer++
			listed(domain.SegmentUsageNotOnServer, notOnServer)
		case status == 409 || status == 413 || status == 422:
			// This session's counts only; the others can still be stored.
			result.Refused++
			listed(domain.SegmentUsageRefused, err.Error())
		default:
			result.NotSent = fmt.Sprintf("token counts were not sent for %s %s and the sessions after it: %v", upload.Provider, upload.SessionID, err)
			return result, nil
		}
	}
	return result, nil
}
