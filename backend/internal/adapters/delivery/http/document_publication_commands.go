package http

import (
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

func (server *Server) SetDocumentPublicationCommands(commands inbound.DocumentPublicationCommands) error {
	if isNil(commands) {
		return fmt.Errorf("%w: document publication commands are required", domain.ErrValidation)
	}
	server.documentPublications = commands
	return nil
}
