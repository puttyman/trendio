package main

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	defaultInterval = 24 * time.Hour
	minimumInterval = time.Hour
	maxChartAge     = 30 * 24 * time.Hour // The last good chart is served for this long if refreshes fail.
	unusedAfter     = 14 * 24 * time.Hour // Charts nobody requests for this long are deleted.
	touchEvery      = time.Hour           // Avoids a database write for every request.
	maxChartPages   = 5
	maxQueuedCharts = 50              // For each saved profile. Its other charts load when first requested.
	refreshPause    = 4 * time.Second // JustWatch has blocked a client that waited 1.5 seconds.
	maxRetryDelay   = time.Hour
)

var errEmptyChart = errors.New("source returned an empty chart")

// library answers chart requests from the database and refreshes the charts in use on a schedule.
// Only a chart's very first request waits for the source.
type library struct {
	source   chartSource
	store    *store
	interval time.Duration
	pause    time.Duration // Between background requests to a source.
	now      func() time.Time
	wake     func() // Asks the scheduler to check for new work.

	mu           sync.Mutex
	loads        map[string]*firstLoad
	storageFails bool // Set when a refresh could not be recorded, so that it is not repeated straight away.
}

type firstLoad struct {
	done chan struct{}
	page chartPage
	err  error
}

func newLibrary(source chartSource, db database, interval time.Duration) (*library, error) {
	store, err := newStore(db)
	if err != nil {
		return nil, err
	}
	return &library{
		source: source, store: store, interval: interval, pause: refreshPause,
		now: time.Now, wake: func() {}, loads: make(map[string]*firstLoad),
	}, nil
}

func refreshInterval() time.Duration {
	value := os.Getenv("TRENDIO_REFRESH_INTERVAL")
	if value == "" {
		return defaultInterval
	}
	interval, err := time.ParseDuration(value)
	if err != nil {
		log.Printf("TRENDIO_REFRESH_INTERVAL %q is not a duration such as 12h. Using %v.", value, defaultInterval)
		return defaultInterval
	}
	if interval < minimumInterval {
		log.Printf("TRENDIO_REFRESH_INTERVAL %q is too short. Using %v.", value, minimumInterval)
		return minimumInterval
	}
	return interval
}

func (c chartRequest) key() string {
	return c.id() + ":" + c.period.key
}

func (l *library) servable(f feed, now time.Time) bool {
	return !f.refreshedAt.IsZero() && now.Sub(f.refreshedAt) < maxChartAge
}

// chart returns the stored titles in rank order.
func (l *library) chart(ctx context.Context, request chartRequest) ([]chartTitle, error) {
	key, now := request.key(), l.now()
	f, _, err := l.store.feed(key)
	if err != nil {
		return nil, err
	}
	if now.Sub(f.requestedAt) >= touchEvery {
		if err := l.store.touch(request, now); err != nil {
			if !l.servable(f, now) {
				return nil, err
			}
			log.Printf("Recording that %s is in use: %v", key, err)
		}
	}
	if l.servable(f, now) {
		return l.store.titles(key)
	}
	if f.err != "" && now.Before(f.retryAt) {
		return nil, errors.New(f.err)
	}
	page, err := l.loadFirst(ctx, request)
	if err != nil {
		return nil, err
	}
	if page.next != "" {
		l.wake()
	}
	return page.titles, nil
}

// loadFirst fetches and stores the first page of a chart that is not in the database yet.
func (l *library) loadFirst(ctx context.Context, request chartRequest) (chartPage, error) {
	key := request.key()
	l.mu.Lock()
	if load := l.loads[key]; load != nil {
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return chartPage{}, ctx.Err()
		case <-load.done:
			return load.page, load.err
		}
	}
	load := &firstLoad{done: make(chan struct{})}
	l.loads[key] = load
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.loads, key)
		l.mu.Unlock()
		close(load.done)
	}()

	// Others may be waiting for this load, so it continues if this client disconnects.
	load.page, load.err = l.fetch(context.WithoutCancel(ctx), request, "")
	if load.err == nil {
		load.err = l.store.replace(key, [][]chartTitle{load.page.titles}, load.page.next == "", l.now())
	}
	if load.err != nil {
		l.fail(key, load.err)
	}
	return load.page, load.err
}

// fetch asks the source for a page, unless the source has told us to wait.
func (l *library) fetch(ctx context.Context, request chartRequest, cursor string) (chartPage, error) {
	until, err := l.store.pausedUntil(justWatchName)
	if err != nil {
		return chartPage{}, err
	}
	if l.now().Before(until) {
		return chartPage{}, &upstreamCooldown{until: until}
	}
	return l.source.chartPage(ctx, request, cursor)
}

func (l *library) fail(key string, cause error) {
	log.Printf("Refreshing %s: %v", key, cause)
	now := l.now()
	f, _, err := l.store.feed(key)
	if err == nil {
		delay := min(time.Minute<<min(f.failures, 10), maxRetryDelay)
		err = l.store.recordFailure(key, cause.Error(), now.Add(delay))
	}
	var cooldown *upstreamCooldown
	if err == nil && errors.As(cause, &cooldown) {
		err = l.store.pause(justWatchName, cooldown.until)
	}
	if err != nil {
		log.Printf("Recording a failed refresh of %s: %v", key, err)
		l.mu.Lock()
		l.storageFails = true
		l.mu.Unlock()
	}
}

// refreshDue refreshes the charts that are due, cleans the database, and returns when to run next.
// The zero time means there is nothing to refresh. A limit above 0 caps the requests to sources.
func (l *library) refreshDue(ctx context.Context, limit int) time.Time {
	l.mu.Lock()
	l.storageFails = false
	l.mu.Unlock()
	due, _, err := l.schedule()
	if err != nil {
		log.Printf("Listing charts to refresh: %v", err)
		return l.now().Add(maxRetryDelay)
	}
	requests := 0
	for _, key := range sortedKeys(due) {
		until, err := l.store.pausedUntil(justWatchName)
		if ctx.Err() != nil || err != nil || l.now().Before(until) || due[key].After(l.now()) ||
			limit > 0 && requests+maxChartPages > limit {
			break
		}
		requests += l.refresh(ctx, key)
		l.mu.Lock()
		stop := l.storageFails
		l.mu.Unlock()
		if stop {
			return l.now().Add(maxRetryDelay)
		}
	}
	if removed, err := l.store.clean(l.now()); err != nil {
		log.Printf("Cleaning the database: %v", err)
	} else if removed != (cleanup{}) {
		log.Printf("Cleaned the database: removed %d unused charts, %d pages of old titles, and %d title details",
			removed.charts, removed.pages, removed.details)
	}
	_, next, err := l.schedule()
	if err != nil {
		return l.now().Add(maxRetryDelay)
	}
	return next
}

// schedule returns when each chart is due, and when the next run should start.
func (l *library) schedule() (map[string]time.Time, time.Time, error) {
	feeds, err := l.store.feeds()
	if err != nil {
		return nil, time.Time{}, err
	}
	paused, err := l.store.pausedUntil(justWatchName)
	if err != nil {
		return nil, time.Time{}, err
	}
	now := l.now()
	due := make(map[string]time.Time)
	var next time.Time
	for key, f := range feeds {
		if !f.known || !f.requestedAt.After(now.Add(-unusedAfter)) {
			continue
		}
		at := f.retryAt
		if f.complete && f.refreshedAt.Add(l.interval).After(at) {
			at = f.refreshedAt.Add(l.interval)
		}
		due[key] = at
		for _, earliest := range []time.Time{now, paused} {
			if at.Before(earliest) {
				at = earliest
			}
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return due, next, nil
}

// refresh replaces one chart if every page loads, and returns how many requests it made.
func (l *library) refresh(ctx context.Context, key string) int {
	f, found, err := l.store.feed(key)
	if err != nil || !found {
		return 0
	}
	now := l.now()
	if f.complete && now.Before(f.refreshedAt.Add(l.interval)) {
		return 0 // A request loaded it while it waited its turn.
	}
	var pages [][]chartTitle
	seen := make(map[string]bool)
	cursor, requests, total := "", 0, 0
	for len(pages) < maxChartPages && !seen[cursor] {
		seen[cursor] = true
		if !sleep(ctx, l.pause) {
			return requests
		}
		requests++
		var page chartPage
		if len(pages) == 0 && !l.servable(f, now) {
			// Store the first page now, in case someone is waiting for it.
			page, err = l.loadFirst(ctx, f.request)
			if err != nil {
				return requests // loadFirst has recorded the failure.
			}
		} else if page, err = l.fetch(ctx, f.request, cursor); err != nil {
			l.fail(key, err)
			return requests
		}
		pages = append(pages, page.titles)
		total += len(page.titles)
		if page.next == "" {
			break
		}
		cursor = page.next
	}
	if total == 0 && l.servable(f, now) {
		if stored, err := l.store.titles(key); err != nil || len(stored) > 0 {
			l.fail(key, errEmptyChart)
			return requests
		}
	}
	if err := l.store.replace(key, pages, true, l.now()); err != nil {
		l.fail(key, err)
	}
	return requests
}

func sleep(ctx context.Context, pause time.Duration) bool {
	if pause <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(pause):
		return true
	}
}

// start refreshes charts in the background until ctx ends. Charts that came due while Trendio was off load first.
func (l *library) start(ctx context.Context) {
	signal := make(chan struct{}, 1)
	l.wake = func() {
		select {
		case signal <- struct{}{}:
		default:
		}
	}
	go func() {
		for ctx.Err() == nil {
			var timer <-chan time.Time
			if next := l.refreshDue(ctx, 0); !next.IsZero() {
				timer = time.After(max(time.Until(next), time.Second))
			}
			select {
			case <-ctx.Done():
			case <-signal:
			case <-timer:
			}
		}
	}()
}

func (l *library) queue(request chartRequest) error {
	return l.store.touch(request, l.now())
}

// queueProfile loads a profile's charts in the background, before Stremio asks for them.
func (l *library) queueProfile(profile preferences) error {
	charts := profile.charts()
	for _, request := range charts[:min(len(charts), maxQueuedCharts)] {
		if err := l.queue(request); err != nil {
			return err
		}
	}
	l.wake()
	return nil
}

type profileLister interface {
	list(context.Context) ([]preferences, error)
}

// queueSaved fills an empty database from the saved profiles, such as after an upgrade.
func (l *library) queueSaved(ctx context.Context, profiles profileLister) error {
	feeds, err := l.store.feeds()
	if err != nil || len(feeds) > 0 {
		return err
	}
	saved, err := profiles.list(ctx)
	if err != nil {
		return err
	}
	for _, profile := range saved {
		if err := l.queueProfile(profile); err != nil {
			return err
		}
	}
	return nil
}

// title returns details for a title that Stremio cannot look up by IMDb ID.
func (l *library) title(ctx context.Context, region country, media mediaType, id, sourceID string) (meta, error) {
	key := media.name + ":" + id
	stored, fetchedAt, err := l.store.details(key)
	if err != nil {
		return meta{}, err
	}
	now := l.now()
	if !fetchedAt.IsZero() && now.Sub(fetchedAt) < l.interval {
		return stored, nil
	}
	title, err := l.source.title(ctx, region, media, id, sourceID)
	if err == nil {
		return title, l.store.saveDetails(key, title, now)
	}
	if !fetchedAt.IsZero() && !errors.Is(err, errTitleGone) {
		return stored, nil
	}
	return meta{}, err
}

func (p preferences) charts() []chartRequest {
	var charts []chartRequest
	for _, country := range countries {
		for _, media := range mediaTypes {
			charts = append(charts, p.variants(country, media)...)
		}
	}
	return slices.Clip(charts)
}
