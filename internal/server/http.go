package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/infccna-hash/Cartograph/internal/api"
)

// Server is the HTTP front of the central platform.
type Server struct {
	Store Store
	// Tokens maps a collector ID to its secret. A collector may only send
	// batches under its own ID: a stolen token cannot impersonate others.
	Tokens map[string]string
	// ViewToken, if set, protects the read API and the UI (Bearer token or
	// ?token=). Empty means reads are open: bind to localhost in that case.
	ViewToken string
	// UI serves the web interface at "/" (nil = no UI).
	UI  http.Handler
	Log *log.Logger
	Now func() time.Time

	// Extra read routes added by later milestones (diagnoses...).
	Extra map[string]http.HandlerFunc
}

// MaxBatchBytes bounds one upload (a lab run is a few hundred KB).
const MaxBatchBytes = 64 << 20

// Handler returns the routes.
//
//	POST /api/v1/ingest                          collector upload (Bearer <collector token>)
//	GET  /api/v1/collectors                      known collectors
//	GET  /api/v1/collectors/{id}/runs            run history, newest first
//	GET  /api/v1/collectors/{id}/topology        latest topology (?run=<id> for an older one)
//	GET  /api/v1/collectors/{id}/diagnoses       latest diagnoses (?run=<id> for an older run)
//	GET  /api/v1/events?collector=&device=&since=&limit=
//	GET  /api/v1/facts?collector=&subject=&attribute=&limit=
//	GET  /healthz                                liveness probe
func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Log == nil {
		s.Log = log.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("/api/v1/ingest", s.ingest)
	mux.HandleFunc("/api/v1/collectors", s.view(s.collectors))
	mux.HandleFunc("/api/v1/collectors/", s.view(s.collectorSub))
	mux.HandleFunc("/api/v1/events", s.view(s.events))
	mux.HandleFunc("/api/v1/facts", s.view(s.facts))
	for path, h := range s.Extra {
		mux.HandleFunc(path, s.view(h))
	}
	if s.UI != nil {
		mux.Handle("/", s.UI) // static files: the UI asks for the token itself
	}
	return securityHeaders(mux)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func bearer(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var b api.Batch
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBatchBytes))
	if err := dec.Decode(&b); err != nil {
		httpError(w, http.StatusBadRequest, "bad batch: "+err.Error())
		return
	}
	secret, known := s.Tokens[b.Collector]
	if !known || !equal(bearer(r), secret) {
		httpError(w, http.StatusUnauthorized, "unknown collector or wrong token")
		return
	}
	if b.Version != api.Version {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("batch version %d, this server reads version %d", b.Version, api.Version))
		return
	}
	if b.RunID == "" {
		httpError(w, http.StatusBadRequest, "run_id is required")
		return
	}
	stored, err := s.Store.Ingest(r.Context(), &b, s.Now())
	if err != nil {
		s.Log.Printf("ingest %s/%s: %v", b.Collector, b.RunID, err)
		httpError(w, http.StatusInternalServerError, "could not store the batch")
		return
	}
	s.Log.Printf("ingest %s/%s: %d facts, %d events, stored=%v", b.Collector, b.RunID, len(b.Facts), len(b.Events), stored)
	writeJSON(w, api.IngestResponse{Stored: stored, Duplicate: !stored})
}

// view protects read routes with the view token, if one is configured.
func (s *Server) view(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpError(w, http.StatusMethodNotAllowed, "GET only")
			return
		}
		if s.ViewToken != "" {
			tok := bearer(r)
			if tok == "" {
				tok = r.URL.Query().Get("token")
			}
			if !equal(tok, s.ViewToken) {
				httpError(w, http.StatusUnauthorized, "view token required")
				return
			}
		}
		h(w, r)
	}
}

func (s *Server) collectors(w http.ResponseWriter, r *http.Request) {
	cs, err := s.Store.Collectors(r.Context())
	s.respond(w, cs, err)
}

func (s *Server) collectorSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/collectors/")
	id, what, _ := strings.Cut(rest, "/")
	switch what {
	case "runs":
		runs, err := s.Store.Runs(r.Context(), id, atoi(r.URL.Query().Get("limit")))
		s.respond(w, runs, err)
	case "topology":
		t, _, err := s.Store.Topology(r.Context(), id, r.URL.Query().Get("run"))
		s.respond(w, t, err)
	case "diagnoses":
		// Stored as the collector computed them (the "diagnoses.json" extra).
		raw, run, err := s.Store.Extra(r.Context(), id, r.URL.Query().Get("run"), "diagnoses.json")
		if err == nil {
			w.Header().Set("X-Cartograph-Run", run)
			w.Header().Set("Content-Type", "application/json")
			w.Write(raw)
			return
		}
		s.respond(w, nil, err)
	default:
		httpError(w, http.StatusNotFound, "unknown path")
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	q := EventQuery{Collector: r.URL.Query().Get("collector"), Device: r.URL.Query().Get("device"), Limit: atoi(r.URL.Query().Get("limit"))}
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			httpError(w, http.StatusBadRequest, "since must be RFC 3339, e.g. 2026-12-13T10:00:00Z")
			return
		}
		q.Since = t
	}
	ev, err := s.Store.Events(r.Context(), q)
	s.respond(w, ev, err)
}

func (s *Server) facts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fs, err := s.Store.Facts(r.Context(), FactQuery{Collector: q.Get("collector"), Subject: q.Get("subject"),
		Attribute: q.Get("attribute"), Limit: atoi(q.Get("limit"))})
	s.respond(w, fs, err)
}

func (s *Server) respond(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpError(w, http.StatusNotFound, "not found")
	case err != nil:
		s.Log.Printf("query: %v", err)
		httpError(w, http.StatusInternalServerError, "query failed")
	default:
		writeJSON(w, v)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// ParseTokens reads "collector1=secret1,collector2=secret2".
func ParseTokens(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, secret, ok := strings.Cut(part, "=")
		if !ok || id == "" || len(secret) < 16 {
			return nil, fmt.Errorf("bad token entry %q: want collector=secret, secret at least 16 characters", id)
		}
		out[id] = secret
	}
	return out, nil
}
