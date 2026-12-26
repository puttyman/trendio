package main

import (
	"context"
	"errors"
	"log"
	"runtime"
	"sync"
	"time"
)

const (
	chartTTL    = time.Hour
	retryDelay  = time.Minute
	maxChartAge = 24 * time.Hour
)

type chartCache struct {
	mu        sync.Mutex
	titles    []chartTitle
	expires   time.Time
	refreshAt time.Time
	refresh   chan struct{}
	err       error
}

func (c *chartCache) get(ctx context.Context, load func() ([]chartTitle, error)) ([]chartTitle, error) {
	c.mu.Lock()
	now := time.Now()
	if c.refresh == nil && !now.Before(c.refreshAt) {
		c.refresh = make(chan struct{})
		go c.update(load)
	}
	// A Worker request must stay open while a refresh uses its network context.
	if c.refresh == nil || runtime.GOOS != "js" && now.Before(c.expires) {
		titles, err := c.snapshot(now)
		c.mu.Unlock()
		return titles, err
	}
	done := c.refresh
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.snapshot(time.Now())
	}
}

// The caller holds c.mu. Treat published chart slices as read-only.
func (c *chartCache) snapshot(now time.Time) ([]chartTitle, error) {
	if now.Before(c.expires) {
		return c.titles, nil
	}
	return nil, c.err
}

func (c *chartCache) update(load func() ([]chartTitle, error)) {
	titles, err := load()
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
	if err == nil {
		c.titles = titles
		c.expires = now.Add(maxChartAge)
		c.refreshAt = now.Add(chartTTL)
	} else {
		log.Printf("Refreshing chart: %v", err)
		c.refreshAt = now.Add(retryDelay)
		var cooldown *upstreamCooldown
		if errors.As(err, &cooldown) && cooldown.until.After(c.refreshAt) {
			c.refreshAt = cooldown.until
		}
	}
	close(c.refresh)
	c.refresh = nil
}
