package server

import (
	"encoding/json"
	"net/http"

	"github.com/lancewilhelm/ai-ledger/internal/energy"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

func (s *Server) handleGetEnergy(w http.ResponseWriter, r *http.Request) {
	settings, customized, err := s.store.GetEnergySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, protocol.EnergySettingsResponse{
		Settings:   settings,
		Defaults:   energy.DefaultSettings(),
		Customized: customized,
	})
}

func (s *Server) handleAdminSaveEnergy(w http.ResponseWriter, r *http.Request) {
	// Decode over the current settings so that omitted fields keep their values.
	settings, _, err := s.store.GetEnergySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if err := energy.Validate(settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SaveEnergySettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.energyChanged()
	s.handleGetEnergy(w, r)
}

func (s *Server) handleAdminResetEnergy(w http.ResponseWriter, r *http.Request) {
	if err := s.store.ResetEnergySettings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.energyChanged()
	s.handleGetEnergy(w, r)
}

// energyChanged drops cached analytics, which contain energy estimates, and tells open pages to reload.
func (s *Server) energyChanged() {
	s.invalidateCache()
	if s.events != nil {
		s.events.Notify("energy")
	}
}
