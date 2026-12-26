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
)

const addonVersion = "0.3.0"

type mountContextKey struct{}

func mountPath(r *http.Request) string {
	prefix, _ := r.Context().Value(mountContextKey{}).(string)
	return prefix
}

func withMount(r *http.Request, prefix string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), mountContextKey{}, prefix))
}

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
	caches  []chartCache
}

type addon struct {
	source   chartSource
	catalogs map[string]*catalog
}

func newAddon(source chartSource) http.Handler {
	service := addon{source: source, catalogs: make(map[string]*catalog)}
	for _, media := range mediaTypes {
		for _, country := range countries {
			service.catalogs[catalogID(country, media)] = &catalog{
				country: country,
				media:   media,
				caches:  make([]chartCache, len(chartPeriods)),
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
	mux.HandleFunc("POST /configure", submitPreferences)
	for _, prefix := range []string{"", "/c/{profile}"} {
		mux.HandleFunc("GET "+prefix+"/configure", withPreferences(showPreferences))
		mux.HandleFunc("GET "+prefix+"/manifest.json", withPreferences(serveManifest))
		mux.HandleFunc("GET "+prefix+"/catalog/{type}/{id}", withPreferences(service.serveCatalog))
		mux.HandleFunc("GET "+prefix+"/catalog/{type}/{id}/{extra}", withPreferences(service.serveCatalog))
		mux.HandleFunc("GET "+prefix+"/meta/{type}/{id}", withPreferences(service.serveMeta))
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

func withPreferences(handler func(http.ResponseWriter, *http.Request, preferences)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		profile, err := parseProfile(r.PathValue("profile"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		handler(w, r, profile)
	}
}

func serveManifest(w http.ResponseWriter, r *http.Request, profile preferences) {
	var catalogs []catalogManifest
	var types []string
	for _, media := range mediaTypes {
		if !slices.Contains(profile.Types, media.name) {
			continue
		}
		types = append(types, media.name)
		for _, country := range countries {
			if !profile.allowsChart(country, media) {
				continue
			}
			var extra []catalogExtra
			var options []string
			for _, service := range profile.providerOptions(country, r.PathValue("profile") != "") {
				options = append(options, service.name)
			}
			if len(options) > 0 {
				extra = append(extra, catalogExtra{Name: "genre", Options: options})
			}
			name := country.name + " · Trending"
			if profile.Period != 0 {
				name = country.name + " · " + chartPeriods[profile.Period].label + " Trending"
			}
			catalogs = append(catalogs, catalogManifest{
				ID:    catalogID(country, media),
				Type:  media.name,
				Name:  name,
				Extra: append(extra, catalogExtra{Name: "skip"}),
			})
		}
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

func (a addon) serveCatalog(w http.ResponseWriter, r *http.Request, profile preferences) {
	id, extra := r.PathValue("id"), r.PathValue("extra")
	var valid bool
	if extra == "" {
		id, valid = strings.CutSuffix(id, ".json")
	} else {
		extra, valid = strings.CutSuffix(path.Base(r.URL.EscapedPath()), ".json")
	}
	chart, found := a.catalogs[id]
	if !valid || !found || chart.media.name != r.PathValue("type") || !profile.allowsChart(chart.country, chart.media) {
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
	var discover provider
	if name := args.Get("genre"); name != "" {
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

	results := make([]meta, 0, chartSize)
	if skip < chartSize {
		titles, err := chart.caches[profile.Period].get(r.Context(), func() ([]chartTitle, error) {
			return a.source.chart(context.WithoutCancel(r.Context()), chart.country, chart.media, chartPeriods[profile.Period])
		})
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Chart is temporarily unavailable")
			return
		}
		matches := profile.filter(discover)
		for _, title := range titles {
			if !matches(title) {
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

func (a addon) serveMeta(w http.ResponseWriter, r *http.Request, _ preferences) {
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
