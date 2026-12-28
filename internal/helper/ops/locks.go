package ops

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// Locks serialises per-resource work in deterministic sorted key order.
type Locks struct {
	mu      sync.Mutex
	entries map[string]chan struct{}
}

// NewLocks creates an empty resource lock set.
func NewLocks() *Locks { return &Locks{entries: make(map[string]chan struct{})} }

// Acquire acquires all distinct non-empty keys in sorted order and returns an
// idempotent release function. Cancellation releases already-acquired keys.
func (l *Locks) Acquire(ctx context.Context, keys ...string) (func(), error) {
	if l == nil {
		return nil, errors.New("resource locks are not configured")
	}
	if ctx == nil {
		return nil, errors.New("resource lock context must not be nil")
	}
	for _, key := range keys {
		if key == "" {
			return nil, errors.New("resource lock key must not be empty")
		}
	}
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	unique := sorted[:0]
	for _, key := range sorted {
		if len(unique) == 0 || unique[len(unique)-1] != key {
			unique = append(unique, key)
		}
	}
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]chan struct{})
	}
	channels := make([]chan struct{}, 0, len(unique))
	for _, key := range unique {
		channel := l.entries[key]
		if channel == nil {
			channel = make(chan struct{}, 1)
			channel <- struct{}{}
			l.entries[key] = channel
		}
		channels = append(channels, channel)
	}
	l.mu.Unlock()
	acquired := make([]chan struct{}, 0, len(channels))
	for _, channel := range channels {
		select {
		case <-channel:
			acquired = append(acquired, channel)
		case <-ctx.Done():
			for index := len(acquired) - 1; index >= 0; index-- {
				acquired[index] <- struct{}{}
			}
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for index := len(acquired) - 1; index >= 0; index-- {
				acquired[index] <- struct{}{}
			}
		})
	}, nil
}
