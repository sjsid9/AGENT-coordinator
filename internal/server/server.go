// Package server exposes the coordinator over a small JSON HTTP API.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sjsid9/AGENT-coordinator/internal/coordinator"
)

// Server is the HTTP API.
type Server struct {
	coord *coordinator.Coordinator
	token string
}

// New returns a Server. If token is not empty, every /v1 request must send
// "Authorization: Bearer <token>".
func New(c *coordinator.Coordinator, token string) *Server {
	return &Server{coord: c, token: token}
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /v1/agents", s.auth(s.listAgents))
	mux.HandleFunc("POST /v1/tasks", s.auth(s.createTask))
	mux.HandleFunc("GET /v1/tasks", s.auth(s.listTasks))
	mux.HandleFunc("GET /v1/tasks/{id}", s.auth(s.getTask))
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", s.auth(s.cancelTask))
	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token != "" {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
				writeError(w, http.StatusUnauthorized, "missing or wrong bearer token")
				return
			}
		}
		next(w, r)
	}
}

type agentInfo struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Role     string `json:"role"`
	Lead     bool   `json:"lead"`
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	cfg := s.coord.Config()
	out := make([]agentInfo, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		out = append(out, agentInfo{Name: a.Name, Provider: a.Provider, Role: a.Role, Lead: a.Name == cfg.Lead})
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

type createRequest struct {
	Task string `json:"task"`
	coordinator.Options
	// Wait makes the request block until the task finishes.
	Wait bool `json:"wait,omitempty"`
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	t, err := s.coord.Submit(req.Task, req.Options)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Wait {
		w.Header().Set("Location", "/v1/tasks/"+t.ID())
		writeJSON(w, http.StatusAccepted, t.Snapshot())
		return
	}
	if err := t.Wait(r.Context()); err != nil {
		// The client went away; the task keeps running and can be fetched later.
		return
	}
	writeJSON(w, http.StatusOK, t.Snapshot())
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.coord.List()})
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, ok := s.coord.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such task")
		return
	}
	// ?wait=30s long-polls until the task finishes or the time is up.
	if v := r.URL.Query().Get("wait"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "wait must be a duration like 30s")
			return
		}
		select {
		case <-t.Done():
		case <-time.After(d):
		case <-r.Context().Done():
			return
		}
	}
	writeJSON(w, http.StatusOK, t.Snapshot())
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.coord.Cancel(id) {
		writeError(w, http.StatusNotFound, "no such task")
		return
	}
	t, _ := s.coord.Get(id)
	writeJSON(w, http.StatusAccepted, t.Snapshot())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ErrNoToken is returned when a non-loopback address is used without a token.
var ErrNoToken = errors.New("refusing to listen on a non-local address without COORDINATOR_TOKEN set")
