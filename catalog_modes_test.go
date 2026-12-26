package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestIndividualServiceRankings(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload struct {
			Query     string
			Variables struct {
				Country string
				Filter  struct {
					Category string
					Packages []string
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("cannot decode chart query: %v", err)
		}
		if payload.Variables.Country != "US" || !reflect.DeepEqual(payload.Variables.Filter.Packages, []string{"hlu"}) {
			t.Errorf("wrong provider or market: %+v", payload.Variables)
		}
		if strings.Contains(payload.Query, "sortBy: POPULAR") {
			io.WriteString(w, `{"data":{"popularTitles":{"edges":[
			  {"node":{"id":"tm2","content":{"title":"Popular title"},"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"hulu"}}]}}
			]}}}`)
			return
		}
		if payload.Variables.Filter.Category != justWatchCategories["weekly"] {
			t.Errorf("wrong trending period: %s", payload.Variables.Filter.Category)
		}
		io.WriteString(w, `{"data":{"streamingCharts":{"edges":[
		  {"streamingChartInfo":{"rank":120},"node":{"id":"tm1","content":{"title":"Trending title"},"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"hulu"}}]}},
		  {"streamingChartInfo":{"rank":130},"node":{"id":"tm3","content":{"title":"Other service"},"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"netflix"}}]}}
		]}}}`)
	}))
	defer upstream.Close()
	handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
	profile := preferences{
		Countries: []string{"us", "au"}, Types: []string{"movie"}, Period: 1,
		ProviderMode: "separate", Providers: []string{"hulu"}, Rankings: []string{"trending", "popular"},
	}
	var manifest struct{ Catalogs []catalogManifest }
	decodeResponse(t, requestAddon(handler, profile.path()+"/manifest.json"), &manifest)
	if len(manifest.Catalogs) != 2 || manifest.Catalogs[0].Name != "Hulu · United States · Weekly Trending" ||
		manifest.Catalogs[1].Name != "Hulu · United States · Popular" {
		t.Fatalf("unexpected personalized catalogs: %+v", manifest.Catalogs)
	}
	for i, name := range []string{"Trending title", "Popular title"} {
		var result struct{ Metas []meta }
		path := profile.path() + "/catalog/movie/" + manifest.Catalogs[i].ID + ".json"
		response := requestAddon(handler, path)
		if response.Code != http.StatusOK {
			t.Fatalf("catalog %s: %d %s", path, response.Code, response.Body)
		}
		decodeResponse(t, response, &result)
		if len(result.Metas) != 1 || result.Metas[0].Name != name {
			t.Errorf("catalog %s contained %+v", path, result.Metas)
		}
	}
	if got := requestAddon(handler, profile.path()+"/catalog/movie/trendio-us-movie.json").Code; got != http.StatusNotFound {
		t.Errorf("unselected combined catalog returned %d", got)
	}
	if count := requests.Load(); count != 2 {
		t.Errorf("got %d upstream requests, want 2 distinct ranks", count)
	}
}

func TestSavedProfileCanChangeCatalogsAtSameURL(t *testing.T) {
	store := fileProfiles{dir: t.TempDir()}
	handler := newTestAddon(t, nil, store)
	link := submitConfiguration(t, handler, url.Values{
		"country": {"au"}, "type": {"movie"}, "period": {"0"},
		"service-mode": {"separate"}, "provider": {"netflix"}, "ranking": {"trending"},
	})
	if !strings.HasPrefix(link.Path, "/c/p_") {
		t.Fatalf("not a saved profile: %s", link.Path)
	}
	manifestPath := strings.TrimSuffix(link.Path, "/configure") + "/manifest.json"
	handler = newTestAddon(t, nil, store)
	initial := requestAddon(handler, manifestPath)
	if initial.Code != http.StatusOK || !strings.Contains(initial.Body.String(), "Netflix · Australia · Trending") {
		t.Fatalf("saved profile did not survive server restart: %s", initial.Body)
	}
	update := url.Values{
		"country": {"au"}, "type": {"movie"}, "period": {"0"},
		"service-mode": {"separate"}, "provider": {"disney"}, "ranking": {"popular"},
	}
	post := httptest.NewRequest(http.MethodPost, link.Path, strings.NewReader(update.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	edited := httptest.NewRecorder()
	handler.ServeHTTP(edited, post)
	if edited.Code != http.StatusSeeOther || edited.Header().Get("Location") != link.Path+"#install" {
		t.Fatalf("editing changed the profile URL: %d %s", edited.Code, edited.Header().Get("Location"))
	}
	refreshed := requestAddon(handler, manifestPath)
	if refreshed.Code != http.StatusOK || !strings.Contains(refreshed.Body.String(), "Disney+ · Australia · Popular") ||
		strings.Contains(refreshed.Body.String(), "Netflix") {
		t.Fatalf("stale manifest after edit: %s", refreshed.Body)
	}
}
