package scheduler

import (
	"context"
	"strings"
	"sync"
	"time"
)

func (e *Engine) stopWakeTimers() {
	e.wakeMu.Lock()
	defer e.wakeMu.Unlock()
	for k, timer := range e.wakeTimers {
		timer.Stop()
		delete(e.wakeTimers, k)
	}
}

// NotifyRepo queues a debounced asynchronous reconciliation for owner/repo.
func (e *Engine) NotifyRepo(owner, repo string) {
	fullName := strings.TrimSpace(owner) + "/" + strings.TrimSpace(repo)
	key := strings.ToLower(fullName)
	e.wakeMu.Lock()
	if e.reconciling[key] {
		e.dirty[key] = true
		e.wakeMu.Unlock()
		return
	}
	if _, exists := e.queued[key]; exists {
		e.wakeMu.Unlock()
		return
	}
	if _, pending := e.wakeTimers[key]; pending {
		e.wakeMu.Unlock()
		return
	}
	delay := e.wakeCoalesceDelay
	if delay > 0 {
		e.wakeTimers[key] = time.AfterFunc(delay, func() {
			e.enqueueWake(fullName, key)
		})
		e.wakeMu.Unlock()
		return
	}
	e.queued[key] = struct{}{}
	e.wakeMu.Unlock()

	e.pushWake(fullName, key)
}

func (e *Engine) enqueueWake(fullName, key string) {
	if e.baseCtx != nil && e.baseCtx.Err() != nil {
		return
	}
	e.wakeMu.Lock()
	delete(e.wakeTimers, key)
	if e.reconciling[key] {
		e.dirty[key] = true
		e.wakeMu.Unlock()
		return
	}
	if _, exists := e.queued[key]; exists {
		e.wakeMu.Unlock()
		return
	}
	e.queued[key] = struct{}{}
	e.wakeMu.Unlock()

	e.pushWake(fullName, key)
}

func (e *Engine) pushWake(fullName, key string) {
	select {
	case e.wakeCh <- fullName:
	default:
		e.wakeMu.Lock()
		delete(e.queued, key)
		e.wakeMu.Unlock()
	}
}

func (e *Engine) scheduleDelayedWake(owner, repo string, delay time.Duration) {
	baseCtx := e.baseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if baseCtx.Err() != nil {
		return
	}
	e.startBg(func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-baseCtx.Done():
			return
		case <-timer.C:
			e.NotifyRepo(owner, repo)
		}
	})
}

// ReconcileRepo synchronously reconciles a single repository under its per-repo mutex.
func (e *Engine) ReconcileRepo(ctx context.Context, owner, repo string) error {
	fullName := owner + "/" + repo
	key := strings.ToLower(fullName)
	mu := e.repoMutex(fullName)
	mu.Lock()
	e.wakeMu.Lock()
	e.reconciling[key] = true
	delete(e.dirty, key)
	if timer, ok := e.wakeTimers[key]; ok {
		timer.Stop()
		delete(e.wakeTimers, key)
	}
	e.wakeMu.Unlock()

	err := e.reconcileRepoLocked(ctx, owner, repo)

	e.wakeMu.Lock()
	delete(e.reconciling, key)
	wasDirty := e.dirty[key]
	delete(e.dirty, key)
	e.wakeMu.Unlock()
	mu.Unlock()

	if err == nil {
		e.statsMu.Lock()
		e.lastReconcileAt = e.now()
		cb := e.onReconciled
		e.statsMu.Unlock()
		if cb != nil {
			cb()
		}
	}
	if wasDirty && (e.baseCtx == nil || e.baseCtx.Err() == nil) {
		e.NotifyRepo(owner, repo)
	}
	return err
}

func (e *Engine) repoMutex(fullName string) *sync.Mutex {
	key := strings.ToLower(fullName)
	e.repoLocksMu.Lock()
	defer e.repoLocksMu.Unlock()
	mu, ok := e.repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		e.repoLocks[key] = mu
	}
	return mu
}
