package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSource serves numbered titles, two to a page.
type fakeSource struct {
	mu     sync.Mutex
	calls  []string
	pages  int
	prefix string
	err    error
	hold   chan struct{}
}

func (f *fakeSource) chartPage(_ context.Context, request chartRequest, cursor string) (chartPage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, request.id()+cursor)
	pages, prefix, err, hold := f.pages, f.prefix, f.err, f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if err != nil {
		return chartPage{}, err
	}
	number := 0
	fmt.Sscanf(cursor, "@%d", &number)
	var page chartPage
	for n := 1; n <= 2 && pages > 0; n++ {
		page.titles = append(page.titles, chartTitle{
			meta:   meta{ID: fmt.Sprintf("tt%s%d", prefix, number*2+n), Type: request.media.name, Name: "Title"},
			genres: []string{"act"}, offers: map[string]offerType{"netflix": subscription},
		})
	}
	if number+1 < pages {
		page.next = fmt.Sprintf("@%d", number+1)
	}
	return page, nil
}

func (f *fakeSource) title(_ context.Context, _ country, _ mediaType, addonID, _ string) (meta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, addonID)
	return meta{ID: addonID, Name: "Title"}, f.err
}

func (f *fakeSource) set(change func(*fakeSource)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeSource) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

type testClock struct{ now time.Time }

func (c *testClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func openTestLibrary(t *testing.T, path string, source chartSource, clock *testClock) *library {
	t.Helper()
	db, err := openDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.close() })
	charts, err := newLibrary(source, db, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	charts.pause = 0
	if clock != nil {
		charts.now = func() time.Time { return clock.now }
	}
	return charts
}

func newTestLibrary(t *testing.T, source chartSource) (*library, *testClock) {
	clock := &testClock{now: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)}
	return openTestLibrary(t, ":memory:", source, clock), clock
}

func newTestAddon(t *testing.T, source chartSource, profiles profileStore) http.Handler {
	t.Helper()
	return newAddon(openTestLibrary(t, ":memory:", source, nil), profiles)
}

func testRequest(service int) chartRequest {
	return chartRequest{country: countries[0], media: mediaTypes[0], ranking: "popular", service: providers[service]}
}

func chartIDs(t *testing.T, charts *library, request chartRequest) string {
	t.Helper()
	titles, err := charts.chart(context.Background(), request)
	if err != nil {
		return "error: " + err.Error()
	}
	var ids []string
	for _, title := range titles {
		ids = append(ids, title.meta.ID)
	}
	return strings.Join(ids, " ")
}

func wantIDs(t *testing.T, charts *library, request chartRequest, want string) {
	t.Helper()
	if got := chartIDs(t, charts, request); got != want {
		t.Errorf("chart = %q, want %q", got, want)
	}
}

func countRows(t *testing.T, charts *library, table string) int {
	t.Helper()
	rows, err := charts.store.db.query("SELECT COUNT(*) FROM " + table)
	if err != nil {
		t.Fatal(err)
	}
	return int(rows[0][0].(int64))
}

func TestFirstRequestLoadsOnePageThenRefreshCompletesIt(t *testing.T) {
	source := &fakeSource{pages: 9}
	charts, _ := newTestLibrary(t, source)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
	if calls := source.takeCalls(); len(calls) != 1 {
		t.Fatalf("first request made calls %v, want one", calls)
	}
	charts.refreshDue(context.Background(), 0)
	wantIDs(t, charts, testRequest(0), "tt1 tt2 tt3 tt4 tt5 tt6 tt7 tt8 tt9 tt10")
	if calls := source.takeCalls(); len(calls) != maxChartPages {
		t.Errorf("refresh made calls %v, want %d", calls, maxChartPages)
	}
}

func TestStoredChartsSurviveRestartWithoutScraping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trendio.db")
	clock := &testClock{now: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)}
	first := openTestLibrary(t, path, &fakeSource{pages: 2}, clock)
	wantIDs(t, first, testRequest(0), "tt1 tt2")
	first.refreshDue(context.Background(), 0)
	first.store.db.(*sqliteDatabase).close()

	clock.advance(23 * time.Hour)
	source := &fakeSource{err: errors.New("network is off")}
	second := openTestLibrary(t, path, source, clock)
	next := second.refreshDue(context.Background(), 0)
	wantIDs(t, second, testRequest(0), "tt1 tt2 tt3 tt4")
	if calls := source.takeCalls(); len(calls) != 0 {
		t.Errorf("restart inside the interval made calls %v", calls)
	}
	if want := clock.now.Add(time.Hour); !next.Equal(want) {
		t.Errorf("next refresh at %v, want %v", next, want)
	}
}

func TestDueChartIsReplacedOnlyByAGoodRefresh(t *testing.T) {
	source := &fakeSource{pages: 1}
	charts, clock := newTestLibrary(t, source)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")

	source.set(func(f *fakeSource) { f.err = errors.New("site changed") })
	clock.advance(25 * time.Hour)
	charts.refreshDue(context.Background(), 0)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")

	source.set(func(f *fakeSource) { f.err, f.pages = nil, 0 })
	clock.advance(2 * time.Hour)
	charts.refreshDue(context.Background(), 0)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")

	source.set(func(f *fakeSource) { f.pages, f.prefix = 1, "9" })
	clock.advance(2 * time.Hour)
	charts.refreshDue(context.Background(), 0)
	wantIDs(t, charts, testRequest(0), "tt91 tt92")
	if rows := countRows(t, charts, "pages"); rows != 1 {
		t.Errorf("%d stored pages, want the old chart's titles deleted", rows)
	}
}

func TestChartOlderThanThirtyDaysIsNotServed(t *testing.T) {
	source := &fakeSource{pages: 1}
	charts, clock := newTestLibrary(t, source)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
	source.set(func(f *fakeSource) { f.err = errors.New("site changed") })
	for range 6 {
		clock.advance(6 * 24 * time.Hour)
		chartIDs(t, charts, testRequest(0))
		charts.refreshDue(context.Background(), 0)
	}
	if got := chartIDs(t, charts, testRequest(0)); !strings.HasPrefix(got, "error") {
		t.Errorf("36-day-old chart was served: %s", got)
	}
	if rows := countRows(t, charts, "pages"); rows != 0 {
		t.Errorf("%d pages too old to serve were kept", rows)
	}
}

func TestSimultaneousFirstRequestsShareOneLoad(t *testing.T) {
	source := &fakeSource{pages: 1, hold: make(chan struct{})}
	charts, _ := newTestLibrary(t, source)
	var callers sync.WaitGroup
	for range 8 {
		callers.Go(func() { wantIDs(t, charts, testRequest(0), "tt1 tt2") })
	}
	time.Sleep(20 * time.Millisecond)
	close(source.hold)
	callers.Wait()
	if calls := source.takeCalls(); len(calls) != 1 {
		t.Errorf("calls = %v, want one", calls)
	}
}

func TestFailedFirstLoadIsNotRepeatedStraightAway(t *testing.T) {
	source := &fakeSource{err: errors.New("down")}
	charts, clock := newTestLibrary(t, source)
	chartIDs(t, charts, testRequest(0))
	wantIDs(t, charts, testRequest(0), "error: down")
	if calls := source.takeCalls(); len(calls) != 1 {
		t.Errorf("calls = %v, want one", calls)
	}
	source.set(func(f *fakeSource) { f.err, f.pages = nil, 1 })
	clock.advance(2 * time.Minute)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
}

func TestHousekeepingDeletesUnusedCharts(t *testing.T) {
	source := &fakeSource{pages: 1}
	charts, clock := newTestLibrary(t, source)
	chartIDs(t, charts, testRequest(0))
	chartIDs(t, charts, testRequest(1))
	if _, err := charts.title(context.Background(), countries[0], mediaTypes[0], "trendio:au:tm1", "tm1"); err != nil {
		t.Fatal(err)
	}
	for range 15 {
		clock.advance(24 * time.Hour)
		chartIDs(t, charts, testRequest(0)) // Only Netflix stays in use.
		charts.refreshDue(context.Background(), 0)
	}
	if feeds, pages, details := countRows(t, charts, "feeds"), countRows(t, charts, "pages"), countRows(t, charts, "details"); feeds != 1 || pages != 1 || details != 0 {
		t.Errorf("kept %d charts, %d pages and %d title details, want 1, 1 and 0", feeds, pages, details)
	}
	source.takeCalls()
	clock.advance(24 * time.Hour)
	charts.refreshDue(context.Background(), 0)
	if calls := source.takeCalls(); len(calls) != 1 {
		t.Errorf("calls = %v, want only the chart in use", calls)
	}
}

func TestSourcePauseSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trendio.db")
	clock := &testClock{now: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)}
	until := clock.now.Add(3 * time.Hour)
	first := openTestLibrary(t, path, &fakeSource{err: &upstreamCooldown{until: until}}, clock)
	chartIDs(t, first, testRequest(0))
	first.store.db.(*sqliteDatabase).close()

	source := &fakeSource{pages: 1}
	second := openTestLibrary(t, path, source, clock)
	clock.advance(2 * time.Hour)
	if next := second.refreshDue(context.Background(), 0); !next.Equal(until) {
		t.Errorf("next refresh at %v, want %v", next, until)
	}
	if got := chartIDs(t, second, testRequest(1)); !strings.HasPrefix(got, "error") {
		t.Errorf("chart = %s, want an error while paused", got)
	}
	if calls := source.takeCalls(); len(calls) != 0 {
		t.Errorf("paused source was called: %v", calls)
	}
	clock.advance(2 * time.Hour)
	wantIDs(t, second, testRequest(0), "tt1 tt2")
}

func TestRefreshStopsAtItsRequestLimit(t *testing.T) {
	source := &fakeSource{pages: 5}
	charts, clock := newTestLibrary(t, source)
	for service := range 4 {
		if err := charts.queue(testRequest(service)); err != nil {
			t.Fatal(err)
		}
	}
	next := charts.refreshDue(context.Background(), 10)
	if calls := source.takeCalls(); len(calls) != 10 {
		t.Errorf("made %d calls, want 10", len(calls))
	}
	if next.IsZero() || next.After(clock.now) {
		t.Errorf("next refresh at %v, want now", next)
	}
	charts.refreshDue(context.Background(), 10)
	if next := charts.refreshDue(context.Background(), 10); !next.Equal(clock.now.Add(24 * time.Hour)) {
		t.Errorf("next refresh at %v, want tomorrow", next)
	}
}

func TestSavingAProfileQueuesItsCharts(t *testing.T) {
	source := &fakeSource{pages: 1}
	charts, _ := newTestLibrary(t, source)
	woken := 0
	charts.wake = func() { woken++ }
	handler := newAddon(charts, fileProfiles{dir: t.TempDir()})
	submitConfiguration(t, handler, url.Values{
		"country": {"au"}, "type": {"movie"}, "period": {"0"}, "service-mode": {"separate"},
		"provider": {"netflix", "disney"}, "ranking": {"trending", "popular"},
	})
	if woken == 0 {
		t.Error("the refresher was not woken")
	}
	charts.refreshDue(context.Background(), 0)
	want := []string{"trendio-au-movie-netflix", "trendio-au-movie-netflix-popular", "trendio-au-movie-disney", "trendio-au-movie-disney-popular"}
	calls := source.takeCalls()
	seen := make(map[string]bool)
	for _, call := range calls {
		seen[call] = true
	}
	for _, id := range want {
		if !seen[id] {
			t.Errorf("%s was not queued: %v", id, calls)
		}
	}
	everything := url.Values{"period": {"0"}, "service-mode": {"separate"}, "ranking": {"trending", "popular"}, "type": {"movie", "series"}}
	for _, country := range countries {
		everything.Add("country", country.slug)
	}
	for _, service := range providers[:6] {
		everything.Add("provider", service.key)
	}
	submitConfiguration(t, handler, everything)
	if rows := countRows(t, charts, "feeds"); rows > maxQueuedCharts+len(want) {
		t.Errorf("one profile queued %d charts, want at most %d", rows, maxQueuedCharts)
	}
}

func TestSavedProfilesAreQueuedOnStartup(t *testing.T) {
	store := fileProfiles{dir: t.TempDir()}
	profile := preferences{Countries: []string{"au"}, Types: []string{"movie"}, ProviderMode: "separate", Providers: []string{"netflix"}}
	if _, err := saveProfile(context.Background(), store, "", profile); err != nil {
		t.Fatal(err)
	}
	source := &fakeSource{pages: 1}
	charts, _ := newTestLibrary(t, source)
	if err := charts.queueSaved(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	charts.refreshDue(context.Background(), 0)
	if calls := source.takeCalls(); !reflect.DeepEqual(calls, []string{"trendio-au-movie-netflix"}) {
		t.Errorf("startup refreshed %v", calls)
	}
}

func TestTitleDetailsAreStored(t *testing.T) {
	source := &fakeSource{}
	charts, clock := newTestLibrary(t, source)
	get := func() (meta, error) {
		return charts.title(context.Background(), countries[0], mediaTypes[0], "trendio:au:tm1", "tm1")
	}
	for range 3 {
		if title, err := get(); err != nil || title.Name != "Title" {
			t.Fatalf("title = %+v, %v", title, err)
		}
	}
	if calls := source.takeCalls(); len(calls) != 1 {
		t.Errorf("calls = %v, want one", calls)
	}
	source.set(func(f *fakeSource) { f.err = errors.New("down") })
	clock.advance(25 * time.Hour)
	if title, err := get(); err != nil || title.Name != "Title" {
		t.Errorf("stored title was not used while the source is down: %+v, %v", title, err)
	}
}

func TestBackgroundRefresherRunsWhenWoken(t *testing.T) {
	source := &fakeSource{pages: 3}
	charts := openTestLibrary(t, ":memory:", source, nil)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	charts.start(ctx)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
	deadline := time.Now().Add(5 * time.Second)
	for chartIDs(t, charts, testRequest(0)) != "tt1 tt2 tt3 tt4 tt5 tt6" {
		if time.Now().After(deadline) {
			t.Fatal("the background refresh did not complete the chart")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRefreshInterval(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"": 24 * time.Hour, "6h": 6 * time.Hour, "90m": 90 * time.Minute,
		"5m": time.Hour, "daily": 24 * time.Hour, "-2h": time.Hour,
	} {
		t.Setenv("TRENDIO_REFRESH_INTERVAL", value)
		if got := refreshInterval(); got != want {
			t.Errorf("interval %q = %v, want %v", value, got, want)
		}
	}
}

// readOnlyDatabase fails every change, like a full disk or a spent Cloudflare quota.
type readOnlyDatabase struct{ database }

func (d readOnlyDatabase) query(statement string, args ...any) ([][]any, error) {
	if !strings.HasPrefix(statement, "SELECT") {
		return nil, errors.New("database is read-only")
	}
	return d.database.query(statement, args...)
}

func TestUnwritableDatabaseServesChartsWithoutHammeringTheSource(t *testing.T) {
	source := &fakeSource{pages: 1}
	charts, clock := newTestLibrary(t, source)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
	for service := 1; service < 5; service++ {
		if err := charts.queue(testRequest(service)); err != nil {
			t.Fatal(err)
		}
	}
	source.takeCalls()
	charts.store.db = readOnlyDatabase{charts.store.db}
	clock.advance(2 * time.Hour)
	wantIDs(t, charts, testRequest(0), "tt1 tt2")
	next := charts.refreshDue(context.Background(), 0)
	if wait := next.Sub(clock.now); wait < time.Hour {
		t.Errorf("retrying in %v, want at least an hour", wait)
	}
	if calls := source.takeCalls(); len(calls) > 1 {
		t.Errorf("made %d calls that could not be stored", len(calls))
	}
}

func TestHousekeepingShrinksTheDatabaseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trendio.db")
	clock := &testClock{now: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)}
	charts := openTestLibrary(t, path, &fakeSource{pages: 1}, clock)
	size := func() int64 {
		if _, err := charts.store.db.query("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	if err := charts.queue(testRequest(0)); err != nil {
		t.Fatal(err)
	}
	long := chartTitle{meta: meta{Name: strings.Repeat("x", 1<<20)}}
	if err := charts.store.replace(testRequest(0).key(), [][]chartTitle{{long}}, true, clock.now); err != nil {
		t.Fatal(err)
	}
	before := size()
	clock.advance(15 * 24 * time.Hour)
	charts.refreshDue(context.Background(), 0)
	if after := size(); before < 1<<20 || after > before/10 {
		t.Errorf("database went from %d to %d bytes, want the space returned", before, after)
	}
}
