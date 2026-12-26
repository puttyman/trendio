package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

type country struct {
	code string
	slug string
	name string
}

type mediaType struct {
	name       string
	objectType string
	nodePrefix string
}

var countries = []country{
	{"AU", "au", "Australia"},
	{"US", "us", "United States"},
	{"GB", "uk", "United Kingdom"},
}

var mediaTypes = []mediaType{
	{"movie", "MOVIE", "tm"},
	{"series", "SHOW", "ts"},
}

type provider struct {
	name      string
	countries []string
	packages  []string
}

var providers = []provider{
	{"Netflix", nil, []string{"netflix", "netflixbasicwithads", "netflixkids"}},
	{"Prime Video", nil, []string{"amazonprime", "amazonprimevideo", "amazonprimevideowithads"}},
	{"Disney+", nil, []string{"disneyplus"}},
	{"Apple TV", nil, []string{"appletvplus"}},
	{"HBO Max", nil, []string{"max"}},
	{"Paramount+", nil, []string{"paramountplus", "paramountplusbasicwithads", "paramountplusessential", "paramountpluspremium"}},
	{"ABC iview", []string{"AU"}, []string{"iview"}},
	{"BINGE", []string{"AU"}, []string{"binge"}},
	{"SBS On Demand", []string{"AU"}, []string{"sbsondemand"}},
	{"Stan", []string{"AU"}, []string{"stan"}},
	{"Hulu", []string{"US"}, []string{"hulu"}},
	{"Peacock", []string{"US"}, []string{"peacocktv", "peacocktvpremium"}},
	{"Tubi", []string{"AU", "US", "GB"}, []string{"tubitv"}},
	{"BBC iPlayer", []string{"GB"}, []string{"bbc"}},
	{"Channel 4", []string{"GB"}, []string{"all4"}},
	{"ITVX", []string{"GB"}, []string{"itv", "itvpremium"}},
	{"NOW", []string{"GB"}, []string{"nowtv"}},
}

const addonVersion = "0.1.0"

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
	country   country
	media     mediaType
	providers map[string][]string
	cache     chartCache
}

type addon struct {
	source   *justWatch
	catalogs map[string]*catalog
}

func newAddon(source *justWatch) http.Handler {
	service := addon{source: source, catalogs: make(map[string]*catalog)}
	var catalogs []catalogManifest
	var types []string
	for _, media := range mediaTypes {
		types = append(types, media.name)
		for _, country := range countries {
			id := "trendy-" + country.slug + "-" + media.name
			chart := &catalog{country: country, media: media, providers: make(map[string][]string)}
			var options []string
			for _, provider := range providers {
				if provider.countries == nil || slices.Contains(provider.countries, country.code) {
					chart.providers[provider.name] = provider.packages
					options = append(options, provider.name)
				}
			}
			service.catalogs[id] = chart
			catalogs = append(catalogs, catalogManifest{
				ID:   id,
				Type: media.name,
				Name: country.name + " · Trending",
				Extra: []catalogExtra{
					{Name: "genre", Options: options},
					{Name: "skip"},
				},
			})
		}
	}

	manifest := map[string]any{
		"id":          "com.puttyman.trendy",
		"version":     addonVersion,
		"name":        "Trendy",
		"description": "Daily JustWatch streaming charts for Australia, the United States and the United Kingdom.",
		"types":       types,
		"catalogs":    catalogs,
		"resources": []any{
			"catalog",
			map[string]any{"name": "meta", "types": types, "idPrefixes": []string{"trendy:"}},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /manifest.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, manifest)
	})
	mux.HandleFunc("GET /catalog/{type}/{id}", service.serveCatalog)
	mux.HandleFunc("GET /catalog/{type}/{id}/{extra}", service.serveCatalog)
	mux.HandleFunc("GET /meta/{type}/{id}", service.serveMeta)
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

func (a addon) serveCatalog(w http.ResponseWriter, r *http.Request) {
	id, extra := r.PathValue("id"), r.PathValue("extra")
	var valid bool
	if extra == "" {
		id, valid = strings.CutSuffix(id, ".json")
	} else {
		extra, valid = strings.CutSuffix(path.Base(r.URL.EscapedPath()), ".json")
	}
	chart, found := a.catalogs[id]
	if !valid || !found || chart.media.name != r.PathValue("type") {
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
	var packages []string
	if name := args.Get("genre"); name != "" {
		packages, found = chart.providers[name]
		if !found {
			writeError(w, http.StatusBadRequest, "Unknown provider")
			return
		}
	}

	results := make([]meta, 0, chartSize)
	if skip < chartSize {
		titles, err := chart.cache.get(r.Context(), func() ([]chartTitle, error) {
			return a.source.chart(chart.country, chart.media)
		})
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "JustWatch chart is temporarily unavailable")
			return
		}
		for _, title := range titles {
			if len(packages) > 0 && !slices.ContainsFunc(packages, func(name string) bool {
				return title.providers[name]
			}) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			results = append(results, title.meta)
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string][]meta{"metas": results})
}

func (a addon) serveMeta(w http.ResponseWriter, r *http.Request) {
	id, jsonPath := strings.CutSuffix(r.PathValue("id"), ".json")
	slug, nodeID, hasRegion := strings.Cut(strings.TrimPrefix(id, "trendy:"), ":")
	chart := a.catalogs["trendy-"+slug+"-"+r.PathValue("type")]
	if !jsonPath || !hasRegion || !strings.HasPrefix(id, "trendy:") || chart == nil ||
		!justWatchID.MatchString(nodeID) || !strings.HasPrefix(nodeID, chart.media.nodePrefix) {
		writeError(w, http.StatusNotFound, "Unknown title")
		return
	}

	title, err := a.source.title(r.Context(), chart.country, chart.media, id, nodeID)
	if errors.Is(err, errTitleGone) {
		writeError(w, http.StatusNotFound, "Unknown title")
		return
	}
	if err != nil {
		log.Printf("Fetching JustWatch title %s: %v", id, err)
		writeError(w, http.StatusServiceUnavailable, "JustWatch title is temporarily unavailable")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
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
