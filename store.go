package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"
)

// database is SQLite, either in a local file or inside a Cloudflare Durable Object.
// Values come back as int64, string, or nil.
type database interface {
	query(statement string, args ...any) ([][]any, error)
	// compact returns space freed by deletes to the system.
	compact() error
}

// Times are Unix milliseconds, with 0 for never.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS feeds (
		key TEXT PRIMARY KEY,
		source TEXT NOT NULL,
		country TEXT NOT NULL,
		media TEXT NOT NULL,
		ranking TEXT NOT NULL,
		period TEXT NOT NULL,
		service TEXT NOT NULL,
		snapshot INTEGER NOT NULL DEFAULT 0,
		complete INTEGER NOT NULL DEFAULT 0,
		requested_at INTEGER NOT NULL,
		refreshed_at INTEGER NOT NULL DEFAULT 0,
		retry_at INTEGER NOT NULL DEFAULT 0,
		failures INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT ''
	) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS pages (
		feed TEXT NOT NULL,
		snapshot INTEGER NOT NULL,
		page INTEGER NOT NULL,
		titles TEXT NOT NULL,
		PRIMARY KEY (feed, snapshot, page)
	) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS sources (
		name TEXT PRIMARY KEY,
		paused_until INTEGER NOT NULL
	) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS details (
		id TEXT PRIMARY KEY,
		meta TEXT NOT NULL,
		fetched_at INTEGER NOT NULL
	) WITHOUT ROWID`,
}

// store keeps the last good copy of each chart. A chart's pages belong to a snapshot, and readers only see
// the snapshot its feed names, so a half-written refresh is never served.
type store struct {
	db           database
	mu           sync.Mutex // Held while a change spans several statements.
	lastSnapshot int64
}

type feed struct {
	request     chartRequest
	known       bool // False when this version no longer offers the chart.
	complete    bool
	requestedAt time.Time
	refreshedAt time.Time
	retryAt     time.Time
	failures    int
	err         string
}

type storedTitle struct {
	Meta   meta                 `json:"m"`
	Genres []string             `json:"g,omitempty"`
	Offers map[string]offerType `json:"o,omitempty"`
}

func newStore(db database) (*store, error) {
	for _, statement := range schema {
		if _, err := db.query(statement); err != nil {
			return nil, fmt.Errorf("creating tables: %w", err)
		}
	}
	return &store{db: db}, nil
}

func milliseconds(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMilliseconds(value any) time.Time {
	if ms, _ := value.(int64); ms != 0 {
		return time.UnixMilli(ms)
	}
	return time.Time{}
}

const feedColumns = `key, country, media, ranking, period, service, complete, requested_at, refreshed_at, retry_at, failures, error`

func feedFrom(row []any) (string, feed) {
	text := func(column int) string { value, _ := row[column].(string); return value }
	number := func(column int) int64 { value, _ := row[column].(int64); return value }
	f := feed{
		complete: number(6) != 0, requestedAt: fromMilliseconds(row[7]), refreshedAt: fromMilliseconds(row[8]),
		retryAt: fromMilliseconds(row[9]), failures: int(number(10)), err: text(11),
	}
	f.request.ranking = text(3)
	for _, country := range countries {
		if country.slug == text(1) {
			f.request.country = country
		}
	}
	for _, media := range mediaTypes {
		if media.name == text(2) {
			f.request.media = media
		}
	}
	for _, period := range chartPeriods {
		if period.key == text(4) {
			f.request.period = period
		}
	}
	for _, service := range providers {
		if service.key == text(5) && service.servedIn(f.request.country) {
			f.request.service = service
		}
	}
	f.known = f.request.key() == text(0) && hasChoice(rankings, f.request.ranking)
	return text(0), f
}

// feeds lists every stored chart by key.
func (s *store) feeds() (map[string]feed, error) {
	rows, err := s.db.query("SELECT " + feedColumns + " FROM feeds")
	if err != nil {
		return nil, err
	}
	feeds := make(map[string]feed, len(rows))
	for _, row := range rows {
		key, f := feedFrom(row)
		feeds[key] = f
	}
	return feeds, nil
}

func (s *store) feed(key string) (feed, bool, error) {
	rows, err := s.db.query("SELECT "+feedColumns+" FROM feeds WHERE key = ?", key)
	if err != nil || len(rows) == 0 {
		return feed{}, false, err
	}
	_, f := feedFrom(rows[0])
	return f, true, nil
}

// touch records that a chart is in use, adding it if it is new.
func (s *store) touch(request chartRequest, now time.Time) error {
	_, err := s.db.query(`INSERT INTO feeds (key, source, country, media, ranking, period, service, requested_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET requested_at = excluded.requested_at`,
		request.key(), justWatchName, request.country.slug, request.media.name, request.ranking,
		request.period.key, request.service.key, milliseconds(now))
	return err
}

func (s *store) titles(key string) ([]chartTitle, error) {
	rows, err := s.db.query(`SELECT pages.titles FROM feeds
		JOIN pages ON pages.feed = feeds.key AND pages.snapshot = feeds.snapshot
		WHERE feeds.key = ? ORDER BY pages.page`, key)
	if err != nil {
		return nil, err
	}
	var titles []chartTitle
	for _, row := range rows {
		text, _ := row[0].(string)
		var page []storedTitle
		if err := json.Unmarshal([]byte(text), &page); err != nil {
			return nil, fmt.Errorf("reading stored chart %s: %w", key, err)
		}
		for _, title := range page {
			titles = append(titles, chartTitle{meta: title.Meta, genres: title.Genres, offers: title.Offers})
		}
	}
	return titles, nil
}

// replace swaps in a new copy of a chart and deletes the old one, along with any titles that left the chart.
func (s *store) replace(key string, pages [][]chartTitle, complete bool, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSnapshot = max(s.lastSnapshot+1, now.UnixMilli(), time.Now().UnixMilli())
	for number, titles := range pages {
		stored := make([]storedTitle, 0, len(titles))
		for _, title := range titles {
			stored = append(stored, storedTitle{Meta: title.meta, Genres: title.genres, Offers: title.offers})
		}
		data, err := json.Marshal(stored)
		if err != nil {
			return err
		}
		if _, err := s.db.query("INSERT INTO pages (feed, snapshot, page, titles) VALUES (?, ?, ?, ?)",
			key, s.lastSnapshot, number, string(data)); err != nil {
			return err
		}
	}
	finished := 0
	if complete {
		finished = 1
	}
	if _, err := s.db.query(`UPDATE feeds SET snapshot = ?, complete = ?, refreshed_at = ?, retry_at = 0, failures = 0, error = ''
		WHERE key = ?`, s.lastSnapshot, finished, milliseconds(now), key); err != nil {
		return err
	}
	_, err := s.db.query("DELETE FROM pages WHERE feed = ? AND snapshot <> ?", key, s.lastSnapshot)
	return err
}

func (s *store) recordFailure(key, message string, retryAt time.Time) error {
	_, err := s.db.query("UPDATE feeds SET failures = failures + 1, retry_at = ?, error = ? WHERE key = ?",
		milliseconds(retryAt), message, key)
	return err
}

func (s *store) pause(source string, until time.Time) error {
	_, err := s.db.query(`INSERT INTO sources (name, paused_until) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET paused_until = max(paused_until, excluded.paused_until)`, source, milliseconds(until))
	return err
}

func (s *store) pausedUntil(source string) (time.Time, error) {
	rows, err := s.db.query("SELECT paused_until FROM sources WHERE name = ?", source)
	if err != nil || len(rows) == 0 {
		return time.Time{}, err
	}
	return fromMilliseconds(rows[0][0]), nil
}

func (s *store) details(id string) (meta, time.Time, error) {
	rows, err := s.db.query("SELECT meta, fetched_at FROM details WHERE id = ?", id)
	if err != nil || len(rows) == 0 {
		return meta{}, time.Time{}, err
	}
	var title meta
	text, _ := rows[0][0].(string)
	err = json.Unmarshal([]byte(text), &title)
	return title, fromMilliseconds(rows[0][1]), err
}

func (s *store) saveDetails(id string, title meta, now time.Time) error {
	data, err := json.Marshal(title)
	if err != nil {
		return err
	}
	_, err = s.db.query(`INSERT INTO details (id, meta, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET meta = excluded.meta, fetched_at = excluded.fetched_at`, id, string(data), milliseconds(now))
	return err
}

type cleanup struct{ charts, pages, details int }

// clean deletes charts nobody uses, charts too old to serve, titles that belong to neither, and unused title details.
func (s *store) clean(now time.Time) (cleanup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	feeds, err := s.feeds()
	if err != nil {
		return cleanup{}, err
	}
	var result cleanup
	for key, f := range feeds {
		if f.known && f.requestedAt.After(now.Add(-unusedAfter)) {
			continue
		}
		if _, err := s.db.query("DELETE FROM feeds WHERE key = ?", key); err != nil {
			return result, err
		}
		result.charts++
	}
	if _, err := s.db.query("UPDATE feeds SET refreshed_at = 0, complete = 0 WHERE refreshed_at > 0 AND refreshed_at <= ?",
		milliseconds(now.Add(-maxChartAge))); err != nil {
		return result, err
	}
	for _, step := range []struct {
		count     *int
		statement string
		args      []any
	}{
		{&result.pages, `DELETE FROM pages WHERE NOT EXISTS (
			SELECT 1 FROM feeds WHERE feeds.key = pages.feed AND feeds.snapshot = pages.snapshot AND feeds.refreshed_at > 0
		) RETURNING page`, nil},
		{&result.details, "DELETE FROM details WHERE fetched_at <= ? RETURNING id", []any{milliseconds(now.Add(-unusedAfter))}},
	} {
		rows, err := s.db.query(step.statement, step.args...)
		if err != nil {
			return result, err
		}
		*step.count = len(rows)
	}
	return result, s.db.compact()
}

// sortedKeys keeps refreshes in a stable order.
func sortedKeys(due map[string]time.Time) []string {
	keys := make([]string, 0, len(due))
	for key := range due {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if order := due[a].Compare(due[b]); order != 0 {
			return order
		}
		if a < b {
			return -1
		}
		return 1
	})
	return keys
}
