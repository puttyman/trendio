<img src="assets/icon.svg" width="64" height="64" alt="">

# Trendio

**Find what’s worth watching on Netflix, Disney+, Prime Video and more, right inside Stremio.** Not only what’s trending, but what’s popular and highly rated too.

Trendio is a self-hosted Stremio add-on that turns [JustWatch streaming charts](https://www.justwatch.com/au/streaming-charts) into catalogs you can browse in Discover. Follow the services you use, or see what’s popular on the ones you don’t subscribe to, in your country or someone else’s.

![Trendio’s setup page, with countries and streaming services to choose from and a live list of the Stremio catalogs they create](docs/screenshot.png)

- **A chart for each service.** Choose from 26 streaming services and stores, including Netflix, Disney+, Hulu, HBO Max, Prime Video, Apple TV, Paramount+, Peacock, Discovery+ and Crunchyroll.
- **15 countries.** Compare what people are watching in Australia, the US, the UK, India, Brazil and more.
- **Trending, popular or highly rated.** Follow daily, weekly or monthly trends for movies and TV series, or find the best rated titles on a service.
- **Your filters.** Narrow charts by genre, or by subscription, free, or rent and buy.
- **See it before you install.** The setup page lists the catalogs you’ll get as you choose, and you can edit them later without changing your install link.
- **Free to host.** Run it with Docker or on the Cloudflare Workers Free plan.

Get started [with Docker](#run-with-docker) or [on Cloudflare](#deploy-on-cloudflare-workers-free), then [install it in Stremio](#install-in-stremio).

Trendio helps you discover titles; it doesn’t stream them. Playback depends on the provider and your access to it.

## Run with Docker

On a Docker host with Docker Compose installed, clone the source and start Trendio. [Docker Compose installation](https://docs.docker.com/compose/install/)

```sh
git clone https://github.com/puttyman/trendio.git
cd trendio
docker compose up -d --build
```

To build and run the image with Docker alone, use these commands from the repository.

```sh
docker build -t trendio:local .
docker run -d --name trendio --restart unless-stopped -p 127.0.0.1:7000:7000 -v trendio-data:/data trendio:local
```

Both examples expose Trendio on port 7000 on the Docker host's loopback interface. To use it on a TV or phone, point a reverse proxy at `127.0.0.1:7000` and give it a reachable HTTPS hostname, such as `trendio.example.com`. If your proxy shares a Docker network with the Trendio container, route to `trendio:7000` on that network. Open the hostname in a browser to reach the setup page. [Stremio add-on hosting requirements](https://github.com/Stremio/stremio-addon-sdk)

With Compose, set `TRENDIO_PORT` to change the host port or `TRENDIO_BIND` to bind to a different host interface. For example, run `TRENDIO_PORT=7100 docker compose up -d` and update your proxy to use port 7100. The `trendio-data` volume preserves saved profiles across restarts and upgrades. Set `TRENDIO_DATA_DIR` to use a different storage directory for a bare Go server.

For a private Docker instance, set `TRENDIO_ACCESS_KEY` before running Compose. To persist the setting across shell sessions, put it in an owner-only `.env` file in the project directory. With plain Docker, pass the exported variable using `docker run -e TRENDIO_ACCESS_KEY ...`. The setup page stays visible and asks for the key before generating an install link.

### Use a prebuilt image

To export the tested AMD64 image, use **Actions → CI → Run workflow** with **Export the tested AMD64 Docker image as an artifact** enabled. If the repository has artifact storage available, download and extract `trendio-linux-amd64`, then run `docker load -i trendio-linux-amd64.tar.gz`. Use the `docker run` command above with the imported `trendio:local` image.

When the project publishes a GitHub release, its workflow publishes an AMD64 and ARM64 image to GHCR. Use the release tag instead of `latest` if you want to pin an upgrade. Private packages require GHCR authentication. [GitHub Container Registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)

```sh
docker run -d --name trendio --restart unless-stopped -p 127.0.0.1:7000:7000 -v trendio-data:/data ghcr.io/puttyman/trendio:latest
```

## Deploy on Cloudflare Workers Free

The Worker compiles the same Go add-on to WebAssembly and runs it in a Durable Object, so TV apps can load many catalogs at once. Other SQLite-backed Durable Objects keep each installation’s settings. Wrangler sets these up when you deploy. Start with a Cloudflare account on Workers Free, Git, Go 1.26 or newer, and Node.js 24 with npm. [Wrangler setup](https://developers.cloudflare.com/workers/wrangler/install-and-update/) · [Workers Free Durable Objects](https://developers.cloudflare.com/workers/platform/pricing/#durable-objects)

### Set up Wrangler

```sh
git clone https://github.com/puttyman/trendio.git
cd trendio
npm install --global wrangler@4.177.0
wrangler login --device
```

Keep Wrangler running during login. Open the verification URL it prints in any browser and enter the displayed code. Use `wrangler whoami` to confirm the account before deploying. [Wrangler login commands](https://developers.cloudflare.com/workers/wrangler/commands/general/#login)

### Deploy for public use

```sh
wrangler deploy
```

Use the `workers.dev` HTTPS address printed by Wrangler. Append `/configure`, choose your catalogs and filters, and select **Generate install link**. Paste the resulting URL into **Stremio → Addons → Add Addon**. Future updates use the same `wrangler deploy` command.

### Deploy with a private install link

For a **private** deployment, generate a key once and upload it as a Worker secret with the first deployment. Keep your existing `.dev.vars` file if you already have a key.

```sh
if [ ! -f .dev.vars ]; then
  (umask 077; printf 'TRENDIO_ACCESS_KEY=%s\n' "$(openssl rand -hex 32)" > .dev.vars)
fi
wrangler deploy --secrets-file .dev.vars
```

Open `https://<your-worker>.workers.dev/configure`. Anyone can view the setup page. To generate an install link, enter the key from `.dev.vars` under **Access key**. The server checks it and adds it to the manifest URL Stremio uses for background requests. Keep both the shared key and generated URL private.

Choose a random key with 32–128 letters, digits, underscores, or hyphens. To rotate a Cloudflare key, use `wrangler secret put TRENDIO_ACCESS_KEY` and reinstall using a new link. Stremio uses the manifest URL to fetch charts, so a browser-only Cloudflare Access login on those routes would interrupt background requests. [Stremio add-on URL settings](https://github.com/Stremio/stremio-addon-sdk/blob/master/docs/advanced.md) · [Cloudflare Access service tokens](https://developers.cloudflare.com/cloudflare-one/access-controls/service-credentials/service-tokens/)

To test either setup before going live, run `wrangler dev --local` and open `http://127.0.0.1:8787/configure`. If `.dev.vars` defines a local key, enter it in the form.

Cloudflare applies Browser Integrity Check before requests reach any `workers.dev` site. For scripted checks, use a descriptive User-Agent. [Cloudflare workers.dev routing](https://developers.cloudflare.com/workers/configuration/routing/workers-dev/#browser-integrity-check-on-workersdev)

## Install in Stremio

1. Open your Trendio server in a browser, for example `https://trendio.example.com/configure`. On the Docker host, use `http://127.0.0.1:7000/configure` for a local check.
2. Choose your settings and select **Generate install link**.
3. Select **Open in Stremio** or **Copy link** and paste it in **Stremio → Addons → Add Addon**. If you install from another device, sign in to the same Stremio account on your TV. [Stremio add-on installation](https://docs.stremio-addons.net/addons/install)

### Edit an installed profile

Open **Addons → Trendio → Configure** in Stremio, update your choices, and select **Save changes**. The manifest URL stays the same. If Stremio still shows the previous catalog list, use **Open in Stremio** or paste the same manifest URL into **Add Addon** to refresh it. The install link can also edit the profile, so keep it private.

If you installed with an older link that embeds all the settings, open **Configure** and generate a saved profile link once. Use the saved link for future edits. The default `/manifest.json` still offers Australian, US, and UK daily charts for movies and TV.

### Choose your options

| Setting | Options |
| --- | --- |
| Markets | Australia, United States, United Kingdom, Argentina, Brazil, Canada, Egypt, France, Germany, India, Italy, Mexico, Poland, Spain, and Türkiye |
| Charts | Movies, TV series, or both. Choose any of **Trending**, **Popular**, and **Highly rated**. Trending has daily, weekly, and monthly periods. |
| Genres | Any genre by default, or titles matching at least one selected genre. |
| Availability | Any availability, subscription or free, subscription only, free or ad-supported, or rent and buy. |
| Services | Create a separate catalog for each chosen service, or combine services with an optional include or exclude filter. |

With separate catalogs or a service selected in Discover, Trendio requests that service's own feed from JustWatch. **Trending** uses the streaming chart for the selected period. **Popular** uses JustWatch's popularity sort. **Highly rated** sorts by IMDb score, and leaves out titles with fewer than 5,000 votes so that a few enthusiastic ratings can't put an unknown title on top. In a combined catalog, excluding a service still allows titles with a matching offer from another service.

## Browse the charts

1. Open **Discover** and select **Movies** or **Series**.
2. In the catalog dropdown, pick a chart such as **Netflix · Australia · Trending** or **Disney+ · Australia · Popular**.
3. In a combined catalog, use Stremio’s last dropdown to narrow the chart to a listed service.
4. Scroll through **Discover** to load more results. Stremio requests up to 100 titles at a time. Trendio follows the JustWatch cursor as needed and applies filters before counting the titles to skip. A short last page can mean the feed has ended or the filters were too selective to fill a full page within the request budget. [Stremio catalog pagination](https://stremio.github.io/stremio-addon-sdk/api/requests/defineCatalogHandler.html)

Trendio supplies discovery catalogs. Stremio uses IMDb IDs to match titles with its existing metadata and playback sources. Titles without a JustWatch IMDb match open a basic details page with a link to their regional JustWatch listing. Provider availability and playback depend on your location and subscriptions.

## JustWatch data

Trendio keeps charts in a SQLite database and answers Stremio from there. It contacts JustWatch only in these cases:

- **On a schedule.** Charts in use are refreshed every 24 hours, up to 500 titles each.
- **On startup,** for charts that came due while Trendio was off. A restart does not repeat recent work.
- **The first time a chart is used.** Its first 100 titles load immediately and the rest follow in the background. Saving a profile also loads up to 50 of its charts ahead of time.

If a refresh fails, Trendio keeps serving the last good chart for up to 30 days. It spaces out background requests and pauses after a block or rate limit, using `Retry-After` when present, even across restarts.

Set `TRENDIO_REFRESH_INTERVAL` to change the schedule, for example `12h`. The minimum is `1h`. With Docker, set it before `docker compose up` or pass it with `docker run -e`. On Cloudflare, add it to `wrangler.toml` and deploy again:

```toml
[vars]
TRENDIO_REFRESH_INTERVAL = "12h"
```

### Storage and housekeeping

Docker and the Go server store charts in `trendio.db`, next to the saved profiles in the data directory. On Cloudflare, they are in the Durable Object’s own SQLite database, and its alarm runs the schedule.

After each refresh, Trendio deletes titles that have left their charts, charts nobody has opened for 14 days, and data too old to serve, then shrinks the file. A deleted chart loads again if someone opens it.

To back up a Docker installation, stop the container and copy the `trendio-data` volume. The database can be rebuilt, but the `p_*.json` profile files cannot.

The website’s GraphQL schema can change and access can be restricted. JustWatch offers a separate partner API for supported integrations. [JustWatch Partner API documentation](https://apis.justwatch.com/docs/api/)

### Add another chart source

The Go server and Worker use the same `chartSource` interface. An adapter supplies ranked titles, maps service and genre IDs to Trendio's filter values, and resolves details for titles without an IMDb ID. The JustWatch adapter owns its API queries and upstream IDs. The tests also exercise the Stremio routes with a second, local source. When adding a selectable source, include its ID in the catalog and cache keys so the source's rankings and refreshes stay independent.

## Development and merge checks

With Go 1.26 or newer, run `go run .` and open `http://127.0.0.1:7000/configure`.

```sh
gofmt -l .
go vet ./...
go test -race -cover ./...
go build ./...
```

The tests use a local mock of JustWatch to verify installation settings, catalog routing, rank order, filters, title details, and cache behavior. GitHub Actions runs formatting, vet, race tests, and a build for pushes and pull requests targeting `main`. It also tests the installation flow in Docker. In Cloudflare’s local Workers runtime, it checks private installation links and loads 16 catalogs at once.

### Check the live sources

Normal tests never call a real site, so they can’t tell when one changes. The **Source checks** workflow does that every day, with one job per source. It uses Trendio’s own code to load charts, follow pages, open a title, and confirm that the services offered in setup have titles, covering a third of the countries each day. If a site blocks the check, it waits 16 minutes before its second try. If a source fails twice in a row, the workflow opens a GitHub issue with the details, and closes it when the check passes again.

You can start it from **Actions → Source checks → Run workflow**, or run a check on your computer. It makes about 15 requests and takes about a minute. Set `TRENDIO_LIVE_ALL=1` to cover every country, such as after changing the service list.

```sh
go test -tags live -count=1 -v -run '^TestLiveJustWatch$' .
```

To cover a new source, add a test named `TestLive<Source>` and add `<Source>` to the list in `.github/workflows/source-checks.yml`. GitHub runs scheduled workflows only from the default branch, and pauses them in public repositories after 60 days without activity.

After **Go checks** has passed in GitHub Actions, a repository admin can protect `main` under **Settings → Branches**. Require pull requests and the **Go checks** status from GitHub Actions, and enable **Require branches to be up to date before merging**. GitHub Free supports branch protection for public repositories. [GitHub protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule)

## Related Stremio add-ons

- MediaFusion lets users configure catalogs before installing and reopen the same profile later. [Install flow](https://github.com/mhdzumair/MediaFusion/blob/main/docs/integrations/stremio.md) · [Configure route](https://github.com/mhdzumair/MediaFusion/blob/main/backend/src/routes/configure.rs)
- Streaming Catalogs shows country and provider choices alongside a manual install URL. [Configuration source](https://github.com/rleroi/Stremio-Streaming-Catalogs-Addon/blob/master/vue/src/App.vue)

## License

Trendio is available under the [MIT License](LICENSE).
