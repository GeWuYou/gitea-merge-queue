package mcphttp

import (
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnosticid"
)

type mcpSession struct {
	id              string
	userID          string
	familyID        string
	protocolVersion string
	lastSeen        time.Time
}

type sessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	maxItems int
	items    map[string]mcpSession
}

func newSessionStore(ttl time.Duration, maxItems int) *sessionStore {
	return &sessionStore{
		ttl:      ttl,
		maxItems: maxItems,
		items:    make(map[string]mcpSession),
	}
}

func (s *sessionStore) createSession(actor *auth.Actor, protoVer string, now time.Time) (string, error) {
	id, err := diagnosticid.New()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked(now)
	if len(s.items) >= s.maxItems {
		var oldestID string
		var oldestTime time.Time
		for curID, sess := range s.items {
			if oldestID == "" || sess.lastSeen.Before(oldestTime) {
				oldestID = curID
				oldestTime = sess.lastSeen
			}
		}
		if oldestID != "" {
			delete(s.items, oldestID)
		}
	}

	s.items[id] = mcpSession{
		id:              id,
		userID:          actor.UserID,
		familyID:        actor.SessionFamilyID,
		protocolVersion: protoVer,
		lastSeen:        now,
	}
	return id, nil
}

func (s *sessionStore) validateAndTouch(id string, actor *auth.Actor, now time.Time) (mcpSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.items[id]
	if !ok {
		return mcpSession{}, false
	}
	if now.Sub(sess.lastSeen) > s.ttl {
		delete(s.items, id)
		return mcpSession{}, false
	}
	if sess.userID != actor.UserID || sess.familyID != actor.SessionFamilyID {
		return mcpSession{}, false
	}
	sess.lastSeen = now
	s.items[id] = sess
	return sess, true
}

func (s *sessionStore) deleteSession(id string, actor *auth.Actor, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.items[id]
	if !ok {
		return false
	}
	if now.Sub(sess.lastSeen) > s.ttl {
		delete(s.items, id)
		return false
	}
	if sess.userID != actor.UserID || sess.familyID != actor.SessionFamilyID {
		return false
	}
	delete(s.items, id)
	return true
}

func (s *sessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.items {
		if now.Sub(sess.lastSeen) > s.ttl {
			delete(s.items, id)
		}
	}
}
