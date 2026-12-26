<img src="assets/icon.svg" width="64" height="64" alt="">

# Trendy

Trendy brings the JustWatch streaming charts into Stremio. Set up your own mix of countries, movies and TV series, and filter each chart by genre or where you can watch. Each catalog starts with the top 100 titles for that market, content type, and chart period. [JustWatch Streaming Charts](https://www.justwatch.com/au/streaming-charts)

## Run with Docker

On a Docker host with Docker Compose installed, clone the source and start Trendy. [Docker Compose installation](https://docs.docker.com/compose/install/)

```sh
git clone https://github.com/puttyman/trendy.git
cd trendy
docker compose up -d --build
```

To build and run the image with Docker alone, use these commands from the repository.

```sh
docker build -t trendy:local .
docker run -d --name trendy --restart unless-stopped -p 127.0.0.1:7000:7000 trendy:local
```

Both examples expose Trendy on port 7000 on the Docker host's loopback interface. To use it on a TV or phone, point a reverse proxy at `127.0.0.1:7000` and give it a reachable HTTPS hostname, such as `trendy.example.com`. If your proxy shares a Docker network with the Trendy container, route to `trendy:7000` on that network. Open the hostname in a browser to reach the setup page. [Stremio add-on hosting requirements](https://github.com/Stremio/stremio-addon-sdk)

With Compose, set `TRENDY_PORT` to change the host port or `TRENDY_BIND` to bind to a different host interface. For example, run `TRENDY_PORT=7100 docker compose up -d` and update your proxy to use port 7100. Restarting the container clears the chart cache. Your installation settings are part of the URL, so the same install link still works.

### Use a prebuilt image

To export the tested AMD64 image, use **Actions → CI → Run workflow** with **Export the tested AMD64 Docker image as an artifact** enabled. If the repository has artifact storage available, download and extract `trendy-linux-amd64`, then run `docker load -i trendy-linux-amd64.tar.gz`. Use the `docker run` command above with the imported `trendy:local` image.

When the project publishes a GitHub release, its workflow publishes an AMD64 and ARM64 image to GHCR. Use the release tag instead of `latest` if you want to pin an upgrade. Private packages require GHCR authentication. [GitHub Container Registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)

```sh
docker run -d --name trendy --restart unless-stopped -p 127.0.0.1:7000:7000 ghcr.io/puttyman/trendy:latest
```

## Deploy on Cloudflare Workers Free

The Worker compiles the same Go add-on to WebAssembly and runs on Cloudflare’s Workers runtime. You need Go 1.22 or newer and Wrangler, which runs on a supported Node.js version. [Wrangler setup](https://developers.cloudflare.com/workers/wrangler/install-and-update/) · [Workers Free limits](https://developers.cloudflare.com/workers/platform/limits/)

From the project directory, authenticate Wrangler. Use device login if your browser is on a different machine from the terminal. [Wrangler login commands](https://developers.cloudflare.com/workers/wrangler/commands/general/#login)

```sh
wrangler login --device
```

For a **private** deployment, generate a key once and upload it as a Worker secret with the first deployment. Keep your existing `.dev.vars` file if you already have a key.

```sh
if [ ! -f .dev.vars ]; then
  (umask 077; printf 'TRENDY_ACCESS_KEY=%s\n' "$(openssl rand -hex 32)" > .dev.vars)
fi
wrangler deploy --secrets-file .dev.vars
```

Open `https://<your-worker>.workers.dev/access/<your-key>/configure` with the key from `.dev.vars`. Copy the manifest URL this page generates into Stremio. The key stays in the URL when Stremio fetches charts, so it works with clients that fetch catalogs in the background. Treat the install link like a password. To rotate it, use `wrangler secret put TRENDY_ACCESS_KEY` and reinstall with the new link. A browser-only Cloudflare Access login on the manifest or catalog routes would interrupt Stremio's background requests. [Stremio add-on URL settings](https://github.com/Stremio/stremio-addon-sdk/blob/master/docs/advanced.md) · [Cloudflare Access service tokens](https://developers.cloudflare.com/cloudflare-one/access-controls/service-credentials/service-tokens/)

For a **public** deployment, run `wrangler deploy` with no access key set on the Worker, then open its `/configure` page. For local Worker testing use `wrangler dev --local`.

Cloudflare applies Browser Integrity Check before requests reach any `workers.dev` site. For scripted checks, use a descriptive User-Agent. [Cloudflare workers.dev routing](https://developers.cloudflare.com/workers/configuration/routing/workers-dev/#browser-integrity-check-on-workersdev)

## Install in Stremio

1. Open your Trendy server in a browser, for example `https://trendy.example.com/configure`. On the Docker host, use `http://127.0.0.1:7000/configure` for a local check.
2. Choose your settings and select **Generate install link**.
3. Select **Open in Stremio** or **Copy link** and paste it in **Stremio → Addons → Add Addon**. If you install from another device, sign in to the same Stremio account on your TV. [Stremio add-on installation](https://docs.stremio-addons.net/addons/install)

Use Stremio’s **Configure** action to reopen your choices and generate a new link. Install that link to apply changes to your catalogs. The default `/manifest.json` still offers Australian, US, and UK daily charts for movies and TV.

### Choose your options

| Setting | Options |
| --- | --- |
| Markets | Australia, United States, United Kingdom, Argentina, Brazil, Canada, Egypt, France, Germany, India, Italy, Mexico, Poland, Spain, and Türkiye |
| Charts | Movies, TV series, or both. Daily, weekly, or monthly rankings. |
| Genres | Any genre by default, or titles matching at least one selected genre. |
| Availability | Any availability, subscription or free, subscription only, free or ad-supported, or rent and buy. |
| Services | Any service, only selected services, or hide selected services. The setup page lists common services and stores. |

Trendy applies filters to the top 100 without changing their rank order. If you exclude a service, a title can still appear when another offer matches your settings. For example, to avoid subscriptions and rentals, choose **Free or with ads**. Service availability comes from JustWatch for the catalog's country.

## Browse the charts

1. Open **Discover** and select **Movies** or **Series**.
2. In the catalog dropdown, pick one of your country charts, such as **Australia · Trending**.
3. If available, use Stremio’s last dropdown to narrow the chart to a listed service.

Trendy supplies discovery catalogs. Stremio uses IMDb IDs to match titles with its existing metadata and playback sources. Titles without a JustWatch IMDb match open a basic details page with a link to their regional JustWatch listing. Provider availability and playback depend on your location and subscriptions.

## JustWatch data

Trendy loads each country, content type, and period on demand. Everyone using the same instance shares an hourly cache for that chart, and their filters run locally against it. At most two JustWatch requests are in flight per instance. On a temporary failure, Trendy can serve the last good chart for up to 24 hours from when it was fetched. It pauses requests across all charts after a block or rate limit, using `Retry-After` when present. A newly started server or a fresh Worker isolate needs JustWatch to respond before it can serve a chart.

The website’s GraphQL schema can change and access can be restricted. JustWatch offers a separate partner API for supported integrations. [JustWatch Partner API documentation](https://apis.justwatch.com/docs/api/)

### Add another chart source

The Go server and Worker use the same `chartSource` interface. An adapter supplies ranked titles, maps service and genre IDs to Trendy's filter values, and resolves details for titles without an IMDb ID. The JustWatch adapter owns its API queries and upstream IDs. The tests also exercise the Stremio routes with a second, local source. When adding a selectable source, include its ID in the catalog and cache keys so the source's rankings and refreshes stay independent.

## Development and merge checks

With Go 1.22 or newer, run `go run .` and open `http://127.0.0.1:7000/configure`.

```sh
gofmt -l .
go vet ./...
go test -race -cover ./...
go build ./...
```

The tests use a local mock of JustWatch to verify installation settings, catalog routing, rank order, filters, title details, and cache behavior. GitHub Actions runs formatting, vet, race tests, and a build for pushes and pull requests targeting `main`. It also tests the installation flow in Docker and checks private installation links in Cloudflare’s local Workers runtime.

After **Go checks** has passed in GitHub Actions, a repository admin can protect `main` under **Settings → Branches**. Require pull requests and the **Go checks** status from GitHub Actions, and enable **Require branches to be up to date before merging**. GitHub Free supports branch protection for public repositories. [GitHub protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule)

## Related Stremio add-ons

- MediaFusion lets users configure catalogs before installing and reopen the same profile later. [Install flow](https://github.com/mhdzumair/MediaFusion/blob/main/docs/integrations/stremio.md) · [Configure route](https://github.com/mhdzumair/MediaFusion/blob/main/backend/src/routes/configure.rs)
- Streaming Catalogs shows country and provider choices alongside a manual install URL. [Configuration source](https://github.com/rleroi/Stremio-Streaming-Catalogs-Addon/blob/master/vue/src/App.vue)
