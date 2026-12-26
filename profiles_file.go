//go:build !js

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

type fileProfiles struct{ dir string }

func (s fileProfiles) load(_ context.Context, id string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errProfileMissing
	}
	return data, err
}

func (s fileProfiles) save(_ context.Context, id string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(s.dir, ".profile-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(s.dir, id+".json"))
}
