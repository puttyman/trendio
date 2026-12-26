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
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           newAddon(source),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Trendio is listening on %s. Manifest at /manifest.json", server.Addr)
	log.Fatal(server.ListenAndServe())
}
