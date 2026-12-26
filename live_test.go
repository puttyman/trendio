//go:build live

package main

import (
	"context"
	"testing"
	"time"
)

// Live checks call the real sites, so they are excluded from the normal test run. Name each one
// TestLive<Source> and add <Source> to .github/workflows/source-checks.yml.

// livePause keeps the checks slow. JustWatch has blocked GitHub for sending 18 requests in 30 seconds.
const livePause = 4 * time.Second

// checkLiveChart fails when a chart loads but no longer carries the data Stremio needs.
func checkLiveChart(t *testing.T, source chartSource, request chartRequest, cursor string, minimum int) chartPage {
	t.Helper()
	time.Sleep(livePause)
	page, err := source.chartPage(context.Background(), request, cursor)
	if err != nil {
		t.Fatalf("%s: %v", request.name(), err)
	}
	total := len(page.titles)
	if total < minimum {
		t.Fatalf("%s: got %d titles, want at least %d", request.name(), total, minimum)
	}
	var ids, posters, years, genres, offers int
	for _, title := range page.titles {
		if imdbID.MatchString(title.meta.ID) {
			ids++
		}
		if title.meta.Poster != "" {
			posters++
		}
		if title.meta.ReleaseInfo != "" {
			years++
		}
		if len(title.genres) > 0 {
			genres++
		}
		if request.service.key == "" && len(title.offers) > 0 || title.offers[request.service.key] != 0 {
			offers++
		}
	}
	t.Logf("%s: %d titles, %d IMDb IDs, %d posters, %d years, %d with genres, %d with offers",
		request.name(), total, ids, posters, years, genres, offers)
	for field, count := range map[string]int{
		"IMDb IDs": ids, "posters": posters, "release years": years, "genres": genres, "offers": offers,
	} {
		if count*10 < total*8 {
			t.Errorf("%s: only %d of %d titles have %s", request.name(), count, total, field)
		}
	}
	return page
}
