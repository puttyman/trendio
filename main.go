//go:build !js

package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	host := os.Getenv("HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "7000"
	}

	source := newJustWatch("https://apis.justwatch.com/graphql", &http.Client{})
	key, accessConfigured := os.LookupEnv("TRENDIO_ACCESS_KEY")
	dataDir := os.Getenv("TRENDIO_DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           protectAddon(newAddon(source, fileProfiles{dir: dataDir}), key, accessConfigured),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Trendio is listening on %s. Setup at /configure", server.Addr)
	log.Fatal(server.ListenAndServe())
}
