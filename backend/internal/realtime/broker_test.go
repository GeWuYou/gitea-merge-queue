package realtime

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestBrokerCoalescingAndTopicFiltering(t *testing.T) {
	broker := NewBroker(WithCoalesceWindow(25 * time.Millisecond))
	defer broker.Close()

	sub, err := broker.Subscribe(map[Topic]bool{
		TopicQueues:   true,
		TopicOverview: true,
	})
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer broker.Unsubscribe(sub)

	// Disallowed topic alone must not emit an event.
	broker.Publish(TopicSettings)
	select {
	case got := <-sub.Events():
		t.Fatalf("expected no event for unauthorized topic, got %v", got)
	case <-time.After(60 * time.Millisecond):
	}

	// Burst of 50 publishes should coalesce into a single sorted batch containing only allowed topics.
	for i := 0; i < 50; i++ {
		broker.Publish(TopicQueues, TopicSettings, TopicOverview)
	}

	select {
	case got := <-sub.Events():
		want := []Topic{TopicOverview, TopicQueues}
		if !slices.Equal(got, want) {
			t.Fatalf("coalesced topics = %v, want %v", got, want)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for coalesced invalidation batch")
	}
}

func TestBrokerSlowSubscriberMergesWithoutBlocking(t *testing.T) {
	broker := NewBroker(WithCoalesceWindow(0))
	defer broker.Close()

	sub, err := broker.Subscribe(map[Topic]bool{
		TopicQueues: true,
		TopicEvents: true,
	})
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer broker.Unsubscribe(sub)

	// Publish twice before reading; second publish must merge instead of blocking or dropping TopicQueues.
	broker.Publish(TopicQueues)
	broker.Publish(TopicEvents)

	select {
	case got := <-sub.Events():
		want := []Topic{TopicEvents, TopicQueues}
		if !slices.Equal(got, want) {
			t.Fatalf("merged topics = %v, want %v", got, want)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("timed out waiting for merged topics")
	}
}

func TestBrokerCapacityAndGracefulClose(t *testing.T) {
	broker := NewBroker(WithMaxSubscribers(2), WithCoalesceWindow(5*time.Millisecond))
	s1, err := broker.Subscribe(map[Topic]bool{TopicOverview: true})
	if err != nil {
		t.Fatalf("sub 1 failed: %v", err)
	}
	s2, err := broker.Subscribe(map[Topic]bool{TopicOverview: true})
	if err != nil {
		t.Fatalf("sub 2 failed: %v", err)
	}
	if _, err := broker.Subscribe(map[Topic]bool{TopicOverview: true}); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	for _, sub := range []*Subscriber{s1, s2} {
		go func(s *Subscriber) {
			defer wg.Done()
			for range s.Events() {
			}
		}(sub)
	}

	broker.Close()
	broker.Close() // idempotent

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("broker.Close() did not close subscriber channels")
	}

	if _, err := broker.Subscribe(map[Topic]bool{TopicOverview: true}); !errors.Is(err, ErrBrokerClosed) {
		t.Fatalf("expected ErrBrokerClosed after Close, got %v", err)
	}
	if got := broker.SubscriberCount(); got != 0 {
		t.Fatalf("expected SubscriberCount=0 after Close, got %d", got)
	}
}

func TestBrokerPerUserCapAndDefaults(t *testing.T) {
	broker := NewBroker(WithCoalesceWindow(0))
	defer broker.Close()

	if broker.maxSubscribers != 128 {
		t.Fatalf("expected default maxSubscribers=128, got %d", broker.maxSubscribers)
	}
	if broker.maxPerUser != 8 {
		t.Fatalf("expected default maxPerUser=8, got %d", broker.maxPerUser)
	}

	// User A can open up to 8 streams; 9th is rejected with ErrCapacityExceeded.
	var userASubs []*Subscriber
	for i := 0; i < 8; i++ {
		sub, err := broker.SubscribeForUser("user-a", map[Topic]bool{TopicQueues: true})
		if err != nil {
			t.Fatalf("user-a sub %d failed: %v", i, err)
		}
		userASubs = append(userASubs, sub)
	}
	if _, err := broker.SubscribeForUser("user-a", map[Topic]bool{TopicQueues: true}); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded on 9th sub for user-a, got %v", err)
	}

	// User B and anonymous user can still subscribe independently.
	subB, err := broker.SubscribeForUser("user-b", map[Topic]bool{TopicOverview: true})
	if err != nil {
		t.Fatalf("user-b subscribe failed: %v", err)
	}
	subAnon, err := broker.Subscribe(map[Topic]bool{TopicOverview: true})
	if err != nil {
		t.Fatalf("anon subscribe failed: %v", err)
	}
	if got := broker.SubscriberCount(); got != 10 {
		t.Fatalf("expected SubscriberCount=10, got %d", got)
	}

	// Idempotent double-unsubscribe must only release one slot for user-a.
	broker.Unsubscribe(userASubs[0])
	broker.Unsubscribe(userASubs[0])
	if got := broker.SubscriberCount(); got != 9 {
		t.Fatalf("expected SubscriberCount=9 after double unsubscribe, got %d", got)
	}

	// User A now has 7 active subs and can open 1 more, then hits cap again.
	extra, err := broker.SubscribeForUser("user-a", map[Topic]bool{TopicQueues: true})
	if err != nil {
		t.Fatalf("expected user-a replacement sub to succeed, got %v", err)
	}
	if _, err := broker.SubscribeForUser("user-a", map[Topic]bool{TopicQueues: true}); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded after refilling user-a cap, got %v", err)
	}

	broker.Unsubscribe(extra)
	broker.Unsubscribe(subB)
	broker.Unsubscribe(subAnon)
	for _, s := range userASubs[1:] {
		broker.Unsubscribe(s)
	}
	if got := broker.SubscriberCount(); got != 0 {
		t.Fatalf("expected SubscriberCount=0 after all unsubscribed, got %d", got)
	}
}
