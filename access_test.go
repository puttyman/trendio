package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPublicSetupRequiresAccessKeyToInstall(t *testing.T) {
	key := strings.Repeat("a", 64)
	handler := protectAddon(newTestAddon(t, exampleSource{}, nil), key, true)
	setup := requestAddon(handler, "/configure")
	if setup.Code != http.StatusOK || !strings.Contains(setup.Body.String(), `name="access-key"`) ||
		strings.Contains(setup.Body.String(), key) {
		t.Fatalf("public setup status = %d and key input was missing or leaked", setup.Code)
	}
	values := url.Values{"country": {"au"}, "type": {"movie"}, "period": {"0"}}
	for _, invalidKey := range []string{"", "incorrect"} {
		values.Set("access-key", invalidKey)
		response := postConfiguration(handler, values)
		if response.Code != http.StatusUnauthorized || response.Header().Get("Location") != "" {
			t.Errorf("invalid key allowed setup: %d", response.Code)
		}
	}

	values.Set("access-key", key)
	link := postConfiguration(handler, values)
	configurePath := link.Header().Get("Location")
	mount := "/access/" + key
	if link.Code != http.StatusSeeOther || !strings.HasPrefix(configurePath, mount+"/c/") {
		t.Fatal("verified key did not produce a private configuration link")
	}
	profilePath := strings.TrimSuffix(configurePath, "/configure#install")
	manifestPath := profilePath + "/manifest.json"
	manifest := requestAddon(handler, manifestPath)
	if manifest.Code != http.StatusOK || manifest.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("private manifest status = %d, headers = %v", manifest.Code, manifest.Header())
	}
	for _, path := range []string{"/manifest.json", strings.TrimPrefix(manifestPath, mount), "/catalog/movie/trendio-au-movie.json"} {
		if got := requestAddon(handler, path).Code; got != http.StatusNotFound {
			t.Errorf("unprotected path %s status = %d, want 404", path, got)
		}
	}
	catalogPath := profilePath + "/catalog/movie/trendio-au-movie/genre=Disney%2B&skip=100.json"
	if got := requestAddon(handler, catalogPath).Code; got != http.StatusOK {
		t.Errorf("protected catalog with encoded provider option status = %d, want 200", got)
	}
}

func TestConfiguredAccessFailsClosedForInvalidSecret(t *testing.T) {
	handler := protectAddon(newTestAddon(t, nil, nil), "", true)
	if got := requestAddon(handler, "/manifest.json").Code; got != http.StatusServiceUnavailable {
		t.Errorf("invalid server key status = %d, want 503", got)
	}
}
