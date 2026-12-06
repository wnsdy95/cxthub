package app

import (
	"context"
	"fmt"
	"html"
	"log"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// auditSinkMailHourly is the most suspension e-mails one person gets in an
// hour, across enterprises; the same cap as the setting change e-mails.
const auditSinkMailHourly = domain.SettingChangeRecipientHourly

// auditSinkMailLimiter counts, per recipient and in this process, the
// suspension e-mails of the last hour. A suspension needs a week of failures,
// so the cap only matters to a person who owns many enterprises.
type auditSinkMailLimiter struct {
	mu   sync.Mutex
	sent map[string][]time.Time
}

func (l *auditSinkMailLimiter) allow(userID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[string][]time.Time{}
	}
	recent := slices.DeleteFunc(l.sent[userID], func(at time.Time) bool { return !at.After(now.Add(-time.Hour)) })
	if len(recent) >= auditSinkMailHourly {
		l.sent[userID] = recent
		return false
	}
	l.sent[userID] = append(recent, now)
	return true
}

// auditSinkRecipients are the enterprise's owners, then its admins, oldest
// member first, at most SettingChangeRecipientLimit of them, that have an
// address that can receive e-mail.
func (s *IdentityService) auditSinkRecipients(ctx context.Context, enterpriseID string) ([]domain.User, error) {
	st, err := s.enterpriseStore()
	if err != nil {
		return nil, err
	}
	members, err := st.ListEnterpriseMembers(ctx, enterpriseID)
	if err != nil {
		return nil, err
	}
	members = slices.DeleteFunc(members, func(m domain.EnterpriseMembership) bool { return !m.Role.AtLeast(domain.EnterpriseAdmin) })
	slices.SortStableFunc(members, func(a, b domain.EnterpriseMembership) int {
		if (a.Role == domain.EnterpriseOwner) != (b.Role == domain.EnterpriseOwner) {
			if a.Role == domain.EnterpriseOwner {
				return -1
			}
			return 1
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		if a.UserID < b.UserID {
			return -1
		}
		if a.UserID > b.UserID {
			return 1
		}
		return 0
	})
	var out []domain.User
	for _, m := range members {
		if len(out) == domain.SettingChangeRecipientLimit {
			break
		}
		user, err := s.repositories.GetUser(ctx, m.UserID)
		if err != nil {
			continue
		}
		address, err := domain.NormalizeInvitationEmail(user.Email)
		if err != nil {
			continue
		}
		user.Email = address
		out = append(out, user)
	}
	return out, nil
}

// notifyAuditSinkSuspended tells the enterprise's owners and admins that its
// audit sink was just suspended. The caller runs it once, on the transition
// from working to suspended, after the suspension is stored; nothing here can
// undo it, and a failure is only logged. The message carries the enterprise's
// name (escaped), the endpoint's host, the time, the error class and the
// settings address: never the path, a header, a key or the endpoint's answer.
func (s *IdentityService) notifyAuditSinkSuspended(ctx context.Context, sink domain.EnterpriseAuditSink, errorClass string, at time.Time) {
	if s.invitationEmail == nil {
		return
	}
	ep := sink.EnterpriseID
	enterprise, recipients, err := func() (domain.Enterprise, []domain.User, error) {
		st, err := s.enterpriseStore()
		if err != nil {
			return domain.Enterprise{}, nil, err
		}
		e, err := st.GetEnterprise(ctx, ep)
		if err != nil {
			return e, nil, err
		}
		r, err := s.auditSinkRecipients(ctx, ep)
		return e, r, err
	}()
	if err != nil {
		log.Printf("audit sink: enterprise %s: the suspension e-mail was not sent: %v", ep, err)
		return
	}
	host := sink.Origin
	if u, err := url.Parse(sink.Origin); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	for _, to := range recipients {
		if !s.auditSinkMail.allow(to.ID, at) {
			continue
		}
		message := s.auditSinkSuspendedMessage(enterprise, host, errorClass, at, to.Email)
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := s.invitationEmail.sender.Send(sendCtx, "audit-sink-suspended/"+ep+"/"+sink.Revision+"/"+domain.HashToken(to.ID), message)
		cancel()
		if err != nil {
			log.Printf("audit sink: enterprise %s: the suspension e-mail to one owner or admin failed", ep)
		}
	}
}

// auditSinkSuspendedMessage writes the e-mail, in English, like the other server e-mail.
// The subject is fixed; the enterprise's name is the only text a person chose.
func (s *IdentityService) auditSinkSuspendedMessage(e domain.Enterprise, host, errorClass string, at time.Time, to string) domain.EmailMessage {
	when := at.UTC().Format(time.RFC3339)
	if errorClass == "" {
		errorClass = "unknown"
	}
	link := s.invitationEmail.baseURL + "/enterprises/" + url.PathEscape(e.Slug) + "?tab=settings"
	text := fmt.Sprintf("The audit log delivery of the enterprise %s stopped at %s. The endpoint %s failed repeatedly for a week (last error: %s), so the sink is suspended and nothing is queued for it. Events stay in the audit log and its export.\n\nTo resume delivery, an enterprise owner saves the audit sink again in the enterprise settings: %s",
		e.Name, when, host, errorClass, link)
	n, h, w, c, l := html.EscapeString(e.Name), html.EscapeString(host), html.EscapeString(when), html.EscapeString(errorClass), html.EscapeString(link)
	body := fmt.Sprintf(`<h1>CXTHub audit sink suspended</h1><p>The audit log delivery of the enterprise <strong>%[1]s</strong> stopped at %[3]s. The endpoint <code>%[2]s</code> failed repeatedly for a week (last error: <code>%[4]s</code>), so the sink is suspended and nothing is queued for it. Events stay in the audit log and its export.</p><p>To resume delivery, an enterprise owner saves the audit sink again in the <a href="%[5]s">enterprise settings</a>.</p>`, n, h, w, c, l)
	return domain.EmailMessage{From: s.invitationEmail.from, To: []string{to}, Subject: "CXTHub audit sink suspended", Text: text, HTML: body}
}
