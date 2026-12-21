package server

import (
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/agent"
)

// coverageGet returns the agent-reported coverage ledger for a task.
func (s *Server) coverageGet(w http.ResponseWriter, r *http.Request) {
	if !agent.CoverageLedgerEnabled() {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "bad task id")
		return
	}
	entries, err := s.m.pg.ListCoverage(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"entries": entries})
}
