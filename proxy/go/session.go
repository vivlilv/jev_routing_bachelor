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

	lastModel   map[string]string // sessionID -> model of the previous FORWARDED request
	sinceSwitch map[string]int    // sessionID -> requests since the model last changed
}

func newSessionStore() *sessionStore {
	return &sessionStore{models: make(map[string]string), turns: make(map[string]int),
		lastModel: make(map[string]string), sinceSwitch: make(map[string]int)}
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

// recordForward compares model with the previous forwarded request's model in
// this session. switched is true when it differs. since is nil on the session's
// first request, 0 on a switching request, and +1 on each request after that.
// (since is a *int so "no value" can be nil, which the log writes as null.)
func (s *sessionStore) recordForward(id, model string) (switched bool, since *int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, seen := s.lastModel[id]
	s.lastModel[id] = model
	switch {
	case !seen:
		s.sinceSwitch[id] = 0
		return false, nil
	case prev != model:
		s.sinceSwitch[id] = 0
		return true, new(int) // new(int) points to a fresh 0
	}
	s.sinceSwitch[id]++
	n := s.sinceSwitch[id]
	return false, &n
}
