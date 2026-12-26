package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
			handler := newAddon(newJustWatch(upstream.URL, upstream.Client()), nil)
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
	requestAddon(newAddon(source, nil), "/catalog/movie/trendio-au-movie.json")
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
