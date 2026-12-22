package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/emailtemplate"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// invitationEmailDaily is the most invitation e-mails one account causes in
// 24 hours, because an invitation writes to a stranger in our name. Beyond it
// the invitation is made without an e-mail, and the inviter copies its link.
const invitationEmailDaily = 20

type invitationEmailConfig struct {
	sender        outbound.InvitationMailer
	from, baseURL string
	templates     *emailtemplate.Set
}

// ConfigureInvitationEmail is startup-only. No credentials enter persisted jobs.
func (s *IdentityService) ConfigureInvitationEmail(sender outbound.InvitationMailer, from, baseURL string) error {
	if sender == nil {
		return fmt.Errorf("invitation email sender is required")
	}
	if _, ok := s.repositories.(outbound.InvitationEmailStore); !ok {
		return fmt.Errorf("invitation email storage unavailable")
	}
	if _, err := mail.ParseAddress(from); err != nil || strings.ContainsAny(from, "\r\n") {
		return fmt.Errorf("invalid RESEND_FROM address")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("CXT_WEB_URL must be a web origin")
	}
	loopback := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return fmt.Errorf("CXT_WEB_URL requires HTTPS except on loopback")
	}
	s.invitationEmail = &invitationEmailConfig{sender: sender, from: from, baseURL: strings.TrimRight(baseURL, "/")}
	return s.ConfigureEmailContact(DefaultEmailContact)
}

func (s *IdentityService) enqueueInvitationEmail(ctx context.Context, i domain.CollaborationInvite) error {
	if s.invitationEmail == nil {
		return nil
	}
	counter, ok := s.repositories.(outbound.InvitationEmailCounter)
	if !ok {
		return fmt.Errorf("invitation email storage unavailable")
	}
	if queued, err := counter.CountInvitationEmails(ctx, i.CreatedBy, i.CreatedAt.Add(-24*time.Hour)); err != nil || queued >= invitationEmailDaily {
		return err
	}
	view, err := s.invitationView(ctx, i)
	if err != nil {
		return err
	}
	name := "invitation"
	values := map[string]string{
		"a_kind": spaceKindWords(i.Kind), "space": view.SpaceName, "role": capitalized(string(i.Role)),
		"email": i.Email, "expires": emailTime(i.ExpiresAt), "id": i.ID,
	}
	// By the handle: a display name is free text, and could be ours.
	inviter, err := s.repositories.GetUser(ctx, i.CreatedBy)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if err == nil && inviter.Username != "" {
		values["inviter"] = inviter.Username
	} else {
		name = "invitation-no-inviter"
	}
	message, err := s.emailMessage(name, i.Email, values)
	if err != nil {
		return err
	}
	return s.repositories.(outbound.InvitationEmailStore).PutInvitationEmail(ctx, domain.InvitationEmail{InvitationID: i.ID, EmailDelivery: domain.EmailDelivery{State: "queued", NextAttempt: i.CreatedAt}, Message: message})
}
