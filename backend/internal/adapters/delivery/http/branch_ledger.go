package http

import (
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// branchRegistrationBodyLimit bounds a report of branch IDs.
const branchRegistrationBodyLimit = 1 << 20

func (s *Server) branchLedger(w http.ResponseWriter) (inbound.BranchLedger, bool) {
	service, ok := s.b.(inbound.BranchLedger)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "branch_ledger_unavailable", "branch ledger service unavailable")
	}
	return service, ok
}

// putBranchIDs registers the IDs a member's CLI keeps for branches that are
// on the remote. The registering account is the signed-in one.
func (s *Server) putBranchIDs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Branches []domain.BranchRegistration `json:"branches"`
	}
	if !s.decodeSingleJSON(w, r, branchRegistrationBodyLimit, &body) {
		return
	}
	if body.Branches == nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "branches is required")
		return
	}
	service, ok := s.branchLedger(w)
	if !ok {
		return
	}
	results, err := service.RegisterBranchIDs(r.Context(), s.repoID(r), body.Branches)
	if err != nil {
		s.respond(w, nil, err)
		return
	}
	s.respond(w, struct {
		Branches []domain.BranchRegistrationResult `json:"branches"`
	}{Branches: results}, nil)
}

func (s *Server) listBranchLifetimes(w http.ResponseWriter, r *http.Request) {
	service, ok := s.branchLedger(w)
	if !ok {
		return
	}
	lifetimes, err := service.ListBranchLifetimes(r.Context(), s.repoID(r), r.URL.Query().Get("name"))
	s.respond(w, lifetimes, err)
}
