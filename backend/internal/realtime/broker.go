// Package realtime provides a lightweight in-process topic invalidation broker
// for Server-Sent Events (SSE) clients.
package realtime

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// Topic identifies a frontend query domain that can be invalidated over SSE.
type Topic string

// Supported SSE invalidation topics.
const (
	TopicOverview  Topic = "overview"
	TopicQueues    Topic = "queues"
	TopicEvents    Topic = "events"
	TopicAudit     Topic = "audit"
	TopicAnalytics Topic = "analytics"
	TopicRepos     Topic = "repos"
	TopicPolicies  Topic = "policies"
	TopicSettings  Topic = "settings"
	TopicAccess    Topic = "access"
	TopicUpdate    Topic = "update"
)

const (
	defaultMaxSubscribers        = 128
	defaultMaxSubscribersPerUser = 8
	defaultCoalesceWindow        = 120 * time.Millisecond
)

var (
	// ErrCapacityExceeded is returned when the broker has reached its max concurrent subscribers.
	ErrCapacityExceeded = errors.New("realtime stream capacity exceeded")
	// ErrBrokerClosed is returned when subscribing to a closed broker.
	ErrBrokerClosed = errors.New("realtime broker closed")
)

var allTopics = []Topic{
	TopicOverview,
	TopicQueues,
	TopicEvents,
	TopicAudit,
	TopicAnalytics,
	TopicRepos,
	TopicPolicies,
	TopicSettings,
	TopicAccess,
	TopicUpdate,
}

// AllTopics returns all valid SSE invalidation topics in deterministic order.
func AllTopics() []Topic {
	out := make([]Topic, len(allTopics))
	copy(out, allTopics)
	return out
}

// Option configures a Broker instance.
type Option func(*Broker)

// WithMaxSubscribers overrides the maximum number of concurrent SSE subscribers.
func WithMaxSubscribers(limit int) Option {
	return func(b *Broker) {
		if limit > 0 {
			b.maxSubscribers = limit
		}
	}
}

// WithMaxSubscribersPerUser overrides the maximum concurrent SSE subscribers per user key.
func WithMaxSubscribersPerUser(limit int) Option {
	return func(b *Broker) {
		if limit > 0 {
			b.maxPerUser = limit
		}
	}
}

// WithCoalesceWindow overrides the per-subscriber invalidation coalescing window.
func WithCoalesceWindow(window time.Duration) Option {
	return func(b *Broker) {
		if window >= 0 {
			b.coalesceWindow = window
		}
	}
}

// Subscriber receives coalesced, capability-filtered topic invalidation batches.
type Subscriber struct {
	userKey        string
	allowed        map[Topic]bool
	coalesceWindow time.Duration
	ch             chan []Topic

	mu     sync.Mutex
	dirty  map[Topic]bool
	timer  *time.Timer
	closed bool
}

// Events returns the channel delivering sorted topic invalidation batches.
// The channel is closed when the subscriber unsubscribes or the broker shuts down.
func (s *Subscriber) Events() <-chan []Topic {
	return s.ch
}

func (s *Subscriber) enqueue(topics []Topic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	matched := false
	for _, t := range topics {
		if s.allowed[t] {
			s.dirty[t] = true
			matched = true
		}
	}
	if !matched {
		return
	}
	if s.coalesceWindow == 0 {
		s.flushLocked()
		return
	}
	if s.timer == nil {
		s.timer = time.AfterFunc(s.coalesceWindow, s.flush)
	}
}

func (s *Subscriber) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked()
}

func (s *Subscriber) flushLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.closed || len(s.dirty) == 0 {
		return
	}
	// If a previous batch is still queued unread, merge it with the new dirty set
	// so slow consumers never block Publish and never lose any invalidated topic.
	select {
	case prev := <-s.ch:
		for _, t := range prev {
			s.dirty[t] = true
		}
	default:
	}

	batch := make([]Topic, 0, len(s.dirty))
	for t := range s.dirty {
		batch = append(batch, t)
	}
	slices.Sort(batch)
	clear(s.dirty)

	select {
	case s.ch <- batch:
	default:
	}
}

func (s *Subscriber) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	close(s.ch)
}

// Broker fans out lightweight invalidation topic notices to active SSE subscribers.
type Broker struct {
	mu             sync.RWMutex
	subs           map[*Subscriber]struct{}
	userCounts     map[string]int
	closed         bool
	maxSubscribers int
	maxPerUser     int
	coalesceWindow time.Duration
}

// NewBroker constructs a ready-to-use in-process SSE topic broker.
func NewBroker(opts ...Option) *Broker {
	b := &Broker{
		subs:           make(map[*Subscriber]struct{}),
		userCounts:     make(map[string]int),
		maxSubscribers: defaultMaxSubscribers,
		maxPerUser:     defaultMaxSubscribersPerUser,
		coalesceWindow: defaultCoalesceWindow,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b
}

// Subscribe registers a subscriber authorized only for the given topics under the default anonymous key.
func (b *Broker) Subscribe(allowed map[Topic]bool) (*Subscriber, error) {
	return b.SubscribeForUser("", allowed)
}

// SubscribeForUser registers a subscriber authorized only for the given topics, enforcing both
// global and per-user concurrency caps. Empty userKey maps to "anon".
func (b *Broker) SubscribeForUser(userKey string, allowed map[Topic]bool) (*Subscriber, error) {
	key := strings.TrimSpace(userKey)
	if key == "" {
		key = "anon"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrBrokerClosed
	}
	if len(b.subs) >= b.maxSubscribers {
		return nil, ErrCapacityExceeded
	}
	if b.maxPerUser > 0 && b.userCounts[key] >= b.maxPerUser {
		return nil, ErrCapacityExceeded
	}
	allowedCopy := make(map[Topic]bool, len(allowed))
	for k, ok := range allowed {
		if ok {
			allowedCopy[k] = true
		}
	}
	sub := &Subscriber{
		userKey:        key,
		allowed:        allowedCopy,
		coalesceWindow: b.coalesceWindow,
		ch:             make(chan []Topic, 1),
		dirty:          make(map[Topic]bool),
	}
	b.subs[sub] = struct{}{}
	b.userCounts[key]++
	return sub, nil
}

// SubscriberCount returns the number of currently active SSE subscribers.
func (b *Broker) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

// Unsubscribe removes a subscriber and closes its event channel. It is idempotent.
func (b *Broker) Unsubscribe(sub *Subscriber) {
	if sub == nil {
		return
	}
	b.mu.Lock()
	if _, exists := b.subs[sub]; exists {
		delete(b.subs, sub)
		if n := b.userCounts[sub.userKey] - 1; n <= 0 {
			delete(b.userCounts, sub.userKey)
		} else {
			b.userCounts[sub.userKey] = n
		}
	}
	b.mu.Unlock()
	sub.close()
}

// Publish broadcasts one or more invalidated topics to all matching subscribers without blocking.
func (b *Broker) Publish(topics ...Topic) {
	if len(topics) == 0 {
		return
	}
	b.mu.RLock()
	if b.closed || len(b.subs) == 0 {
		b.mu.RUnlock()
		return
	}
	snapshot := make([]*Subscriber, 0, len(b.subs))
	for sub := range b.subs {
		snapshot = append(snapshot, sub)
	}
	b.mu.RUnlock()

	for _, sub := range snapshot {
		sub.enqueue(topics)
	}
}

// Close terminates all active subscribers so open HTTP SSE handlers exit cleanly on shutdown.
func (b *Broker) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	snapshot := make([]*Subscriber, 0, len(b.subs))
	for sub := range b.subs {
		snapshot = append(snapshot, sub)
	}
	clear(b.subs)
	clear(b.userCounts)
	b.mu.Unlock()

	for _, sub := range snapshot {
		sub.close()
	}
}
