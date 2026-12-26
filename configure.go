package main

import (
	"embed"
	"errors"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
)

//go:embed web/configure.html web/configure.css web/configure.js assets/icon.svg
var configureFiles embed.FS

var configureTemplate = template.Must(template.ParseFS(configureFiles, "web/configure.html"))

type formOption struct {
	Value     string
	Label     string
	Countries []string
	Missing   []string
	Offers    offerType
	Selected  bool
}

func configureAssets() http.Handler {
	return http.FileServerFS(configureFiles)
}

func showPreferences(w http.ResponseWriter, r *http.Request, profile preferences) {
	var manifest string
	if token := r.PathValue("profile"); token != "" {
		manifest = mountPath(r) + "/c/" + token + "/manifest.json"
	} else {
		profile = setupPreferences()
	}
	renderPreferences(w, r, profile, manifest, "", http.StatusOK)
}

func (a *addon) submitPreferences(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		renderPreferences(w, r, defaultPreferences(), "", "The submitted settings could not be read.", http.StatusBadRequest)
		return
	}
	period, err := strconv.Atoi(r.PostForm.Get("period"))
	if err != nil {
		period = -1
	}
	profile := preferences{
		Countries:    r.PostForm["country"],
		Types:        r.PostForm["type"],
		Period:       period,
		Genres:       r.PostForm["genre"],
		Access:       r.PostForm.Get("access"),
		ProviderMode: r.PostForm.Get("service-mode"),
		Providers:    r.PostForm["provider"],
		Rankings:     r.PostForm["ranking"],
	}
	if r.PostForm.Get("ranking-selection") != "" && len(profile.Rankings) == 0 {
		renderPreferences(w, r, profile, "", "Choose at least one ranking.", http.StatusBadRequest)
		return
	}
	access := accessFromRequest(r)
	prefix := access.mount
	if prefix == "" && access.key != "" {
		if !accessKeyMatches(access.key, r.PostForm.Get("access-key")) {
			renderPreferences(w, r, profile, "", "Enter a valid access key to generate an install link.", http.StatusUnauthorized)
			return
		}
		prefix = "/access/" + access.key
	}
	err = profile.normalize()
	if err == nil {
		err = profile.checkServices()
	}
	if err != nil {
		renderPreferences(w, r, profile, "", err.Error(), http.StatusBadRequest)
		return
	}
	path, err := saveProfile(r.Context(), a.profiles, r.PathValue("profile"), profile)
	if errors.Is(err, errProfileMissing) {
		writeError(w, http.StatusNotFound, "Saved profile not found")
		return
	}
	if err != nil {
		log.Printf("Saving preferences: %v", err)
		renderPreferences(w, r, profile, "", "Your settings could not be saved. Try again.", http.StatusServiceUnavailable)
		return
	}
	if err := a.library.queueProfile(profile); err != nil {
		log.Printf("Queueing charts: %v", err) // They still load when first requested.
	}
	http.Redirect(w, r, prefix+path+"/configure#install", http.StatusSeeOther)
}

func renderPreferences(w http.ResponseWriter, r *http.Request, profile preferences, manifest, errorMessage string, status int) {
	base := mountPath(r)
	token := r.PathValue("profile")
	data := struct {
		Countries, Types, Periods, Genres, AccessModes, ProviderModes, Providers, Rankings []formOption
		BasePath, FormPath, Manifest, Error                                                string
		RequireKey, Saved, Legacy                                                          bool
	}{BasePath: base, FormPath: base + "/configure", Manifest: manifest, Error: errorMessage,
		RequireKey: base == "" && accessFromRequest(r).key != "", Saved: profileIDPattern.MatchString(token)}
	data.Legacy = token != "" && !data.Saved
	if data.Saved {
		data.FormPath = base + "/c/" + token + "/configure"
	}
	for _, country := range countries {
		data.Countries = append(data.Countries, formOption{
			Value: country.slug, Label: country.name, Countries: []string{country.code}, Selected: slices.Contains(profile.Countries, country.slug),
		})
	}
	for _, media := range mediaTypes {
		data.Types = append(data.Types, formOption{
			Value: media.name, Label: media.label, Selected: slices.Contains(profile.Types, media.name),
		})
	}
	for index, period := range chartPeriods {
		data.Periods = append(data.Periods, formOption{
			Value: strconv.Itoa(index), Label: period.label, Selected: profile.Period == index,
		})
	}
	for _, ranking := range rankings {
		data.Rankings = append(data.Rankings, formOption{
			Value: ranking.key, Label: ranking.label, Selected: profile.showsRanking(ranking.key),
		})
	}
	for _, genre := range genres {
		data.Genres = append(data.Genres, formOption{
			Value: genre.key, Label: genre.label, Selected: slices.Contains(profile.Genres, genre.key),
		})
	}
	for _, mode := range accessModes {
		data.AccessModes = append(data.AccessModes, formOption{
			Value: mode.key, Label: mode.label, Offers: preferences{Access: mode.key}.allowedOffers(),
			Selected: mode.key == profile.Access,
		})
	}
	for _, mode := range providerModes {
		data.ProviderModes = append(data.ProviderModes, formOption{
			Value: mode.key, Label: mode.label, Selected: mode.key == profile.ProviderMode,
		})
	}
	for _, provider := range providers {
		if provider.retired() {
			continue
		}
		data.Providers = append(data.Providers, formOption{
			Value: provider.key, Label: provider.name, Countries: provider.countries, Missing: missingServices[provider.key], Offers: provider.offers,
			Selected: slices.Contains(profile.Providers, provider.key),
		})
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := configureTemplate.Execute(w, data); err != nil {
		log.Printf("Writing configure page: %v", err)
	}
}
