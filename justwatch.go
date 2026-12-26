package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	chartSize     = 100
	justWatchURL  = "https://www.justwatch.com"
	posterHost    = "https://images.justwatch.com"
	sourceTimeout = 8 * time.Second
)

const chartQuery = `
query TrendyChart($country: Country!, $filter: StreamingChartsFilter!, $first: Int!) {
  streamingCharts(country: $country, filter: $filter, first: $first, after: "") {
    edges {
      streamingChartInfo { rank }
      node {
        ... on Movie {
          id
          content(country: $country, language: en) {
            title
            originalReleaseYear
            genres { shortName }
            posterUrl(profile: S332, format: JPG)
            externalIds { imdbId }
          }
          offers(country: $country, platform: WEB, filter: { preAffiliate: true }) {
            monetizationType
            package { technicalName }
          }
        }
        ... on Show {
          id
          content(country: $country, language: en) {
            title
            originalReleaseYear
            genres { shortName }
            posterUrl(profile: S332, format: JPG)
            externalIds { imdbId }
          }
          offers(country: $country, platform: WEB, filter: { preAffiliate: true }) {
            monetizationType
            package { technicalName }
          }
        }
      }
    }
  }
}`

const titleQuery = `
query TrendyTitle($country: Country!, $id: ID!) {
  node(id: $id) {
    ... on Movie {
      id
      content(country: $country, language: en) {
        title
        fullPath
        shortDescription
        originalReleaseYear
        posterUrl(profile: S332, format: JPG)
      }
    }
    ... on Show {
      id
      content(country: $country, language: en) {
        title
        fullPath
        shortDescription
        originalReleaseYear
        posterUrl(profile: S332, format: JPG)
      }
    }
  }
}`

var (
	imdbID       = regexp.MustCompile(`^tt[0-9]+$`)
	justWatchID  = regexp.MustCompile(`^t[ms][0-9]+$`)
	errTitleGone = errors.New("no JustWatch title found")
)

type justWatch struct {
	endpoint string
	client   *http.Client
	slots    chan struct{}
	mu       sync.Mutex
	resumeAt time.Time
}

type upstreamCooldown struct {
	until time.Time
}

func (e *upstreamCooldown) Error() string {
	return "JustWatch access paused until " + e.until.UTC().Format(time.RFC3339)
}

func newJustWatch(endpoint string, client *http.Client) *justWatch {
	return &justWatch{endpoint: endpoint, client: client, slots: make(chan struct{}, 2)}
}

type titleNode struct {
	ID      string
	Content struct {
		Title               string
		FullPath            string
		ShortDescription    string
		OriginalReleaseYear int
		PosterURL           string
		Genres              []struct{ ShortName string }
		ExternalIDs         struct {
			IMDbID string
		}
	}
	Offers []struct {
		MonetizationType string
		Package          struct {
			TechnicalName string
		}
	}
}

type chartTitle struct {
	meta   meta
	genres []string
	offers map[string]offerType
}

func (j *justWatch) chart(country country, media mediaType, period chartPeriod) ([]chartTitle, error) {
	var data struct {
		StreamingCharts struct {
			Edges []struct {
				StreamingChartInfo struct {
					Rank int
				}
				Node titleNode
			}
		}
	}
	variables := map[string]any{
		"country": country.code,
		"first":   chartSize,
		"filter": map[string]string{
			"category":   period.category,
			"objectType": media.objectType,
		},
	}
	if err := j.query(context.Background(), chartQuery, variables, &data); err != nil {
		return nil, fmt.Errorf("JustWatch %s %s chart: %w", country.code, media.name, err)
	}

	edges := data.StreamingCharts.Edges
	sort.SliceStable(edges, func(i, k int) bool {
		return edges[i].StreamingChartInfo.Rank < edges[k].StreamingChartInfo.Rank
	})
	titles := make([]chartTitle, 0, len(edges))
	seen := make(map[string]bool, len(edges))
	for _, edge := range edges {
		node := edge.Node
		rank := edge.StreamingChartInfo.Rank
		if node.Content.Title == "" || !justWatchID.MatchString(node.ID) ||
			!strings.HasPrefix(node.ID, media.nodePrefix) || rank < 1 || rank > chartSize {
			continue
		}
		id := node.Content.ExternalIDs.IMDbID
		if !imdbID.MatchString(id) {
			id = "trendy:" + country.slug + ":" + node.ID
		}
		if seen[id] {
			continue
		}
		seen[id] = true

		offers := make(map[string]offerType)
		for _, offer := range node.Offers {
			if kind := offerKind(offer.MonetizationType); kind != 0 && offer.Package.TechnicalName != "" {
				offers[offer.Package.TechnicalName] |= kind
			}
		}
		genres := make([]string, 0, len(node.Content.Genres))
		for _, genre := range node.Content.Genres {
			genres = append(genres, genre.ShortName)
		}
		titles = append(titles, chartTitle{meta: node.metadata(media, id), genres: genres, offers: offers})
	}
	if len(titles) == 0 {
		return nil, fmt.Errorf("JustWatch %s %s chart contained no usable titles", country.code, media.name)
	}
	return titles, nil
}

func (j *justWatch) title(ctx context.Context, country country, media mediaType, id, nodeID string) (meta, error) {
	var data struct {
		Node titleNode
	}
	variables := map[string]any{"country": country.code, "id": nodeID}
	if err := j.query(ctx, titleQuery, variables, &data); err != nil {
		return meta{}, err
	}
	if data.Node.ID != nodeID || data.Node.Content.Title == "" {
		return meta{}, errTitleGone
	}
	result := data.Node.metadata(media, id)
	result.Description = data.Node.Content.ShortDescription
	if path := data.Node.Content.FullPath; strings.HasPrefix(path, "/"+country.slug+"/") {
		result.Links = []metaLink{{
			Name:     "JustWatch · " + country.name,
			Category: "Where to watch",
			URL:      justWatchURL + path,
		}}
	}
	return result, nil
}

func (n titleNode) metadata(media mediaType, id string) meta {
	result := meta{ID: id, Type: media.name, Name: n.Content.Title}
	if strings.HasPrefix(n.Content.PosterURL, "/poster/") {
		result.Poster = posterHost + n.Content.PosterURL
	}
	if n.Content.OriginalReleaseYear > 0 {
		result.ReleaseInfo = strconv.Itoa(n.Content.OriginalReleaseYear)
	}
	return result
}

func (j *justWatch) query(ctx context.Context, query string, variables map[string]any, data any) error {
	ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
	defer cancel()
	select {
	case j.slots <- struct{}{}:
		defer func() { <-j.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	j.mu.Lock()
	resumeAt := j.resumeAt
	j.mu.Unlock()
	if time.Now().Before(resumeAt) {
		return &upstreamCooldown{until: resumeAt}
	}

	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, j.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "Trendy-Stremio/"+addonVersion)

	response, err := j.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusForbidden ||
		(response.StatusCode == http.StatusServiceUnavailable && response.Header.Get("Retry-After") != "") {
		now := time.Now()
		header := response.Header.Get("Retry-After")
		until, _ := http.ParseTime(header)
		if seconds, err := strconv.ParseUint(header, 10, 31); err == nil {
			until = now.Add(time.Duration(seconds) * time.Second)
		} else if until.IsZero() {
			until = now.Add(15 * time.Minute)
		}
		j.mu.Lock()
		if until.After(j.resumeAt) {
			j.resumeAt = until
		}
		until = j.resumeAt
		j.mu.Unlock()
		return &upstreamCooldown{until: until}
	}

	result := struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}{}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result); err != nil {
		return fmt.Errorf("HTTP %d, decoding JustWatch response: %w", response.StatusCode, err)
	}
	if len(result.Errors) > 0 {
		return fmt.Errorf("HTTP %d, JustWatch: %s", response.StatusCode, result.Errors[0].Message)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("JustWatch returned HTTP %d", response.StatusCode)
	}
	if len(result.Data) == 0 || string(result.Data) == "null" {
		return errors.New("JustWatch returned no data")
	}
	return json.Unmarshal(result.Data, data)
}
