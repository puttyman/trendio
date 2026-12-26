//go:build live

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveJustWatch(t *testing.T) {
	source := newJustWatch(justWatchEndpoint(), &http.Client{})
	australia, movies, series := countries[0], mediaTypes[0], mediaTypes[1]
	netflix := providers[0]

	t.Run("trending", func(t *testing.T) {
		for _, period := range chartPeriods {
			checkLiveChart(t, source, chartRequest{
				country: australia, media: movies, period: period, ranking: "trending", service: netflix,
			}, "", 50)
		}
	})

	t.Run("popular and pages", func(t *testing.T) {
		request := chartRequest{country: australia, media: series, ranking: "popular", service: netflix}
		first := checkLiveChart(t, source, request, "", 50)
		if first.next == "" {
			t.Fatal("the first page has no cursor for the next one")
		}
		second := checkLiveChart(t, source, request, first.next, 50)
		if first.titles[0].meta.ID == second.titles[0].meta.ID {
			t.Error("the second page repeats the first")
		}
	})

	t.Run("all services", func(t *testing.T) {
		checkLiveChart(t, source, chartRequest{country: australia, media: movies, ranking: "popular"}, "", 50)
	})

	t.Run("highly rated", func(t *testing.T) {
		request := chartRequest{country: australia, media: movies, ranking: "rated", service: netflix}
		checkLiveChart(t, source, request, "", 50)
		time.Sleep(livePause)
		var data struct {
			PopularTitles struct {
				Edges []struct {
					Node struct {
						Content struct {
							Title   string
							Scoring struct{ IMDbScore, IMDbVotes float64 }
						}
					}
				}
			}
		}
		query := strings.Replace(titlesQuery("IMDB_SCORE"), "originalReleaseYear", "originalReleaseYear scoring { imdbScore imdbVotes }", 1)
		variables := map[string]any{
			"country": "AU", "first": 30, "after": "", "offers": map[string]any{},
			"filter": map[string]any{"objectTypes": []string{"MOVIE"}, "imdbVotes": map[string]int{"min": minimumVotes}},
		}
		if err := source.query(context.Background(), query, variables, &data); err != nil {
			t.Fatal(err)
		}
		previous := 10.0
		for _, edge := range data.PopularTitles.Edges {
			title := edge.Node.Content
			if title.Scoring.IMDbScore == 0 || title.Scoring.IMDbScore > previous || title.Scoring.IMDbVotes < minimumVotes {
				t.Errorf("%s is out of order or has too few votes: %+v after %v", title.Title, title.Scoring, previous)
			}
			previous = title.Scoring.IMDbScore
		}
	})

	t.Run("title details", func(t *testing.T) {
		time.Sleep(livePause)
		var data struct {
			PopularTitles struct {
				Edges []struct{ Node struct{ ID string } }
			}
		}
		const query = `query TrendioTopTitle { popularTitles(country: AU, filter: {objectTypes: [MOVIE]}, first: 1, sortBy: POPULAR) {
			edges { node { ... on Movie { id } } }
		} }`
		if err := source.query(context.Background(), query, nil, &data); err != nil || len(data.PopularTitles.Edges) != 1 {
			t.Fatalf("finding a title: %v, %+v", err, data)
		}
		id := data.PopularTitles.Edges[0].Node.ID
		time.Sleep(livePause)
		title, err := source.title(context.Background(), australia, movies, "trendio:au:"+id, id)
		if err != nil {
			t.Fatal(err)
		}
		if title.Name == "" || title.Description == "" || title.Poster == "" || len(title.Links) != 1 {
			t.Errorf("incomplete title details: %+v", title)
		}
	})

	// A renamed service code does not cause an error. Its charts just come back empty, so ask for every
	// service that setup offers in each country, with one request per country. Each day covers a third of the
	// countries to keep the number of requests down. Set TRENDIO_LIVE_ALL=1 to check all of them.
	t.Run("every service has titles", func(t *testing.T) {
		for index, country := range countries {
			if os.Getenv("TRENDIO_LIVE_ALL") == "" && index%3 != time.Now().UTC().YearDay()%3 {
				continue
			}
			var fields strings.Builder
			var offered []provider
			for _, service := range providers {
				if service.servedIn(country) {
					offered = append(offered, service)
					codes, _ := json.Marshal(justWatchPackageCodes[service.key])
					fmt.Fprintf(&fields, `%s: popularTitles(country: $country, filter: {packages: %s}, first: 3, sortBy: POPULAR) {
						totalCount
						edges { node { ... on MovieOrShow {
							offers(country: $country, platform: WEB, filter: {packages: %s}) { package { technicalName } }
						} } }
					}
					`, service.key, codes, codes)
				}
			}
			time.Sleep(livePause)
			var results map[string]struct {
				TotalCount int
				Edges      []struct{ Node titleNode }
			}
			query := "query TrendioServices($country: Country!) {\n" + fields.String() + "}"
			if err := source.query(context.Background(), query, map[string]any{"country": country.code}, &results); err != nil {
				t.Fatalf("%s: %v", country.name, err)
			}
			for _, service := range offered {
				result := results[service.key]
				if result.TotalCount < 10 {
					t.Errorf("%s in %s: only %d titles for codes %v", service.name, country.name,
						result.TotalCount, justWatchPackageCodes[service.key])
					continue
				}
				var names []string
				recognised := false
				for _, edge := range result.Edges {
					for _, offer := range edge.Node.Offers {
						names = append(names, offer.Package.TechnicalName)
						recognised = recognised || justWatchProviderKeys[offer.Package.TechnicalName] == service.key
					}
				}
				if !recognised {
					t.Errorf("%s in %s: offers use unknown service names %v", service.name, country.name, names)
				}
			}
		}
	})
}
