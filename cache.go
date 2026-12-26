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
	page      cachedChartPage
	expires   time.Time
	refreshAt time.Time
	refresh   chan struct{}
	err       error
}

type cachedChartPage struct {
	chartPage
	following *chartCache
}

var errChartPageBudget = errors.New("chart page fetch budget reached")

func (c *chartCache) get(ctx context.Context, allowLoad func() bool, load func() (chartPage, error)) (cachedChartPage, error) {
	c.mu.Lock()
	now := time.Now()
	if c.refresh == nil && !now.Before(c.refreshAt) {
		if allowLoad() {
			c.refresh = make(chan struct{})
			go c.update(load)
		} else if !now.Before(c.expires) {
			c.mu.Unlock()
			return cachedChartPage{}, errChartPageBudget
		}
	}
	// A Worker request must stay open while a refresh uses its network context.
	if c.refresh == nil || runtime.GOOS != "js" && now.Before(c.expires) {
		page, err := c.snapshot(now)
		c.mu.Unlock()
		return page, err
	}
	done := c.refresh
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return cachedChartPage{}, ctx.Err()
	case <-done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.snapshot(time.Now())
	}
}

// The caller holds c.mu. Treat published chart slices as read-only.
func (c *chartCache) snapshot(now time.Time) (cachedChartPage, error) {
	if now.Before(c.expires) {
		return c.page, nil
	}
	return cachedChartPage{}, c.err
}

func (c *chartCache) update(load func() (chartPage, error)) {
	page, err := load()
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
	if err == nil {
		c.page = cachedChartPage{chartPage: page}
		if page.next != "" {
			// A continuation belongs to this snapshot and its cursor.
			c.page.following = &chartCache{}
		}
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
