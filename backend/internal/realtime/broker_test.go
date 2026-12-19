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
}
