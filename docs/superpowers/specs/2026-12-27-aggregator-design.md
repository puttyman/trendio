# Trendio as an aggregator: design and plan

Status: **approved 2026-12-27**, with separate rows for each source. Phase 1 shipped in 0.5.2. Phase 2 shipped in 0.6.0. Phase 3 is on the `highly-rated` branch.

## Aim of the project

Trendio helps people find what is worth watching across streaming services. That is broader than what is trending. It covers four questions:

| Question | Chart |
| --- | --- |
| What is rising right now? | Trending |
| What do people watch most overall? | Popular |
| What are people actively watching? | Most watched |
| What is well liked? | Highly rated |

This statement goes at the top of the README.

## What we want

- Catalogs that always load, including when a TV app requests many at once.
- Charts from several popular sites, so Trendio does not depend on JustWatch alone.
- Requests served from a database. Sites are contacted on a schedule (daily by default), on startup, and the first time someone asks for a chart we don't have.
- A refresh interval that can be set with an environment variable.
- SQLite when self-hosted, and the storage we already use on Cloudflare.
- Documentation that names every site we pull from.

Not goals: streaming titles, crawling whole sites, getting around bot protection.

## The empty catalog bug

**Cause.** On Cloudflare, one Go program is shared by every request in a Worker isolate. Workers do not let one request wait on network activity that belongs to another. `justWatch.slots` (`justwatch.go`) allows two JustWatch calls at a time, so a third request waits for a slot owned by a different request. Cloudflare cancels it as hung. Its refresh never finishes, so that chart keeps failing afterwards.

**Evidence** (local Workers runtime, live JustWatch data, 8 catalogs):

| Setup | Result |
| --- | --- |
| Current Worker, one request at a time | 8 of 8 load |
| Current Worker, 16 at once | Only the first two charts load. The rest return 500, then 503 when retried one at a time |
| Native Go server, 16 at once | 48 of 48 load |
| Throwaway spike: same Go code inside a Durable Object, 16 at once | 48 of 48 load |

**Not confirmed.** The labels in the TV photo ("Popular Movies", "Adventure") are not names Trendio generates, and Trendio has no Adventure genre. The app may have renamed them, or they may belong to another add-on. The bug above is real either way.

**Not a Trendio bug.** The photo shows the title "Ray Gunn" with the description, cast and runtime of the Cliff Booth film. JustWatch, Simkl and Stremio's own metadata service agree on the IDs for both films, so the TV app is mixing the two on screen.

## Sources

Checked 2026-12-27.

| Source | What it adds | Access | Decision |
| --- | --- | --- | --- |
| JustWatch | Trending and popular, per country and service. 1,563 of 1,600 sampled titles had IMDb IDs | Unofficial GraphQL endpoint, no key. robots.txt allows all. We have not found terms covering this endpoint. The partner API needs a contract | Keep |
| Simkl | Most watched today, week and month. Global, not per service. IMDb IDs on 100 of 100 movies and 495 of 500 shows sampled | Published JSON files, free. Docs ask for `client_id`, app name, version and User-Agent. **Row titles must include "Simkl"** | Add first |
| Streaming Availability API (Movie of the Night) | Official daily top 10 for Netflix, Prime Video, Disney+, Apple TV, HBO Max and Crunchyroll, by country | Free key, 1,000 requests a month, one per service and country. Its FAQ allows caching for as long as needed and commercial use, and requires attribution for public data | Add when a key is set |
| Netflix Top 10 | Netflix's own weekly top 10 per country | Published 34 MB TSV file, no key. Titles only, no IDs | Add second |
| TMDB | Popularity, filterable by country and service | Free key, non-commercial, logo and notice required, cache for 6 months at most. Availability data comes from JustWatch, so this is only partly independent | Optional, when a key is set |
| Trakt | Trending and most watched | Needs an app key. We could not read its current limits or terms | Later, after checking |
| MDBList | Ratings from many sites, and lists made by its users | Free key, 1,000 requests a day | Later, if we want ratings beyond IMDb |
| Limelight | Top 10s in many countries | Website only, no API found | Skip |
| FlixPatrol | Daily top 10 for many services | Returned a 403 bot challenge. Paid API, listed at $9.99 a month for 1,000 calls | Skip unless you want to pay |
| Reelgood | Similar to JustWatch | No public API found, terms not found | Skip |

### Being a good client

The way to avoid blocks is to ask for very little. We will not rotate proxies, imitate browsers or solve challenges: that is fragile, and it turns a tolerated client into an unwelcome one.

- Prefer published files and official APIs.
- Send an honest `Trendio-Stremio/<version>` User-Agent.
- One request at a time per source, about 4 seconds apart. Each installation starts its schedule when its charts were first used, so installations do not all run at once.
- On 429 or 403, stop that source and honour `Retry-After`. Store the pause so a restart does not reset it.
- Refresh only charts people use, never every country and service combination.

## Approaches

**Where the crawler and database live on Cloudflare**

1. **One Durable Object that runs the add-on, its SQLite database and its alarm (recommended).** It fixes the hang, uses the product we already deploy, and allows 30 seconds of CPU per run on the Free plan. Its alarm can follow an environment variable. All traffic goes through one object, which suits a personal or small shared instance.
2. D1 plus a Cron Trigger. D1 is easier to query from outside, but Workers Free allows only 10 ms of CPU per cron run, the schedule is fixed at deploy time, and the hang needs a separate fix.
3. Fix only the semaphore. Smallest change, but still scrapes in real time.

**Which source answers which question**

| Chart | Source |
| --- | --- |
| Trending | JustWatch streaming charts, per service and country (exists today) |
| Popular | JustWatch popularity, per service and country (exists today). TMDB if enabled |
| Most watched | Official top 10s per service and country (Streaming Availability API, or Netflix's own file without a key), Simkl worldwide |
| Highly rated (new) | JustWatch sorted by IMDb score, per service and country, with a minimum of 5,000 votes so obscure titles don't dominate |

Measured on nine services in Australia and Poland: 20,000 votes left Crunchyroll with 14 movies and MUBI with no series, and 1,000 put unknown titles on top.

**How sources appear in Stremio: A chosen**

- **A. Labelled by source (recommended first).** "Netflix · Australia · Trending" stays JustWatch. New rows are "Netflix Top 10 · Australia" and "Trending on Simkl". Rankings stay explainable, attribution is simple, and one failing source affects only its own rows. More rows.
- **B. One blended chart.** Fewer rows, and titles ranked highly by several sites rise. The order matches no site, and a failing source shifts it. Simkl is global and has naming rules, so it would stay separate or be named in the title.

Both use the same stored data, so B can follow A.

## Design

```
Stremio ──> catalog request ──> database ──> response
                                   ^
startup / timer / first request ──> refresher ──> JustWatch, Simkl, Netflix, TMDB
```

**Storage.** One Go interface, two implementations: `modernc.org/sqlite` (no C compiler needed) at `$TRENDIO_DATA_DIR/trendio.db`, and the Durable Object's SQLite on Cloudflare.

- `feeds`: one row per chart (source, country, type, ranking, period, service), when it was last requested, last refreshed, next due, and the last error.
- `pages`: one row per page of up to 100 titles, stored as JSON. This keeps row writes low.
- `sources`: pause-until time per source.
- `title_ids`: matches from a source's title to an IMDb ID. Added with the first source that needs it.
- `details`: details for titles without an IMDb ID.

**Refreshing**

- `TRENDIO_REFRESH_INTERVAL`, default `24h`, minimum `1h`. Netflix is checked at most daily, since its data is weekly.
- On startup, refresh only charts older than the interval, so restarts do not cause extra scraping. A Worker has no startup, so its first request sets the alarm.
- Saving a profile queues its charts. Saved profiles queue up to 50 charts. Charts not requested for 14 days are deleted.
- A request for a chart we have never stored fetches its first page immediately, then queues the rest. Every other request reads only the database.
- Each refresh stores up to 5 pages (500 titles). A profile with 24 charts is about 120 requests a day.
- A new snapshot replaces the old one only when complete. If a refresh fails, the last good chart is served for up to 30 days.
- Housekeeping runs after each refresh. It deletes titles that left their charts, unused charts, data too old to serve and old title details, then shrinks the file.
- Cloudflare Free allows 50 outgoing requests per run, so the alarm does up to 40 and reschedules itself.

**Compatibility.** Existing install links, saved profiles and catalog IDs keep working. New sources use new catalog IDs and are off until selected in setup.

## Plan

Each phase can ship by itself. Write the failing test first in each. Every new source ships with offline tests for broken replies, and a `TestLive<Source>` check in the daily **Source checks** workflow.

1. **Fix the hang.** Add a `TrendioApp` Durable Object in `cloudflare/worker.mjs` that runs the Go handler, forward all requests to it, and add its binding and `v2` migration to `wrangler.toml`. Extend `cloudflare/smoke.mjs` to request 8 catalogs at once from a mock JustWatch, twice, and require every one to load. This needs a configurable upstream URL for tests.
   *Done when* that test fails on today's code and passes on the new code.
2. **Database and refresher.** Add the storage interface, both implementations, the scheduler and `TRENDIO_REFRESH_INTERVAL`. Replace `chartCache` in `cache.go`. Raise `go.mod` to Go 1.26, which the SQLite package requires and the Dockerfile already uses.
   *Done when* a restarted server serves stored charts with the network off, a failed refresh keeps the old chart, and a restart inside the interval makes no requests.
3. **Highly rated.** Add it as a third ranking beside Trending and Popular, with its own catalog IDs (`-rated`) and a setup option, off by default.
   *Done when* each service offers a Highly rated catalog and existing profiles are unchanged.
4. **Several sources, starting with Simkl.** Add a source ID to `chartRequest`, storage keys and catalog IDs. Move the one-provider assumptions out of `addon.go`. Add source choices to the setup page and its preview.
   *Done when* old profiles produce the same manifest as before, and Simkl rows load while JustWatch is failing.
5. **Official top 10s by service.** Use the Streaming Availability API when `TRENDIO_MOTN_KEY` is set. Rows are named like "Disney+ Top 10 · Australia". Track the monthly quota and stop before it runs out: 1,000 requests covers about 33 service and country pairs a day. Confirm which services have charts in each country before offering them.
   *Done when* a daily refresh uses one request per service and country, and reaching the quota keeps the last stored chart.
6. **Netflix Top 10 without a key.** Stream the file and keep only the latest week. Match titles through JustWatch search. Exact matching against each region's 400 most popular Netflix titles found 30 of 40, so search is needed. Log and skip titles that still don't match.
   *Done when* at least 9 in 10 titles match for AU, US and UK. Check early that the 34 MB file fits Cloudflare's CPU limit. If not, make this source Docker only.
7. **TMDB, optional.** Enabled by `TRENDIO_TMDB_TOKEN`, with the required logo and notice on the setup page.
8. **Documentation.** Update each phase's docs as it ships, then review the whole README:
   - Open with the project aim above: trending, popular, most watched and highly rated.
   - "Where the charts come from": every site, with a link, what we take, how often, and its required credit.
   - Replace the JustWatch-only wording in the introduction, manifest description and setup page.
   - `TRENDIO_REFRESH_INTERVAL`, where the database lives, how to back it up, and the Go 1.26 requirement.
   - Credits on the setup page, and a note that Trendio is not affiliated with these sites.

## Risks

- JustWatch's endpoint is unofficial and may change or close. Stored charts cover up to 30 days, and other sources keep working.
- Simkl and Netflix do not replace JustWatch's per-service charts for every country. TMDB is the closest fallback.
- The Durable Object fix was tested locally, not on the live deployment.
