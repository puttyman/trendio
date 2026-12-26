package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const addonVersion = "0.5.3"

const (
	catalogPageSize     = 100
	maxCatalogPageLoads = 8
)

type meta struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	Name        string     `json:"name"`
	Poster      string     `json:"poster,omitempty"`
	ReleaseInfo string     `json:"releaseInfo,omitempty"`
	Description string     `json:"description,omitempty"`
	Links       []metaLink `json:"links,omitempty"`
}

type metaLink struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	URL      string `json:"url"`
}

type catalogExtra struct {
	Name    string   `json:"name"`
	Options []string `json:"options,omitempty"`
}

type catalogManifest struct {
	ID    string         `json:"id"`
	Type  string         `json:"type"`
	Name  string         `json:"name"`
	Extra []catalogExtra `json:"extra"`
}

type catalog struct {
	country country
	media   mediaType
}

type addon struct {
	source   chartSource
	catalogs map[string]*catalog
	profiles profileStore
	cache    sync.Map
}

func newAddon(source chartSource, profiles profileStore) http.Handler {
	service := &addon{source: source, profiles: profiles, catalogs: make(map[string]*catalog)}
	for _, media := range mediaTypes {
		for _, country := range countries {
			service.catalogs[catalogID(country, media)] = &catalog{
				country: country,
				media:   media,
			}
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, mountPath(r)+"/configure", http.StatusFound)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", configureAssets()))
	mux.HandleFunc("POST /configure", service.submitPreferences)
	mux.HandleFunc("POST /c/{profile}/configure", service.submitPreferences)
	for _, prefix := range []string{"", "/c/{profile}"} {
		mux.HandleFunc("GET "+prefix+"/configure", service.withPreferences(showPreferences))
		mux.HandleFunc("GET "+prefix+"/manifest.json", service.withPreferences(serveManifest))
		mux.HandleFunc("GET "+prefix+"/catalog/{type}/{id}", service.withPreferences(service.serveCatalog))
		mux.HandleFunc("GET "+prefix+"/catalog/{type}/{id}/{extra}", service.withPreferences(service.serveCatalog))
		mux.HandleFunc("GET "+prefix+"/meta/{type}/{id}", service.withPreferences(service.serveMeta))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func catalogID(country country, media mediaType) string {
	return "trendio-" + country.slug + "-" + media.name
}

func (a *addon) withPreferences(handler func(http.ResponseWriter, *http.Request, preferences)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.PathValue("profile")
		profile, err := profileFor(r.Context(), a.profiles, token)
		if errors.Is(err, errProfileMissing) {
			writeError(w, http.StatusNotFound, "Saved profile not found")
			return
		}
		if err != nil {
			if strings.HasPrefix(token, "p_") {
				log.Printf("Reading saved preferences: %v", err)
				writeError(w, http.StatusServiceUnavailable, "Saved profile is temporarily unavailable")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		handler(w, r, profile)
	}
}

// The setup page previews these catalogs. Keep listCatalogs in web/configure.js in step.
func (p preferences) variants(region country, media mediaType) []chartRequest {
	if !p.allowsChart(region, media) {
		return nil
	}
	services := []provider{{}}
	if p.ProviderMode == "separate" {
		services = p.providerOptions(region, true)
	}
	var variants []chartRequest
	for _, service := range services {
		for _, ranking := range rankings {
			if !p.showsRanking(ranking.key) {
				continue
			}
			request := chartRequest{country: region, media: media, service: service, ranking: ranking.key}
			if ranking.key == "trending" {
				request.period = chartPeriods[p.Period]
			}
			variants = append(variants, request)
		}
	}
	return variants
}

func (c chartRequest) id() string {
	id := catalogID(c.country, c.media)
	if c.service.key != "" {
		id += "-" + c.service.key
	}
	if c.ranking == "popular" {
		id += "-popular"
	}
	return id
}

func (c chartRequest) name() string {
	name := c.country.name
	if c.service.key != "" {
		name = c.service.name + " · " + name
	}
	if c.ranking == "popular" {
		return name + " · Popular"
	}
	if c.period.key != "daily" {
		return name + " · " + c.period.label + " Trending"
	}
	return name + " · Trending"
}

func serveManifest(w http.ResponseWriter, r *http.Request, profile preferences) {
	catalogs := []catalogManifest{}
	var types []string
	configured := r.PathValue("profile") != ""
	for _, media := range mediaTypes {
		if !slices.Contains(profile.Types, media.name) {
			continue
		}
		types = append(types, media.name)
		for _, country := range countries {
			for _, variant := range profile.variants(country, media) {
				var extra []catalogExtra
				if variant.service.key == "" {
					var options []string
					for _, service := range profile.providerOptions(country, configured) {
						options = append(options, service.name)
					}
					if len(options) > 0 {
						extra = append(extra, catalogExtra{Name: "genre", Options: options})
					}
				}
				catalogs = append(catalogs, catalogManifest{
					ID: variant.id(), Type: media.name, Name: variant.name(),
					Extra: append(extra, catalogExtra{Name: "skip"}),
				})
			}
		}
	}
	if configured && mountPath(r) == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	manifest := map[string]any{
		"id":            "com.puttyman.trendio",
		"version":       addonVersion,
		"name":          "Trendio",
		"description":   "Your choice of regional JustWatch streaming charts.",
		"types":         types,
		"catalogs":      catalogs,
		"behaviorHints": map[string]bool{"configurable": true},
		"resources": []any{
			"catalog",
			map[string]any{"name": "meta", "types": types, "idPrefixes": []string{"trendio:"}},
		},
	}
	writeJSON(w, http.StatusOK, manifest)
}

func (a *addon) serveCatalog(w http.ResponseWriter, r *http.Request, profile preferences) {
	id, extra := r.PathValue("id"), r.PathValue("extra")
	var valid bool
	if extra == "" {
		id, valid = strings.CutSuffix(id, ".json")
	} else {
		extra, valid = strings.CutSuffix(path.Base(r.URL.EscapedPath()), ".json")
	}
	parts := strings.SplitN(id, "-", 4)
	if !valid || len(parts) < 3 {
		writeError(w, http.StatusNotFound, "Unknown chart")
		return
	}
	chart := a.catalogs[strings.Join(parts[:3], "-")]
	if chart == nil || chart.media.name != r.PathValue("type") {
		writeError(w, http.StatusNotFound, "Unknown chart")
		return
	}
	var request chartRequest
	for _, variant := range profile.variants(chart.country, chart.media) {
		if variant.id() == id {
			request = variant
			break
		}
	}
	if request.ranking == "" {
		writeError(w, http.StatusNotFound, "Unknown chart")
		return
	}

	args, err := url.ParseQuery(extra)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid catalog options")
		return
	}
	var skip int
	if value := args.Get("skip"); value != "" {
		skip, err = strconv.Atoi(value)
		if err != nil || skip < 0 {
			writeError(w, http.StatusBadRequest, "Invalid skip value")
			return
		}
	}
	discover := request.service
	if name := args.Get("genre"); name != "" && discover.key == "" {
		for _, service := range profile.providerOptions(chart.country, r.PathValue("profile") != "") {
			if service.name == name {
				discover = service
				break
			}
		}
		if discover.key == "" {
			writeError(w, http.StatusBadRequest, "Unknown provider")
			return
		}
	}

	// The provider dropdown and the dedicated provider catalog use the same feed.
	request.service = discover
	results, err := a.catalogPage(r.Context(), request, skip, profile.filter(discover))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Chart is temporarily unavailable")
		return
	}
	if mountPath(r) == "" {
		if profileIDPattern.MatchString(r.PathValue("profile")) {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
	}
	writeJSON(w, http.StatusOK, map[string][]meta{"metas": results})
}

func (a *addon) catalogPage(ctx context.Context, request chartRequest, skip int, matches func(chartTitle) bool) ([]meta, error) {
	first, _ := a.cache.LoadOrStore(request.id()+":"+request.period.key, &chartCache{})
	cache := first.(*chartCache)
	results := make([]meta, 0, catalogPageSize)
	seen := make(map[string]bool)
	cursors := make(map[string]bool)
	cursor := ""
	budget := maxCatalogPageLoads
	allowLoad := func() bool {
		if budget == 0 {
			return false
		}
		budget--
		return true
	}
	for cache != nil && !cursors[cursor] {
		cursors[cursor] = true
		current := cursor
		page, err := cache.get(ctx, allowLoad, func() (chartPage, error) {
			return a.source.chartPage(context.WithoutCancel(ctx), request, current)
		})
		if err != nil {
			if len(results) > 0 || errors.Is(err, errChartPageBudget) {
				return results, nil
			}
			return nil, err
		}
		for _, title := range page.titles {
			if seen[title.meta.ID] || !matches(title) {
				continue
			}
			seen[title.meta.ID] = true
			if skip > 0 {
				skip--
				continue
			}
			results = append(results, title.meta)
			if len(results) == catalogPageSize {
				return results, nil
			}
		}
		cache, cursor = page.following, page.next
	}
	return results, nil
}

func (a *addon) serveMeta(w http.ResponseWriter, r *http.Request, _ preferences) {
	id, jsonPath := strings.CutSuffix(r.PathValue("id"), ".json")
	slug, nodeID, hasRegion := strings.Cut(strings.TrimPrefix(id, "trendio:"), ":")
	chart := a.catalogs[catalogID(country{slug: slug}, mediaType{name: r.PathValue("type")})]
	if !jsonPath || !hasRegion || !strings.HasPrefix(id, "trendio:") || chart == nil || nodeID == "" {
		writeError(w, http.StatusNotFound, "Unknown title")
		return
	}

	title, err := a.source.title(r.Context(), chart.country, chart.media, id, nodeID)
	if errors.Is(err, errTitleGone) {
		writeError(w, http.StatusNotFound, "Unknown title")
		return
	}
	if err != nil {
		log.Printf("Fetching title %s: %v", id, err)
		writeError(w, http.StatusServiceUnavailable, "Title is temporarily unavailable")
		return
	}
	if mountPath(r) == "" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	writeJSON(w, http.StatusOK, map[string]meta{"meta": title})
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Writing add-on response: %v", err)
	}
}
