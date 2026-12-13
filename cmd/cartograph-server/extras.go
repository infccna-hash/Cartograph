package main

import (
	"github.com/infccna-hash/Cartograph/internal/server"
	"github.com/infccna-hash/Cartograph/web"
)

// setupExtras adds the web UI (Milestone 005). Diagnoses are served by the
// core API at /api/v1/collectors/{id}/diagnoses.
func setupExtras(s *server.Server) {
	s.UI = web.Handler()
}
