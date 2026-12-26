//go:build !js

package main

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

type sqliteDatabase struct{ db *sql.DB }

func openDatabase(path string) (*sqliteDatabase, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection keeps the settings below, and lets SQLite serve one statement at a time.
	db.SetMaxOpenConns(1)
	for _, setting := range []string{
		"PRAGMA auto_vacuum = INCREMENTAL", // Must come before the first table.
		"PRAGMA journal_mode = WAL",
		"PRAGMA journal_size_limit = 1048576",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA busy_timeout = 5000",
	} {
		if _, err := db.Exec(setting); err != nil {
			db.Close()
			return nil, fmt.Errorf("opening %s: %w", path, err)
		}
	}
	return &sqliteDatabase{db: db}, nil
}

func (d *sqliteDatabase) close() error { return d.db.Close() }

func (d *sqliteDatabase) query(statement string, args ...any) ([][]any, error) {
	rows, err := d.db.Query(statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var result [][]any
	for rows.Next() {
		row := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range row {
			targets[i] = &row[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (d *sqliteDatabase) compact() error {
	_, err := d.query("PRAGMA incremental_vacuum")
	return err
}
