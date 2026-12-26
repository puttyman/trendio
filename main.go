//go:build !js

package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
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

	source := newJustWatch(justWatchEndpoint(), &http.Client{})
	key, accessConfigured := os.LookupEnv("TRENDIO_ACCESS_KEY")
	dataDir := os.Getenv("TRENDIO_DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		log.Fatalf("Creating the data directory: %v", err)
	}
	db, err := openDatabase(filepath.Join(dataDir, "trendio.db"))
	if err != nil {
		log.Fatalf("Opening the database: %v", err)
	}
	library, err := newLibrary(source, db, refreshInterval())
	if err != nil {
		log.Fatalf("Opening the database: %v", err)
	}
	profiles := fileProfiles{dir: dataDir}
	if err := library.queueSaved(context.Background(), profiles); err != nil {
		log.Printf("Queueing saved profiles: %v", err)
	}
	library.start(context.Background())
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           protectAddon(newAddon(library, profiles), key, accessConfigured),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Trendio is listening on %s. Setup at /configure. Charts refresh every %v.", server.Addr, library.interval)
	log.Fatal(server.ListenAndServe())
}
