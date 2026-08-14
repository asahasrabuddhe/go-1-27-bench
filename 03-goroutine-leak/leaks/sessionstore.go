// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

package leaks

import (
	"errors"
	"sync"
	"time"
)

// ErrStoreClosed is returned by SessionStore.Drain once the store has already
// been drained.
var ErrStoreClosed = errors.New("session store: already closed")

// Session is a logged-in user session.
type Session struct {
	ID       string
	Expires  time.Time
	UserName string
}

// SessionStore keeps live sessions in memory and runs a background reaper that
// evicts expired ones.
type SessionStore struct {
	mu       sync.Mutex
	sessions map[string]*Session
	closed   bool
	tick     chan struct{}
}

// NewSessionStore returns a store with its reaper already running.
func NewSessionStore() *SessionStore {
	s := &SessionStore{
		sessions: make(map[string]*Session),
		tick:     make(chan struct{}, 1),
	}
	go s.reap()
	return s
}

// Put stores a session.
func (s *SessionStore) Put(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sess.ID] = sess
}

// Drain evicts every session and marks the store closed.
//
// The bug: the early return on the already-closed path leaves the mutex
// locked. The happy path unlocks via defer, so the bug only shows up when
// Drain is called twice, which is exactly what a shutdown path that both
// listens for SIGTERM and runs a deferred cleanup will do.
func (s *SessionStore) Drain() error {
	s.mu.Lock()
	if s.closed {
		// BUG: no s.mu.Unlock() before this return. The mutex stays held for
		// the rest of the process's life.
		return ErrStoreClosed
	}
	defer s.mu.Unlock()

	s.closed = true
	clear(s.sessions)
	return nil
}

// reap is the background eviction loop. It blocks on the mutex that Drain left
// locked and never returns.
//
// The *SessionStore is only reachable from this goroutine's own stack, and the
// leak detector does not scan the stacks of blocked goroutines. The mutex is
// therefore unreachable and the reaper is reported as leaked.
func (s *SessionStore) reap() {
	for range s.tick {
		s.mu.Lock()
		now := time.Now()
		for id, sess := range s.sessions {
			if sess.Expires.Before(now) {
				delete(s.sessions, id)
			}
		}
		s.mu.Unlock()
	}
}

// LeakSessionStore builds a store, wakes the reaper, then drains twice.
//
// Everything runs on a goroutine that returns, so the only remaining reference
// to the store is the blocked reaper's own stack.
func LeakSessionStore() {
	go func() {
		s := NewSessionStore()
		s.Put(&Session{ID: "sess-1", UserName: "priya", Expires: time.Now().Add(-time.Hour)})
		s.Put(&Session{ID: "sess-2", UserName: "marcus", Expires: time.Now().Add(time.Hour)})

		// First Drain succeeds and releases the mutex.
		_ = s.Drain()
		// Second Drain hits the buggy path and keeps the mutex forever.
		_ = s.Drain()

		// Wake the reaper so it walks into the held mutex.
		s.tick <- struct{}{}
	}()
}
