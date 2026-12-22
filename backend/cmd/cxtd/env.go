package main

import (
	"github.com/wnsdy95/cxthub/backend/internal/adapters/resend"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
	"os"
	"strings"
)

func loadServerEnv() error { return serverruntime.LoadEnv() }

func configureInvitationEmail(s *app.IdentityService, addr, publicURL string) error {
	key := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if key == "" {
		return nil
	}
	from := strings.TrimSpace(os.Getenv("RESEND_FROM"))
	if from == "" {
		from = "CXTHub <noreply@mail.cxthub.io>"
	}
	origin := strings.TrimSpace(os.Getenv("CXT_WEB_URL"))
	if origin == "" {
		origin = publicURL
		if isLoopback(addr) {
			origin = "http://localhost:5173"
		}
	}
	return s.ConfigureInvitationEmail(resend.New(key), from, origin)
}

// configureEmailEvents takes the signing secret of Resend's webhook. Without
// one the route answers 404; one that cannot be right stops the start, because
// every delivery would be refused unnoticed.
func configureEmailEvents(s *app.IdentityService) error {
	secret := strings.TrimSpace(os.Getenv("RESEND_WEBHOOK_SECRET"))
	if secret == "" {
		return nil
	}
	webhook, err := resend.NewWebhook(secret)
	if err != nil {
		return err
	}
	return s.ConfigureEmailEvents(webhook)
}
