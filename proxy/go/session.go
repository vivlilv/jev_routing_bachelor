package main

import "sync"

type routingMode string

const (
	modeSticky   routingMode = "sticky"
	modeAdaptive routingMode = "adaptive"
	modeFixed    routingMode = "fixed" // one tier for every request, JEV never asked
)

// route is what the proxy remembers about where a session is (RAM only).
type route struct {
	tier   string // follow | build | think
	rounds int    // tool rounds since the last JEV call (the lease counter)
}

// sessionStore maps sessionID -> route.
// Several Pi sessions hit the proxy at once, and net/http runs each request in
// its own goroutine, so map access must be locked (Go maps aren't safe for concurrent writes).
type sessionStore struct {
	mu     sync.RWMutex
	routes map[string]route
	turns  map[string]int // sessionID -> requests forwarded so far

	lastModel   map[string]string // sessionID -> model of the previous FORWARDED request
	sinceSwitch map[string]int    // sessionID -> requests since the model last changed
}

func newSessionStore() *sessionStore {
	return &sessionStore{routes: make(map[string]route), turns: make(map[string]int),
		lastModel: make(map[string]string), sinceSwitch: make(map[string]int)}
}

func (s *sessionStore) get(id string) (route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.routes[id]
	return r, ok
}

func (s *sessionStore) set(id string, r route) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[id] = r
}

// addRound counts one more tool round and returns the total since the last JEV
// call. Reading and writing happen under one lock, so no count is lost.
func (s *sessionStore) addRound(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.routes[id] // a map of structs gives a COPY: change it, then store it back
	r.rounds++
	s.routes[id] = r
	return r.rounds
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
