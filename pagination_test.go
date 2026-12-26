package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCatalogScrollsThroughStoredJustWatchPages(t *testing.T) {
	for _, ranking := range []string{"trending", "popular"} {
		t.Run(ranking, func(t *testing.T) {
			var requests atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				var payload struct {
					Query     string
					Variables struct {
						After  string
						Filter struct{ Packages []string }
						Offers struct{ Packages []string }
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decoding upstream query: %v", err)
				}
				netflix := []string{"nfx", "nfa", "nfk"}
				if !reflect.DeepEqual(payload.Variables.Filter.Packages, netflix) ||
					!reflect.DeepEqual(payload.Variables.Offers.Packages, netflix) {
					t.Errorf("provider dropdown did not scope the upstream request: %+v", payload.Variables)
				}
				feed := "streamingCharts"
				if ranking == "popular" {
					feed = "popularTitles"
				}
				if !strings.Contains(payload.Query, feed+"(") {
					t.Errorf("query does not request %s", feed)
				}
				start, end, next := 1, 80, "page2"
				switch payload.Variables.After {
				case "":
				case "page2":
					start, end, next = 79, 150, "page3"
				case "page3":
					start, end, next = 150, 170, ""
				default:
					t.Errorf("unexpected cursor: %q", payload.Variables.After)
					http.Error(w, "unknown cursor", http.StatusBadRequest)
					return
				}
				var edges []map[string]any
				for n := start; n <= end; n++ {
					genre := "act"
					if n%5 == 0 {
						genre = "cmy"
					}
					edges = append(edges, map[string]any{
						"streamingChartInfo": map[string]int{"rank": n},
						"node": map[string]any{
							"id": fmt.Sprintf("tm%d", n),
							"content": map[string]any{
								"title":       fmt.Sprintf("Title %d", n),
								"genres":      []map[string]string{{"shortName": genre}},
								"externalIds": map[string]string{"imdbId": fmt.Sprintf("tt%d", n)},
							},
							"offers": []map[string]any{{
								"monetizationType": "FLATRATE",
								"package":          map[string]string{"technicalName": "netflix"},
							}},
						},
					})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{feed: map[string]any{
					"edges":    edges,
					"pageInfo": map[string]any{"hasNextPage": next != "", "endCursor": next},
				}}})
			}))
			defer upstream.Close()
			charts := openTestLibrary(t, ":memory:", newJustWatch(upstream.URL, upstream.Client()), nil)
			handler := newAddon(charts, nil)
			profile := preferences{
				Countries: []string{"au"}, Types: []string{"movie"}, Genres: []string{"act"}, Rankings: []string{ranking},
			}
			base := profile.path() + "/catalog/movie/trendio-au-movie"
			if ranking == "popular" {
				base += "-popular"
			}
			var expected []string
			for n := 1; n <= 170; n++ {
				if n%5 != 0 {
					expected = append(expected, fmt.Sprintf("tt%d", n))
				}
			}
			for _, test := range []struct {
				suffix  string
				ids     []string
				loads   int32
				refresh bool
			}{
				{"/genre=Netflix.json", expected[:64], 1, false},
				{"/genre=Netflix.json", expected[:100], 4, true},
				{"/genre=Netflix&skip=100.json", expected[100:], 4, false},
				{"/genre=Netflix&skip=200.json", []string{}, 4, false},
			} {
				if test.refresh {
					charts.refreshDue(context.Background(), 0)
				}
				response := requestAddon(handler, base+test.suffix)
				if response.Code != http.StatusOK {
					t.Fatalf("%s: status = %d, body = %s", test.suffix, response.Code, response.Body)
				}
				var result struct{ Metas []meta }
				decodeResponse(t, response, &result)
				ids := make([]string, 0, len(result.Metas))
				for _, item := range result.Metas {
					ids = append(ids, item.ID)
				}
				if !reflect.DeepEqual(ids, test.ids) || requests.Load() != test.loads {
					t.Errorf("%s: got %v with %d requests, want %v with %d", test.suffix, ids, requests.Load(), test.ids, test.loads)
				}
			}
		})
	}
}
