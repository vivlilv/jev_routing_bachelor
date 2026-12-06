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
	turns  map[string]int // sessionID -> requests forwarded so far
}

func newSessionStore() *sessionStore {
	return &sessionStore{models: make(map[string]string), turns: make(map[string]int)}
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

// nextTurn returns this session's request counter, starting at 1.
// It takes the write lock because it modifies the map.
func (s *sessionStore) nextTurn(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turns[id]++
	return s.turns[id]
}
