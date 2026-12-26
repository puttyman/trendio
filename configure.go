package main

import (
	"embed"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

//go:embed web/configure.html web/configure.css web/configure.js assets/icon.svg
var configureFiles embed.FS

var configureTemplate = template.Must(template.ParseFS(configureFiles, "web/configure.html"))

type formOption struct {
	Value    string
	Label    string
	Region   string
	Selected bool
}

func configureAssets() http.Handler {
	return http.FileServerFS(configureFiles)
}

func showPreferences(w http.ResponseWriter, r *http.Request, profile preferences) {
	var manifest string
	if r.PathValue("profile") != "" {
		manifest = mountPath(r) + profile.path() + "/manifest.json"
	}
	renderPreferences(w, r, profile, manifest, "", http.StatusOK)
}

func submitPreferences(w http.ResponseWriter, r *http.Request) {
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
	if err := profile.normalize(); err != nil {
		renderPreferences(w, r, profile, "", err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, prefix+profile.path()+"/configure#install", http.StatusSeeOther)
}

func renderPreferences(w http.ResponseWriter, r *http.Request, profile preferences, manifest, errorMessage string, status int) {
	data := struct {
		Countries, Types, Periods, Genres, AccessModes, ProviderModes, Providers []formOption
		BasePath, Manifest, Error                                                string
		RequireKey                                                               bool
	}{BasePath: mountPath(r), Manifest: manifest, Error: errorMessage,
		RequireKey: mountPath(r) == "" && accessFromRequest(r).key != ""}
	for _, country := range countries {
		data.Countries = append(data.Countries, formOption{
			Value: country.slug, Label: country.name, Selected: slices.Contains(profile.Countries, country.slug),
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
	for _, genre := range genres {
		data.Genres = append(data.Genres, formOption{
			Value: genre.key, Label: genre.label, Selected: slices.Contains(profile.Genres, genre.key),
		})
	}
	for _, mode := range accessModes {
		data.AccessModes = append(data.AccessModes, formOption{
			Value: mode.key, Label: mode.label, Selected: mode.key == profile.Access,
		})
	}
	for _, mode := range providerModes {
		data.ProviderModes = append(data.ProviderModes, formOption{
			Value: mode.key, Label: mode.label, Selected: mode.key == profile.ProviderMode,
		})
	}
	for _, provider := range providers {
		data.Providers = append(data.Providers, formOption{
			Value: provider.key, Label: provider.name, Region: strings.Join(provider.countries, ", "),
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
