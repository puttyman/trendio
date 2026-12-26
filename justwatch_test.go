package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// An upstream problem must reach Stremio as an error. An empty chart would look like a working one.
func TestBrokenJustWatchRepliesAreErrors(t *testing.T) {
	for name, reply := range map[string]struct {
		status int
		body   string
	}{
		"bot challenge page": {http.StatusOK, "<!DOCTYPE html><title>Just a moment...</title>"},
		"renamed query":      {http.StatusOK, `{"errors":[{"message":"Cannot query field \"streamingCharts\""}],"data":null}`},
		"missing chart":      {http.StatusOK, `{"data":{}}`},
		"no data":            {http.StatusOK, `{}`},
		"changed type":       {http.StatusOK, `{"data":{"streamingCharts":{"edges":"none"}}}`},
		"server error":       {http.StatusInternalServerError, `{"data":{"streamingCharts":{"edges":[]}}}`},
		"cut short":          {http.StatusOK, `{"data":{"streamingCharts":`},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(reply.status)
				io.WriteString(w, reply.body)
			}))
			defer upstream.Close()
			handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
			response := requestAddon(handler, "/catalog/movie/trendio-au-movie.json")
			if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "metas") {
				t.Errorf("status = %d, body = %s", response.Code, response.Body)
			}
		})
	}
}

func TestBlockedJustWatchPausesWithoutRetryAfter(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	source := newJustWatch(upstream.URL, upstream.Client())
	_, err := source.chartPage(t.Context(), testRequest(0), "")
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("error = %v, want the status that caused the pause", err)
	}
	if pause := time.Until(source.resumeAt); pause < 14*time.Minute || pause > 15*time.Minute {
		t.Errorf("paused for %v, want 15 minutes", pause)
	}
}

func TestEveryServiceHasJustWatchCodes(t *testing.T) {
	names := make(map[string]bool)
	for _, key := range justWatchProviderKeys {
		names[key] = true
	}
	for _, service := range providers {
		if !service.retired() && (len(justWatchPackageCodes[service.key]) == 0 || !names[service.key]) {
			t.Errorf("%s has no JustWatch code or name", service.name)
		}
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
	handler := newTestAddon(t, source, nil)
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

func TestHighlyRatedCatalog(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Query     string
			Variables struct {
				Filter struct {
					ObjectTypes []string
					Packages    []string
					IMDbVotes   struct{ Min int }
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		filter := payload.Variables.Filter
		if !strings.Contains(payload.Query, "sortBy: IMDB_SCORE") || filter.IMDbVotes.Min != 5000 ||
			!slices.Equal(filter.ObjectTypes, []string{"SHOW"}) || !slices.Contains(filter.Packages, "stn") {
			t.Errorf("unexpected request: %+v\n%s", filter, payload.Query)
		}
		offer := `"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"stan"}}]`
		io.WriteString(w, `{"data":{"popularTitles":{"edges":[
			{"node":{"id":"ts1","content":{"title":"Best","externalIds":{"imdbId":"tt2"}},`+offer+`}},
			{"node":{"id":"ts2","content":{"title":"Second best","externalIds":{"imdbId":"tt1"}},`+offer+`}}]}}}`)
	}))
	defer upstream.Close()
	handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
	profile := preferences{
		Countries: []string{"au"}, Types: []string{"series"}, Period: 1,
		ProviderMode: "separate", Providers: []string{"stan"}, Rankings: []string{"rated"},
	}
	var manifest struct{ Catalogs []catalogManifest }
	decodeResponse(t, requestAddon(handler, profile.path()+"/manifest.json"), &manifest)
	if len(manifest.Catalogs) != 1 || manifest.Catalogs[0].ID != "trendio-au-series-stan-rated" ||
		manifest.Catalogs[0].Name != "Stan · Australia · Highly rated" {
		t.Fatalf("unexpected catalogs: %+v", manifest.Catalogs)
	}
	response := requestAddon(handler, profile.path()+"/catalog/series/trendio-au-series-stan-rated.json")
	var result struct{ Metas []meta }
	decodeResponse(t, response, &result)
	if len(result.Metas) != 2 || result.Metas[0].ID != "tt2" || result.Metas[1].ID != "tt1" {
		t.Errorf("titles are not in rating order: %+v", result.Metas)
	}
}

func TestHighlyRatedIsOffByDefault(t *testing.T) {
	for name, profile := range map[string]preferences{
		"default": defaultPreferences(), "setup": setupPreferences(), "older profile": {Rankings: []string{"trending", "popular"}},
	} {
		if profile.showsRanking("rated") {
			t.Errorf("%s profile shows Highly rated", name)
		}
	}
}
