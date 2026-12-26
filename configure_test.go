package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestConfigureGeneratesReopenableInstallLink(t *testing.T) {
	handler := newTestAddon(t, nil, nil)
	page := requestAddon(handler, "/configure")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "United Kingdom") ||
		!strings.Contains(page.Body.String(), "Argentina") || !strings.Contains(page.Body.String(), "Generate install link") {
		t.Fatalf("configuration page = %d %s", page.Code, page.Body)
	}

	link := submitConfiguration(t, handler, url.Values{
		"country": {"br", "au", "br"}, "type": {"series"}, "period": {"1"},
		"access": {"free"}, "service-mode": {"exclude"}, "provider": {"tubi"}, "genre": {"doc"},
	})
	manifestURL := strings.Replace(link.Path, "/configure", "/manifest.json", 1)
	manifest := requestAddon(handler, manifestURL)
	if manifest.Code != http.StatusOK || manifest.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("configured manifest = %d %s", manifest.Code, manifest.Body)
	}
	var result struct {
		Types         []string
		Catalogs      []catalogManifest
		BehaviorHints map[string]bool
	}
	decodeResponse(t, manifest, &result)
	if !reflect.DeepEqual(result.Types, []string{"series"}) || len(result.Catalogs) != 2 ||
		result.Catalogs[0].ID != "trendio-au-series" || result.Catalogs[1].ID != "trendio-br-series" ||
		!strings.Contains(result.Catalogs[1].Name, "Weekly") || !result.BehaviorHints["configurable"] {
		t.Fatalf("unexpected configured manifest: %+v", result)
	}
	for _, extra := range result.Catalogs[0].Extra {
		if strings.Contains(strings.Join(extra.Options, ","), "Tubi") {
			t.Errorf("excluded provider still offered in Discover: %+v", extra)
		}
	}
	reopened := requestAddon(handler, link.Path)
	if reopened.Code != http.StatusOK || !strings.Contains(reopened.Body.String(), manifestURL) ||
		!strings.Contains(reopened.Body.String(), `name="country" type="checkbox" value="br" checked`) {
		t.Fatalf("reopened configuration did not preserve selections: %d", reopened.Code)
	}

	profilePath := strings.TrimSuffix(link.Path, "/configure")
	if got := requestAddon(handler, profilePath+"/catalog/movie/trendio-au-movie.json").Code; got != http.StatusNotFound {
		t.Errorf("unselected movie chart status = %d, want 404", got)
	}
	if got := requestAddon(handler, profilePath+"/catalog/series/trendio-de-series.json").Code; got != http.StatusNotFound {
		t.Errorf("unselected country status = %d, want 404", got)
	}
}

func TestConfigureDescribesServiceAvailability(t *testing.T) {
	page := requestAddon(newTestAddon(t, nil, nil), "/configure").Body.String()
	for _, want := range []string{
		`data-service="hulu" data-countries="US" data-missing="" data-offers="3"`,
		`data-service="netflix" data-countries="" data-missing="" data-offers="3"`,
		`data-service="itunes" data-countries="" data-missing="" data-offers="4"`,
		`data-service="max" data-countries="" data-missing="CA EG IN" data-offers="3"`,
		`name="country" type="checkbox" value="uk" checked data-code="GB"`,
		`name="access" type="radio" value="rent"  data-offers="4"`,
		`name="service-mode" type="radio" value="separate" checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("configuration page is missing %s", want)
		}
	}
}

func TestConfigureRejectsInvalidPreferences(t *testing.T) {
	handler := newTestAddon(t, nil, nil)
	for _, form := range []url.Values{
		{"type": {"movie"}, "period": {"0"}},
		{"type": {"movie"}, "country": {"XX"}, "period": {"0"}},
		{"type": {"movie"}, "country": {"au"}, "period": {"4"}},
		{"type": {"movie"}, "country": {"au"}, "period": {"0"}, "service-mode": {"exclude"}},
		{"type": {"movie"}, "country": {"au"}, "period": {"0"}, "service-mode": {"separate"}, "provider": {"hulu"}},
		{"type": {"movie"}, "country": {"pl"}, "period": {"0"}, "service-mode": {"separate"}, "provider": {"paramount"}},
	} {
		response := postConfiguration(handler, form)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `role="alert"`) {
			t.Errorf("invalid form %v returned %d", form, response.Code)
		}
	}
	for _, token := range []string{"!", strings.Repeat("a", maxProfileLength+1), (preferences{}).path()[3:]} {
		if status := requestAddon(handler, "/c/"+token+"/manifest.json").Code; status != http.StatusBadRequest {
			t.Errorf("invalid token status = %d, want 400", status)
		}
	}
}

func TestConfiguredCatalogFiltersSharedChart(t *testing.T) {
	var mu sync.Mutex
	loads := make(map[string]int)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Variables struct {
				Filter struct {
					Category string
					Packages []string
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("chart request: %v", err)
		}
		mu.Lock()
		filter := payload.Variables.Filter
		loads[filter.Category+":"+strings.Join(filter.Packages, ",")]++
		mu.Unlock()
		fmt.Fprint(w, `{"data":{"streamingCharts":{"edges":[
			{"streamingChartInfo":{"rank":1},"node":{"id":"tm1","content":{"title":"One","genres":[{"shortName":"act"}]},
				"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"netflixbasicwithads"}}]}},
			{"streamingChartInfo":{"rank":2},"node":{"id":"tm2","content":{"title":"Two","genres":[{"shortName":"act"}]},
				"offers":[{"monetizationType":"FLATRATE","package":{"technicalName":"netflix"}},
				{"monetizationType":"ADS","package":{"technicalName":"tubitv"}}]}},
			{"streamingChartInfo":{"rank":3},"node":{"id":"tm3","content":{"title":"Three","genres":[{"shortName":"act"}]},
				"offers":[{"monetizationType":"BUY","package":{"technicalName":"itunes"}}]}},
			{"streamingChartInfo":{"rank":4},"node":{"id":"tm4","content":{"title":"Four","genres":[{"shortName":"cmy"}]},
				"offers":[{"monetizationType":"FREE","package":{"technicalName":"tubitv"}}]}}
		]}}}`)
	}))
	defer upstream.Close()
	handler := newTestAddon(t, newJustWatch(upstream.URL, upstream.Client()), nil)
	chart := "/catalog/movie/trendio-au-movie"

	tests := []struct {
		name, suffix string
		profile      preferences
		want         []string
	}{
		{"free action excluding Netflix", ".json", preferences{Genres: []string{"act"}, Access: "free",
			ProviderMode: "exclude", Providers: []string{"netflix"}}, []string{"Two"}},
		{"only Netflix", ".json", preferences{ProviderMode: "include", Providers: []string{"netflix"}}, []string{"One", "Two"}},
		{"skip after filtering", "/skip=1.json", preferences{Access: "subscription"}, []string{"Two"}},
		{"rental discovered by store", "/genre=Apple%20TV%20Store.json", preferences{Access: "rent"}, []string{"Three"}},
		{"other period", ".json", preferences{Period: 1, Genres: []string{"act", "cmy"}}, []string{"One", "Two", "Three", "Four"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.profile.Countries = []string{"au"}
			test.profile.Types = []string{"movie"}
			response := requestAddon(handler, test.profile.path()+chart+test.suffix)
			if response.Code != http.StatusOK {
				t.Fatalf("catalog = %d %s", response.Code, response.Body)
			}
			var result struct{ Metas []meta }
			decodeResponse(t, response, &result)
			var names []string
			for _, title := range result.Metas {
				names = append(names, title.Name)
			}
			if !reflect.DeepEqual(names, test.want) {
				t.Errorf("catalog = %v, want %v", names, test.want)
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	if len(loads) != 3 || loads[justWatchCategories["daily"]+":"] != 1 ||
		loads[justWatchCategories["daily"]+":itu"] != 1 || loads[justWatchCategories["weekly"]+":"] != 1 {
		t.Fatalf("expected one shared request per period and provider, got %v", loads)
	}
}

func submitConfiguration(t *testing.T, handler http.Handler, values url.Values) *url.URL {
	t.Helper()
	response := postConfiguration(handler, values)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("configure POST = %d %s", response.Code, response.Body)
	}
	link, err := url.Parse(response.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(link.Path, "/c/") {
		t.Fatalf("invalid configuration redirect: %v (%v)", link, err)
	}
	return link
}

func postConfiguration(handler http.Handler, values url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/configure", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
