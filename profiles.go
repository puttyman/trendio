package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var profileIDPattern = regexp.MustCompile(`^p_[0-9a-f]{32}$`)
var errProfileMissing = errors.New("saved profile not found")

type profileStore interface {
	load(context.Context, string) ([]byte, error)
	save(context.Context, string, []byte) error
}

func profileFor(ctx context.Context, store profileStore, token string) (preferences, error) {
	if !strings.HasPrefix(token, "p_") {
		return parseProfile(token)
	}
	if !profileIDPattern.MatchString(token) || store == nil {
		return preferences{}, errProfileMissing
	}
	data, err := store.load(ctx, token)
	if err != nil {
		return preferences{}, err
	}
	var profile preferences
	if err := json.Unmarshal(data, &profile); err != nil {
		return preferences{}, err
	}
	return profile, profile.normalize()
}

func saveProfile(ctx context.Context, store profileStore, token string, profile preferences) (string, error) {
	if store == nil {
		return profile.path(), nil
	}
	if strings.HasPrefix(token, "p_") {
		if _, err := profileFor(ctx, store, token); err != nil {
			return "", err
		}
	} else {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return "", err
		}
		token = "p_" + hex.EncodeToString(id[:])
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return "", err
	}
	if err := store.save(ctx, token, data); err != nil {
		return "", err
	}
	return "/c/" + token, nil
}
