package http

import (
	"context"
	"io"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// emailEventBodyLimit bounds one delivery; an event is about a kilobyte.
const emailEventBodyLimit = 64 << 10

// resendWebhook receives what became of e-mails. It has no session: the
// signature over the exact body is checked. A delivery that does not verify
// answers 400, and one that could not be kept an error status, so that Resend
// delivers it again. Nothing of the delivery is logged.
func (s *Server) resendWebhook(w http.ResponseWriter, r *http.Request) {
	events, ok := s.id.(interface {
		HandleEmailEvent(context.Context, outbound.EmailEventDelivery) error
	})
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, emailEventBodyLimit))
	if err != nil {
		s.writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "webhook exceeds size limit")
		return
	}
	err = events.HandleEmailEvent(r.Context(), outbound.EmailEventDelivery{
		ID: r.Header.Get("svix-id"), Timestamp: r.Header.Get("svix-timestamp"), Signature: r.Header.Get("svix-signature"), Body: body,
	})
	s.respond(w, map[string]bool{"accepted": err == nil}, err)
}
