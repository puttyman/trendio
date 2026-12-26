package main

import (
	"context"
	"errors"
	"time"
)

var errTitleGone = errors.New("no source title found")

// chartSource maps an upstream catalog to Trendio's shared genres, service keys,
// offer types, and Stremio metadata. Titles are returned in the source's rank order.
type chartSource interface {
	chartPage(ctx context.Context, chart chartRequest, cursor string) (chartPage, error)
	title(ctx context.Context, region country, media mediaType, addonID, sourceID string) (meta, error)
}

type chartPage struct {
	titles []chartTitle
	next   string
}

type chartRequest struct {
	country country
	media   mediaType
	period  chartPeriod
	ranking string
	service provider
}

type upstreamCooldown struct {
	until time.Time
}

func (e *upstreamCooldown) Error() string {
	return "source access paused until " + e.until.UTC().Format(time.RFC3339)
}

type chartTitle struct {
	meta   meta
	genres []string
	// The empty key represents offers from services outside Trendio's selector.
	offers map[string]offerType
}
