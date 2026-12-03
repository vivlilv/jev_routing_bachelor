package main

import "sync"

type routingMode string

const (
	modeSticky   routingMode = "sticky"
	modeAdaptive routingMode = "adaptive"
)

// sessionStore maps sessionID -> chosen model.
// Several Pi sessions hit the proxy at once, and net/http runs each request in
// its own goroutine, so map access must be locked (Go maps aren't safe for concurrent writes).
type sessionStore struct {
	mu     sync.RWMutex
	models map[string]string
}

func newSessionStore() *sessionStore {
	return &sessionStore{models: make(map[string]string)}
}

func (s *sessionStore) get(id string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.models[id]
	return m, ok
}

func (s *sessionStore) set(id, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models[id] = model
}
