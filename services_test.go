package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestServicesAreOnlyOfferedWhereTheyHaveTitles(t *testing.T) {
	missing := map[string][]string{
		"google": {"AU", "US", "GB", "AR", "BR", "CA", "EG", "FR", "DE", "IN", "IT", "MX", "PL", "ES", "TR"},
		"apple":  {"TR"}, "disney": {"IN"}, "max": {"CA", "EG", "IN"}, "amazon": {"EG"}, "plex": {"EG", "TR"},
		"paramount": {"EG", "IN", "PL", "ES", "TR"},
	}
	for _, service := range providers {
		for _, country := range countries {
			if service.countries != nil && len(missing[service.key]) == 0 {
				continue // Regional services list their own countries.
			}
			want := true
			for _, code := range missing[service.key] {
				want = want && code != country.code
			}
			profile := preferences{ProviderMode: "separate", Providers: []string{service.key}}
			if got := len(profile.providerOptions(country, true)) == 1; got != want {
				t.Errorf("%s offered in %s = %v, want %v", service.name, country.name, got, want)
			}
		}
	}
}

func TestSavedProfileSurvivesARetiredService(t *testing.T) {
	for _, test := range []struct {
		services []string
		want     string
	}{
		{[]string{"google", "netflix"}, "trendio-au-movie-netflix"},
		{[]string{"google"}, ""},
	} {
		profile := preferences{
			Countries: []string{"au"}, Types: []string{"movie"}, ProviderMode: "separate", Providers: test.services,
		}
		data, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		store := fileProfiles{dir: t.TempDir()}
		id := "p_" + strings.Repeat("a", 32)
		if err := store.save(context.Background(), id, data); err != nil {
			t.Fatal(err)
		}
		handler := newTestAddon(t, nil, store)
		for _, base := range []string{"/c/" + id, profile.path()} {
			response := requestAddon(handler, base+"/manifest.json")
			if response.Code != http.StatusOK || strings.Contains(response.Body.String(), `"catalogs":null`) {
				t.Fatalf("%v manifest: %d %s", test.services, response.Code, response.Body)
			}
			var manifest struct{ Catalogs []catalogManifest }
			decodeResponse(t, response, &manifest)
			var ids []string
			for _, catalog := range manifest.Catalogs {
				ids = append(ids, catalog.ID)
			}
			if got := strings.Join(ids, ","); got != test.want {
				t.Errorf("%v catalogs = %q, want %q", test.services, got, test.want)
			}
			setup := requestAddon(handler, base+"/configure")
			if setup.Code != http.StatusOK || strings.Contains(setup.Body.String(), "Google Play Movies") {
				t.Errorf("%v setup page: status %d, or it still offers the retired service", test.services, setup.Code)
			}
		}
	}
}
