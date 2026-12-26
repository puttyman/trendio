package main

import (
	"context"
	"net/http"
	"testing"
)

type exampleSource struct{}

func (exampleSource) chartPage(_ context.Context, request chartRequest, _ string) (chartPage, error) {
	country, media := request.country, request.media
	return chartPage{titles: []chartTitle{{
		meta:   meta{ID: "trendio:" + country.slug + ":example:one", Type: media.name, Name: "Example"},
		genres: []string{"doc"},
		offers: map[string]offerType{"netflix": subscription},
	}}}, nil
}

func (exampleSource) title(_ context.Context, _ country, media mediaType, addonID, sourceID string) (meta, error) {
	if sourceID != "example:one" {
		return meta{}, errTitleGone
	}
	return meta{ID: addonID, Type: media.name, Name: "Example"}, nil
}

func TestAddonAcceptsAnAlternateSource(t *testing.T) {
	handler := newTestAddon(t, exampleSource{}, nil)
	profile := preferences{
		Countries: []string{"au"}, Types: []string{"movie"}, Genres: []string{"doc"},
		Access: "subscription", ProviderMode: "include", Providers: []string{"netflix"},
	}
	response := requestAddon(handler, profile.path()+"/catalog/movie/trendio-au-movie.json")
	if response.Code != http.StatusOK {
		t.Fatalf("catalog status = %d, body = %s", response.Code, response.Body)
	}
	var result struct{ Metas []meta }
	decodeResponse(t, response, &result)
	if len(result.Metas) != 1 || result.Metas[0].ID != "trendio:au:example:one" {
		t.Fatalf("unexpected catalog: %+v", result)
	}
	if got := requestAddon(handler, "/meta/movie/trendio:au:example:one.json").Code; got != http.StatusOK {
		t.Errorf("alternate source metadata status = %d", got)
	}
}
