package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	justWatchName     = "justwatch"
	justWatchPageSize = 100
	justWatchURL      = "https://www.justwatch.com"
	posterHost        = "https://images.justwatch.com"
	sourceTimeout     = 8 * time.Second
)

const chartNodeFields = `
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
          offers(country: $country, platform: WEB, filter: $offers) {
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
          offers(country: $country, platform: WEB, filter: $offers) {
            monetizationType
            package { technicalName }
          }
        }
      }`

const chartQuery = `
query TrendioChart($country: Country!, $filter: StreamingChartsFilter!, $offers: OfferFilter!, $first: Int!, $after: String) {
  streamingCharts(country: $country, filter: $filter, first: $first, after: $after) {
    pageInfo { endCursor hasNextPage }
    edges { streamingChartInfo { rank } ` + chartNodeFields + ` }
  }
}`

// titlesQuery lists a service's whole catalog in a JustWatch sort order.
func titlesQuery(sort string) string {
	return `
query TrendioTitles($country: Country!, $filter: TitleFilter!, $offers: OfferFilter!, $first: Int!, $after: String) {
  popularTitles(country: $country, filter: $filter, first: $first, after: $after, sortBy: ` + sort + `) {
    pageInfo { endCursor hasNextPage }
    edges { ` + chartNodeFields + ` }
  }
}`
}

// minimumVotes keeps barely rated titles out of Highly rated. A higher limit empties smaller services.
const minimumVotes = 5000

const titleQuery = `
query TrendioTitle($country: Country!, $id: ID!) {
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
	imdbID      = regexp.MustCompile(`^tt[0-9]+$`)
	justWatchID = regexp.MustCompile(`^t[ms][0-9]+$`)
)

var justWatchMedia = map[string]struct{ objectType, nodePrefix string }{
	"movie":  {"MOVIE", "tm"},
	"series": {"SHOW", "ts"},
}

var justWatchCategories = map[string]string{
	"daily":   "DAILY_POPULARITY_SAME_CONTENT_TYPE",
	"weekly":  "WEEKLY_POPULARITY_SAME_CONTENT_TYPE",
	"monthly": "MONTHLY_POPULARITY_SAME_CONTENT_TYPE",
}

// Chart and popularity filters use JustWatch package short names.
var justWatchPackageCodes = map[string][]string{
	"netflix":   {"nfx", "nfa", "nfk"},
	"prime":     {"amp", "prv"},
	"disney":    {"dnp"},
	"apple":     {"atp"},
	"max":       {"mxx", "hbm"},
	"paramount": {"pmp", "pba", "ppe", "ppp"},
	"abc":       {"ivw"}, "binge": {"bng"}, "sbs": {"sbs"}, "stan": {"stn"},
	"hulu": {"hlu"}, "peacock": {"pct", "pcp"}, "tubi": {"tbv"},
	"discovery": {"dpu", "dpe"}, "crunchyroll": {"cru"},
	"bbc": {"bbc"}, "channel4": {"al4"}, "itvx": {"itv", "itp"}, "now": {"ntv"},
	"crave": {"crv", "cvl"}, "globoplay": {"gop"}, "hotstar": {"jhs"},
	"mubi": {"mbi"}, "plex": {"plx"}, "itunes": {"itu"}, "amazon": {"amz"}, "google": {"ply"},
}

var justWatchProviderKeys = func() map[string]string {
	aliases := map[string][]string{
		"netflix":     {"netflix", "netflixbasicwithads", "netflixkids"},
		"prime":       {"amazonprime", "amazonprimevideo", "amazonprimevideowithads", "amazonimdbtv"},
		"disney":      {"disneyplus"},
		"apple":       {"appletvplus"},
		"max":         {"max", "hbomax"},
		"paramount":   {"paramountplus", "paramountplusbasicwithads", "paramountplusessential", "paramountpluspremium"},
		"abc":         {"iview"},
		"binge":       {"binge"},
		"sbs":         {"sbsondemand"},
		"stan":        {"stan"},
		"hulu":        {"hulu"},
		"peacock":     {"peacocktv", "peacocktvpremium"},
		"discovery":   {"discoveryplusus", "discoverypluseurope"},
		"crunchyroll": {"crunchyroll"},
		"tubi":        {"tubitv"},
		"bbc":         {"bbc"},
		"channel4":    {"all4"},
		"itvx":        {"itv", "itvpremium"},
		"now":         {"nowtv"},
		"crave":       {"crave", "craveamazonchannel", "amazoncrave"},
		"globoplay":   {"globoplay"},
		"hotstar":     {"hotstar", "jiohotstar"},
		"mubi":        {"mubi"},
		"plex":        {"plex"},
		"itunes":      {"itunes"},
		"amazon":      {"amazon"},
		"google":      {"googleplaymovies"},
	}
	keys := make(map[string]string)
	for key, packages := range aliases {
		for _, pkg := range packages {
			keys[pkg] = key
		}
	}
	return keys
}()

type justWatch struct {
	endpoint string
	client   *http.Client
	slots    chan struct{}
	mu       sync.Mutex
	resumeAt time.Time
}

// justWatchEndpoint lets the integration tests replace JustWatch with a local server.
func justWatchEndpoint() string {
	if endpoint := os.Getenv("TRENDIO_JUSTWATCH_URL"); endpoint != "" {
		return endpoint
	}
	return "https://apis.justwatch.com/graphql"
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

func (j *justWatch) chartPage(ctx context.Context, chart chartRequest, cursor string) (chartPage, error) {
	country, media := chart.country, chart.media
	format := justWatchMedia[media.name]
	type connection struct {
		PageInfo struct {
			EndCursor   string
			HasNextPage bool
		}
		Edges []struct {
			StreamingChartInfo struct{ Rank int }
			Node               titleNode
		}
	}
	var data struct {
		StreamingCharts *connection
		PopularTitles   *connection
	}
	var query string
	filter := make(map[string]any)
	switch chart.ranking {
	case "popular":
		query = titlesQuery("POPULAR")
		filter["objectTypes"] = []string{format.objectType}
	case "rated":
		query = titlesQuery("IMDB_SCORE")
		filter["objectTypes"] = []string{format.objectType}
		filter["imdbVotes"] = map[string]int{"min": minimumVotes}
	default:
		query = chartQuery
		filter["category"] = justWatchCategories[chart.period.key]
		filter["objectType"] = format.objectType
	}
	offerFilter := map[string]any{"preAffiliate": true}
	if packages := justWatchPackageCodes[chart.service.key]; len(packages) > 0 {
		filter["packages"] = packages
		offerFilter["packages"] = packages
	}
	variables := map[string]any{
		"country": country.code, "first": justWatchPageSize, "after": cursor,
		"filter": filter, "offers": offerFilter,
	}
	if err := j.query(ctx, query, variables, &data); err != nil {
		return chartPage{}, fmt.Errorf("JustWatch %s %s %s chart: %w", country.code, media.name, chart.ranking, err)
	}

	feed := data.StreamingCharts
	if chart.ranking != "trending" {
		feed = data.PopularTitles
	}
	if feed == nil {
		return chartPage{}, fmt.Errorf("JustWatch %s %s %s chart missing from response", country.code, media.name, chart.ranking)
	}
	edges := feed.Edges
	if chart.ranking == "trending" {
		sort.SliceStable(edges, func(i, k int) bool {
			return edges[i].StreamingChartInfo.Rank < edges[k].StreamingChartInfo.Rank
		})
	}
	titles := make([]chartTitle, 0, len(edges))
	for _, edge := range edges {
		node := edge.Node
		rank := edge.StreamingChartInfo.Rank
		if node.Content.Title == "" || !justWatchID.MatchString(node.ID) ||
			!strings.HasPrefix(node.ID, format.nodePrefix) || chart.ranking == "trending" && rank < 1 {
			continue
		}
		id := node.Content.ExternalIDs.IMDbID
		if !imdbID.MatchString(id) {
			id = "trendio:" + country.slug + ":" + node.ID
		}
		offers := make(map[string]offerType)
		for _, offer := range node.Offers {
			if kind := offerKind(offer.MonetizationType); kind != 0 && offer.Package.TechnicalName != "" {
				offers[justWatchProviderKeys[offer.Package.TechnicalName]] |= kind
			}
		}
		genres := make([]string, 0, len(node.Content.Genres))
		for _, genre := range node.Content.Genres {
			genres = append(genres, genre.ShortName)
		}
		titles = append(titles, chartTitle{meta: node.metadata(media, id), genres: genres, offers: offers})
	}
	page := chartPage{titles: titles}
	if feed.PageInfo.HasNextPage {
		page.next = feed.PageInfo.EndCursor
	}
	return page, nil
}

func (j *justWatch) title(ctx context.Context, country country, media mediaType, id, nodeID string) (meta, error) {
	if !justWatchID.MatchString(nodeID) || !strings.HasPrefix(nodeID, justWatchMedia[media.name].nodePrefix) {
		return meta{}, errTitleGone
	}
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
	request.Header.Set("User-Agent", "Trendio-Stremio/"+addonVersion)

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
		return &upstreamCooldown{until: until, status: response.StatusCode}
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
