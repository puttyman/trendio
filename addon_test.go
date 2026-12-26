package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestManifest(t *testing.T) {
	handler := newTestAddon(t, nil, nil)
	response := requestAddon(handler, "/manifest.json")
	if response.Code != http.StatusOK || response.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("manifest status = %d, headers = %v", response.Code, response.Header())
	}
	var manifest struct {
		Catalogs []catalogManifest
	}
	decodeResponse(t, response, &manifest)
	want := map[string]string{
		"trendio-au-movie": "movie", "trendio-us-movie": "movie", "trendio-uk-movie": "movie",
		"trendio-au-series": "series", "trendio-us-series": "series", "trendio-uk-series": "series",
	}
	for _, catalog := range manifest.Catalogs {
		if want[catalog.ID] != catalog.Type || len(catalog.Extra) != 2 ||
			catalog.Extra[0].Name != "genre" || len(catalog.Extra[0].Options) == 0 ||
			catalog.Extra[1].Name != "skip" {
			t.Fatalf("unexpected catalog: %+v", catalog)
		}
		delete(want, catalog.ID)
	}
	if len(want) > 0 {
		t.Fatalf("missing catalogs: %v", want)
	}
}

func TestCatalogRankAndProviderFilters(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload struct {
			Variables struct {
				Country string
				First   int
				Filter  map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decoding chart request: %v", err)
		}
		v := payload.Variables
		if r.Method != "POST" || v.Country != "AU" || v.First != 100 ||
			v.Filter["objectType"] != "MOVIE" || v.Filter["category"] != "DAILY_POPULARITY_SAME_CONTENT_TYPE" {
			t.Errorf("unexpected chart request: %s %+v", r.Method, v)
		}
		io.WriteString(w, `{"data":{"streamingCharts":{"edges":[
			{"streamingChartInfo":{"rank":3},"node":{"id":"tm3","content":{"title":"Third",
				"externalIds":{"imdbId":"tt103"}},"offers":[{"monetizationType":"BUY",
				"package":{"technicalName":"amazonprimevideo"}}]}},
			{"streamingChartInfo":{"rank":1},"node":{"id":"tm1","content":{"title":"First",
				"externalIds":{"imdbId":"tt101"},"posterUrl":"/poster/1/s332/first.jpg",
				"originalReleaseYear":2026},"offers":[{"monetizationType":"FLATRATE",
				"package":{"technicalName":"amazonprimevideo"}}]}},
			{"streamingChartInfo":{"rank":2},"node":{"id":"tm2","content":{"title":"Second"},
				"offers":[{"monetizationType":"ADS","package":{"technicalName":"amazonprimevideowithads"}},
				{"monetizationType":"FLATRATE","package":{"technicalName":"disneyplus"}}]}},
			{"streamingChartInfo":{"rank":4},"node":{"id":"tm4","content":{"title":"Duplicate",
				"externalIds":{"imdbId":"tt101"}}}}
		]}}}`)
	}))
	defer upstream.Close()
	handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
	base := "/catalog/movie/trendio-au-movie"
	tests := []struct {
		suffix string
		want   []string
	}{
		{".json", []string{"tt101", "trendio:au:tm2", "tt103"}},
		{"/genre=Prime%20Video.json", []string{"tt101", "trendio:au:tm2"}},
		{"/genre=Disney%2B.json", []string{"trendio:au:tm2"}},
		{"/genre=Prime+Video&skip=1.json", []string{"trendio:au:tm2"}},
		{"/skip=100.json", []string{}},
	}
	for _, test := range tests {
		t.Run(test.suffix, func(t *testing.T) {
			response := requestAddon(handler, base+test.suffix)
			if response.Code != http.StatusOK {
				t.Fatalf("catalog status = %d, body = %s", response.Code, response.Body)
			}
			var result struct{ Metas []meta }
			decodeResponse(t, response, &result)
			if result.Metas == nil {
				t.Fatal("expected a JSON array of metas")
			}
			ids := make([]string, 0, len(result.Metas))
			for _, meta := range result.Metas {
				ids = append(ids, meta.ID)
				if meta.ID == "tt101" && (meta.Poster != posterHost+"/poster/1/s332/first.jpg" || meta.ReleaseInfo != "2026") {
					t.Errorf("unexpected poster or year: %+v", meta)
				}
			}
			if !reflect.DeepEqual(ids, test.want) {
				t.Fatalf("got %v, want %v", ids, test.want)
			}
		})
	}
	if count := requests.Load(); count != 3 {
		t.Fatalf("upstream requests = %d, want one combined chart and two provider charts", count)
	}
	for path, want := range map[string]int{
		base + "/skip=-1.json":                  http.StatusBadRequest,
		base + "/genre=BBC%20iPlayer.json":      http.StatusBadRequest,
		"/catalog/series/trendio-au-movie.json": http.StatusNotFound,
	} {
		if got := requestAddon(handler, path).Code; got != want {
			t.Errorf("%s status = %d, want %d", path, got, want)
		}
	}
}

func TestFallbackTitleWithoutLoadingChart(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Query     string
			Variables map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decoding title request: %v", err)
		}
		if !strings.Contains(payload.Query, "TrendioTitle") ||
			payload.Variables["country"] != "GB" || payload.Variables["id"] != "ts22" {
			t.Errorf("unexpected title request: %v", payload.Variables)
		}
		io.WriteString(w, `{"data":{"node":{"id":"ts22","content":{
			"title":"Example Series","fullPath":"/uk/tv-series/example","shortDescription":"An example."}}}}`)
	}))
	defer upstream.Close()
	handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
	response := requestAddon(handler, "/meta/series/trendio%3Auk%3Ats22.json")
	if response.Code != http.StatusOK {
		t.Fatalf("fallback title status = %d, body = %s", response.Code, response.Body)
	}
	var result struct{ Meta meta }
	decodeResponse(t, response, &result)
	if result.Meta.ID != "trendio:uk:ts22" || result.Meta.Type != "series" ||
		result.Meta.Description != "An example." || len(result.Meta.Links) != 1 ||
		result.Meta.Links[0].URL != justWatchURL+"/uk/tv-series/example" {
		t.Fatalf("unexpected fallback metadata: %+v", result.Meta)
	}
	if got := requestAddon(handler, "/meta/movie/trendio:uk:ts22.json").Code; got != http.StatusNotFound {
		t.Errorf("wrong type status = %d, want 404", got)
	}
}

func requestAddon(handler http.Handler, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	return response
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder, data any) {
	t.Helper()
	if err := json.NewDecoder(response.Body).Decode(data); err != nil {
		t.Fatal(err)
	}
}
