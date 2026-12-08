package web

import (
	"errors"
	"net/http"

	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
	"github.com/diartnovosella2/skillpath-go/internal/store"
)

func (s *Server) apiSkills(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Graph().All())
}

func (s *Server) apiRoles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Goals().Roles())
}

// apiProfileResponse is the profile plus its computed gap and progress.
type apiProfileResponse struct {
	profile.Profile
	Gap      []planner.GapItem `json:"gap"`
	Progress planner.Progress  `json:"progress"`
}

func (s *Server) apiProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.svc.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	if err != nil {
		s.log.Error("api profile", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, apiProfileResponse{Profile: p, Gap: s.svc.Gap(p), Progress: p.Path.Progress()})
}
