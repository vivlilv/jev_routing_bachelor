package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"jobq/queue"
	"jobq/store"
)

// Server is the HTTP front end of a queue.
type Server struct {
	queue  *queue.Queue
	store  *store.Store
	tokens []string
	mux    *http.ServeMux
}

// NewServer returns a server that accepts the given bearer tokens.
func NewServer(q *queue.Queue, st *store.Store, tokens []string) *Server {
	s := &Server{queue: q, store: st, tokens: tokens, mux: http.NewServeMux()}
	s.mux.HandleFunc("POST /jobs", s.authed(s.createJob))
	s.mux.HandleFunc("GET /jobs", s.authed(s.listJobs))
	s.mux.HandleFunc("GET /jobs/{id}", s.authed(s.getJob))
	s.mux.HandleFunc("DELETE /jobs/{id}", s.authed(s.cancelJob))
	s.mux.HandleFunc("GET /jobs/{id}/result", s.authed(s.getResult))
	s.mux.HandleFunc("GET /stats", s.authed(s.stats))
	return s
}

// Handler returns the http.Handler to mount or pass to httptest.
func (s *Server) Handler() http.Handler { return s.mux }

type authedHandler func(w http.ResponseWriter, r *http.Request, token string)

func (s *Server) authed(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := s.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or invalid token")
			return
		}
		next(w, r, token)
	}
}

func (s *Server) authenticate(r *http.Request) (string, bool) {
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || token == "" {
		return "", false
	}
	for _, t := range s.tokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			return token, true
		}
	}
	return "", false
}

type createRequest struct {
	Payload string `json:"payload"`
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request, token string) {
	var req createRequest
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	job, err := s.queue.Submit(token, req.Payload)
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request, token string) {
	jobs := s.queue.List(token)
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs":  jobs,
		"count": len(jobs),
	})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request, token string) {
	job, ok := s.queue.Get(r.PathValue("id"))
	if !ok || job.Token != token {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request, token string) {
	if err := s.queue.Cancel(token, r.PathValue("id")); err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getResult(w http.ResponseWriter, r *http.Request, token string) {
	job, ok := s.queue.Get(r.PathValue("id"))
	if !ok || job.Token != token {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	if job.Status != queue.StatusDone {
		writeError(w, http.StatusConflict, "job has no result")
		return
	}
	data, err := s.store.Get(job.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "result not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read result")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(data)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request, token string) {
	writeJSON(w, http.StatusOK, s.queue.Stats())
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, queue.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, queue.ErrFinished):
		return http.StatusConflict
	case errors.Is(err, queue.ErrFull):
		return http.StatusServiceUnavailable
	case errors.Is(err, queue.ErrNoToken):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
