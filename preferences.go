package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
)

type country struct {
	code string
	slug string
	name string
}

var countries = []country{
	{"AU", "au", "Australia"}, {"US", "us", "United States"}, {"GB", "uk", "United Kingdom"},
	{"AR", "ar", "Argentina"}, {"BR", "br", "Brazil"}, {"CA", "ca", "Canada"},
	{"EG", "eg", "Egypt"}, {"FR", "fr", "France"}, {"DE", "de", "Germany"},
	{"IN", "in", "India"}, {"IT", "it", "Italy"}, {"MX", "mx", "Mexico"},
	{"PL", "pl", "Poland"}, {"ES", "es", "Spain"}, {"TR", "tr", "Türkiye"},
}

type mediaType struct {
	name  string
	label string
}

var mediaTypes = []mediaType{
	{"movie", "Movies"},
	{"series", "TV series"},
}

type chartPeriod struct {
	label string
	key   string
}

var chartPeriods = []chartPeriod{
	{"Daily", "daily"},
	{"Weekly", "weekly"},
	{"Monthly", "monthly"},
}

type offerType uint8

const (
	subscription offerType = 1 << iota
	free
	rental
	streaming = subscription | free
	anyOffer  = streaming | rental
)

func offerKind(value string) offerType {
	switch value {
	case "FLATRATE":
		return subscription
	case "FREE", "ADS", "FAST":
		return free
	case "RENT", "BUY":
		return rental
	default:
		return 0
	}
}

type choice struct{ key, label string }

var genres = []choice{
	{"act", "Action"}, {"ani", "Animation"}, {"cmy", "Comedy"}, {"crm", "Crime"},
	{"doc", "Documentary"}, {"drm", "Drama"}, {"fml", "Family"}, {"fnt", "Fantasy"},
	{"hst", "History"}, {"hrr", "Horror"}, {"msc", "Music"}, {"rly", "Reality TV"},
	{"rma", "Romance"}, {"scf", "Sci-fi"}, {"spt", "Sport"}, {"trl", "Mystery & thriller"},
	{"war", "War"}, {"wsn", "Western"},
}

var accessModes = []choice{
	{"", "Any availability"},
	{"stream", "Subscription or free"},
	{"subscription", "Subscription only"},
	{"free", "Free or with ads"},
	{"rent", "Rent or buy"},
}

var providerModes = []choice{
	{"separate", "One catalog per service"},
	{"", "All services combined"},
	{"include", "Only the ones I pick, combined"},
	{"exclude", "All except the ones I pick"},
}

var rankings = []choice{{"trending", "Trending"}, {"popular", "Popular"}, {"rated", "Highly rated"}}

type provider struct {
	key, name string
	// Nil means every country except those in missingServices. An empty list retires the service, but
	// keeps its key valid in profiles that already use it.
	countries []string
	offers    offerType
}

var providers = []provider{
	{"netflix", "Netflix", nil, streaming},
	{"prime", "Prime Video", nil, streaming},
	{"disney", "Disney+", nil, streaming},
	{"apple", "Apple TV", nil, streaming},
	{"max", "HBO Max", nil, streaming},
	{"paramount", "Paramount+", nil, streaming},
	{"abc", "ABC iview", []string{"AU"}, free},
	{"binge", "BINGE", []string{"AU"}, streaming},
	{"sbs", "SBS On Demand", []string{"AU"}, free},
	{"stan", "Stan", []string{"AU"}, streaming},
	{"hulu", "Hulu", []string{"US"}, streaming},
	{"peacock", "Peacock", []string{"US"}, streaming},
	{"discovery", "Discovery+", []string{"US", "GB", "CA", "DE"}, streaming},
	{"crunchyroll", "Crunchyroll", nil, streaming},
	{"tubi", "Tubi", []string{"AU", "US", "GB", "CA", "MX"}, free},
	{"bbc", "BBC iPlayer", []string{"GB"}, free},
	{"channel4", "Channel 4", []string{"GB"}, streaming},
	{"itvx", "ITVX", []string{"GB"}, streaming},
	{"now", "NOW", []string{"GB"}, streaming},
	{"crave", "Crave", []string{"CA"}, streaming},
	{"globoplay", "Globoplay", []string{"BR"}, streaming},
	{"hotstar", "JioHotstar", []string{"IN"}, streaming},
	{"mubi", "MUBI", nil, streaming},
	{"plex", "Plex", nil, streaming},
	{"itunes", "Apple TV Store", nil, rental},
	{"amazon", "Amazon Video Store", nil, rental},
	{"google", "Google Play Movies", []string{}, rental},
}

// JustWatch has no titles for these services in these countries. TestLiveJustWatch checks the rest.
var missingServices = map[string][]string{
	"disney":    {"IN"},
	"apple":     {"TR"},
	"max":       {"CA", "EG", "IN"},
	"paramount": {"EG", "IN", "PL", "ES", "TR"},
	"plex":      {"EG", "TR"},
	"amazon":    {"EG"},
}

func (p provider) servedIn(country country) bool {
	if p.countries != nil {
		return slices.Contains(p.countries, country.code)
	}
	return !slices.Contains(missingServices[p.key], country.code)
}

func (p provider) retired() bool {
	return p.countries != nil && len(p.countries) == 0
}

// Preferences are carried in the manifest URL and contain only public option keys.
type preferences struct {
	Countries    []string `json:"countries"`
	Types        []string `json:"types"`
	Period       int      `json:"period,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Access       string   `json:"access,omitempty"`
	ProviderMode string   `json:"services,omitempty"`
	Providers    []string `json:"providers,omitempty"`
	Rankings     []string `json:"rankings,omitempty"`
}

func setupPreferences() preferences {
	p := defaultPreferences()
	p.ProviderMode = "separate"
	p.Providers = []string{"netflix", "prime"}
	return p
}

func defaultPreferences() preferences {
	return preferences{
		Countries: []string{"au", "us", "uk"},
		Types:     []string{"movie", "series"},
	}
}

func (p *preferences) normalize() error {
	if len(p.Countries) == 0 || len(p.Types) == 0 {
		return errors.New("Choose at least one country and one content type.")
	}
	for _, slug := range p.Countries {
		if !slices.ContainsFunc(countries, func(c country) bool { return c.slug == slug }) {
			return errors.New("Choose countries from the available markets.")
		}
	}
	for _, name := range p.Types {
		if !slices.ContainsFunc(mediaTypes, func(media mediaType) bool { return media.name == name }) {
			return errors.New("Choose Movies or TV series.")
		}
	}
	if p.Period < 0 || p.Period >= len(chartPeriods) {
		return errors.New("Choose a chart period from the list.")
	}
	for _, genre := range p.Genres {
		if !hasChoice(genres, genre) {
			return errors.New("Choose genres from the list.")
		}
	}
	if !hasChoice(accessModes, p.Access) || !hasChoice(providerModes, p.ProviderMode) {
		return errors.New("Choose an availability and service option from the lists.")
	}
	if p.ProviderMode == "" {
		p.Providers = nil
	} else if len(p.Providers) == 0 {
		return errors.New("Select at least one service for the service filter.")
	}
	for _, key := range p.Providers {
		if !slices.ContainsFunc(providers, func(provider provider) bool { return provider.key == key }) {
			return errors.New("Choose services from the list.")
		}
	}
	for _, ranking := range p.Rankings {
		if !hasChoice(rankings, ranking) {
			return errors.New("Choose rankings from the list.")
		}
	}
	for _, values := range []*[]string{&p.Countries, &p.Types, &p.Genres, &p.Providers, &p.Rankings} {
		slices.Sort(*values)
		*values = slices.Compact(*values)
	}
	return nil
}

// checkServices applies only to new choices. A saved profile must still open if its services are later retired.
func (p preferences) checkServices() error {
	if p.ProviderMode == "separate" && !slices.ContainsFunc(countries, func(country country) bool {
		return slices.Contains(p.Countries, country.slug) && len(p.providerOptions(country, true)) > 0
	}) {
		return errors.New("Choose a service that matches your countries and availability.")
	}
	return nil
}

func (p preferences) showsRanking(key string) bool {
	if len(p.Rankings) == 0 {
		return key == "trending"
	}
	return slices.Contains(p.Rankings, key)
}

func hasChoice(choices []choice, key string) bool {
	return slices.ContainsFunc(choices, func(option choice) bool { return option.key == key })
}

func (p preferences) allowsChart(country country, media mediaType) bool {
	return slices.Contains(p.Countries, country.slug) && slices.Contains(p.Types, media.name)
}

func (p preferences) allowedOffers() offerType {
	switch p.Access {
	case "stream":
		return streaming
	case "subscription":
		return subscription
	case "free":
		return free
	case "rent":
		return rental
	default:
		return anyOffer
	}
}

func (p preferences) providerAllowed(selected bool) bool {
	switch p.ProviderMode {
	case "include", "separate":
		return selected
	case "exclude":
		return !selected
	default:
		return true
	}
}

func (p preferences) providerOptions(country country, configured bool) []provider {
	offers := p.allowedOffers()
	if !configured {
		offers &= streaming
	}
	var options []provider
	for _, service := range providers {
		if service.servedIn(country) && service.offers&offers != 0 && p.providerAllowed(slices.Contains(p.Providers, service.key)) {
			options = append(options, service)
		}
	}
	return options
}

func (p preferences) filter(discover provider) func(chartTitle) bool {
	selected := make(map[string]bool, len(p.Providers))
	for _, key := range p.Providers {
		selected[key] = true
	}
	offers := p.allowedOffers()
	if discover.key != "" {
		offers &= discover.offers
	}
	return func(title chartTitle) bool {
		if len(p.Genres) > 0 && !slices.ContainsFunc(title.genres, func(genre string) bool {
			return slices.Contains(p.Genres, genre)
		}) {
			return false
		}
		if p.Access == "" && p.ProviderMode == "" && discover.key == "" {
			return true
		}
		for pkg, kind := range title.offers {
			if kind&offers == 0 || discover.key != "" && discover.key != pkg {
				continue
			}
			if p.providerAllowed(selected[pkg]) {
				return true
			}
		}
		return false
	}
}

const maxProfileLength = 2048

func (p preferences) path() string {
	data, err := json.Marshal(p)
	if err != nil {
		panic(err) // Preferences contain only JSON primitive values and slices.
	}
	return "/c/" + base64.RawURLEncoding.EncodeToString(data)
}

func parseProfile(token string) (preferences, error) {
	if token == "" {
		return defaultPreferences(), nil
	}
	var p preferences
	if len(token) > maxProfileLength {
		return p, errors.New("This installation link is too long.")
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(data, &p) != nil {
		return p, errors.New("This installation link is invalid.")
	}
	return p, p.normalize()
}
