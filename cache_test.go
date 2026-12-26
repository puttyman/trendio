package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentRequestsShareChartLoad(t *testing.T) {
	var cache chartCache
	var loads atomic.Int32
	release := make(chan struct{})
	load := func() (chartPage, error) {
		loads.Add(1)
		<-release
		return chartPage{titles: []chartTitle{{meta: meta{ID: "tt101"}}}}, nil
	}
	var callers sync.WaitGroup
	for range 8 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			titles, err := cache.get(context.Background(), func() bool { return true }, load)
			if err != nil || len(titles.titles) != 1 || titles.titles[0].meta.ID != "tt101" {
				t.Errorf("unexpected chart: %v, %v", titles, err)
			}
		}()
	}
	close(release)
	callers.Wait()
	if got := loads.Load(); got != 1 {
		t.Fatalf("chart loaded %d times, want once", got)
	}
}

func TestStaleChartSurvivesUpstreamFailure(t *testing.T) {
	now := time.Now()
	cache := chartCache{
		page:      cachedChartPage{chartPage: chartPage{titles: []chartTitle{{meta: meta{ID: "tt101"}}}}},
		expires:   now.Add(time.Hour),
		refreshAt: now.Add(-time.Hour),
	}
	serviceError := errors.New("upstream unavailable")
	load := func() (chartPage, error) { return chartPage{}, serviceError }

	titles, err := cache.get(context.Background(), func() bool { return true }, load)
	if err != nil || len(titles.titles) != 1 || titles.titles[0].meta.ID != "tt101" {
		t.Fatalf("expected stale chart during refresh: %v, %v", titles, err)
	}
	cache.mu.Lock()
	refresh := cache.refresh
	cache.mu.Unlock()
	if refresh != nil {
		<-refresh
	}

	titles, err = cache.get(context.Background(), func() bool { return true }, load)
	if err != nil || len(titles.titles) != 1 {
		t.Fatalf("expected stale chart after refresh failure: %v, %v", titles, err)
	}
	cache.mu.Lock()
	cache.expires = now.Add(-time.Second)
	cache.mu.Unlock()
	if _, err = cache.get(context.Background(), func() bool { return true }, load); !errors.Is(err, serviceError) {
		t.Fatalf("expired chart returned %v, want %v", err, serviceError)
	}
}

func TestJustWatchCooldownAcrossCountries(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()
	source := newJustWatch(upstream.URL, upstream.Client())
	handler := newAddon(source, nil)
	for _, path := range []string{
		"/catalog/movie/trendio-au-movie.json",
		"/catalog/series/trendio-uk-series.json",
	} {
		if got := requestAddon(handler, path).Code; got != http.StatusServiceUnavailable {
			t.Errorf("%s status = %d, want 503", path, got)
		}
	}
	if count := requests.Load(); count != 1 {
		t.Fatalf("upstream requests = %d, want 1", count)
	}
	source.mu.Lock()
	remaining := time.Until(source.resumeAt)
	source.mu.Unlock()
	if remaining < 85*time.Second || remaining > 90*time.Second {
		t.Fatalf("Retry-After was not applied: %v left", remaining)
	}
}
