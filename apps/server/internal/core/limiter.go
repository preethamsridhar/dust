package core

import (
	"context"
	"sync"
)

// Limiter runs one provider call, capping how many run at once per key.
type Limiter func(ctx context.Context, key string, fn func() error) error

// NewLimiter caps concurrent calls per key (provider id), first come first served.
func NewLimiter(limits map[string]int, defaultLimit int) Limiter {
	var mu sync.Mutex
	sems := map[string]chan struct{}{}
	sem := func(key string) chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		s, ok := sems[key]
		if !ok {
			n := defaultLimit
			if l, ok := limits[key]; ok {
				n = l
			}
			s = make(chan struct{}, n)
			sems[key] = s
		}
		return s
	}
	return func(ctx context.Context, key string, fn func() error) error {
		s := sem(key)
		select {
		case s <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		defer func() { <-s }()
		return fn()
	}
}
