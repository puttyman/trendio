package main

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var accessKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

type accessContextKey struct{}

type requestAccess struct {
	key   string
	mount string
}

func accessFromRequest(r *http.Request) requestAccess {
	access, _ := r.Context().Value(accessContextKey{}).(requestAccess)
	return access
}

func mountPath(r *http.Request) string {
	return accessFromRequest(r).mount
}

func accessKeyMatches(key, supplied string) bool {
	return subtle.ConstantTimeCompare([]byte(key), []byte(supplied)) == 1
}

func protectAddon(handler http.Handler, key string, configured bool) http.Handler {
	if !configured {
		return handler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !accessKeyPattern.MatchString(key) {
			writeError(w, http.StatusServiceUnavailable, "Trendio access key is not configured correctly.")
			return
		}

		access := requestAccess{key: key}
		switch r.URL.Path {
		case "/", "/configure", "/healthz", "/static/assets/icon.svg", "/static/web/configure.css", "/static/web/configure.js":
			handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessContextKey{}, access)))
			return
		}

		escaped, privateRoute := strings.CutPrefix(r.URL.EscapedPath(), "/access/")
		supplied, rest, _ := strings.Cut(escaped, "/")
		if !privateRoute || !accessKeyMatches(key, supplied) {
			writeError(w, http.StatusNotFound, "Not found")
			return
		}
		access.mount = "/access/" + supplied
		escapedPath := "/" + rest
		decodedPath, err := url.PathUnescape(escapedPath)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid request path")
			return
		}
		privateRequest := r.WithContext(context.WithValue(r.Context(), accessContextKey{}, access))
		privateURL := *r.URL
		privateURL.Path = decodedPath
		privateURL.RawPath = escapedPath
		privateRequest.URL = &privateURL
		handler.ServeHTTP(w, privateRequest)
	})
}
