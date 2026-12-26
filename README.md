<img src="assets/icon.svg" width="64" height="64" alt="">

# Trendy

Trendy brings the daily JustWatch streaming charts into Stremio. Browse up to 100 ranked movies or TV series per country in Australia, the United States, and the United Kingdom. [AU charts](https://www.justwatch.com/au/streaming-charts) · [US charts](https://www.justwatch.com/us/streaming-charts) · [UK charts](https://www.justwatch.com/uk/streaming-charts)

## Install in Stremio

If you have a hosted Trendy manifest URL, paste it into **Addons → Add Addon** in Stremio and select **Install**. On desktop clients without an **Add Addon** button, paste the URL into the search field on the Addons page. [Stremio add-on testing guide](https://github.com/Stremio/stremio-addon-sdk/blob/master/docs/testing.md)

To run Trendy on the same computer as Stremio, install Go 1.22 or newer and run the following commands. [Download Go](https://go.dev/dl/)

```sh
git clone https://github.com/puttyman/trendy.git
cd trendy
go run .
```

Leave the process running and install this manifest URL in Stremio.

```text
http://127.0.0.1:7000/manifest.json
```

## Browse the charts

1. Open **Discover** and select **Movies** or **Series**.
2. In the catalog dropdown, choose **Australia · Trending**, **United States · Trending**, or **United Kingdom · Trending**.
3. Use Stremio’s last filter dropdown to narrow the chart to a listed service such as Stan, Hulu, or BBC iPlayer. The default view combines the chart across services. Provider filters include subscriptions, free viewing, and ad-supported streaming where JustWatch lists them for that region.

Trendy supplies discovery catalogs. Stremio uses IMDb IDs to match titles with its existing metadata and playback sources. Titles without a JustWatch IMDb match open a basic details page with a link to their regional JustWatch listing. Provider availability and playback depend on your location and subscriptions.

## Host it for other devices

Stremio loads the manifest and charts over HTTP. The live add-on needs a running Go process, which can be on the same computer as Stremio or on a server. For a TV, phone, or another computer, put the service behind HTTPS and use the same reachable manifest URL on each device. [Stremio add-on SDK](https://github.com/Stremio/stremio-addon-sdk)

```sh
go build -o trendy .
HOST=0.0.0.0 PORT=7000 ./trendy
```

Set `HOST` and `PORT` to match your host or reverse proxy. For a proxy on the same machine, the default bind address of `127.0.0.1:7000` works. If the public-facing address is `https://trendy.example.com`, install `https://trendy.example.com/manifest.json`.

## JustWatch data

Trendy makes a single request per chart refresh to the GraphQL service used by the JustWatch website. Each chart is cached in memory for an hour, with at most two JustWatch requests in flight across the server. On a temporary failure, Trendy can serve the last good chart for up to 24 hours from when it was fetched. It pauses requests across all charts after a block or rate limit, using `Retry-After` when present. A newly started server needs JustWatch to respond before it can serve a chart.

The website’s GraphQL schema can change and access can be restricted. JustWatch offers a separate partner API for supported integrations. [JustWatch Partner API documentation](https://apis.justwatch.com/docs/api/)

## Development and merge checks

```sh
gofmt -l .
go vet ./...
go test -race -cover ./...
go build ./...
```

The tests use a local mock of JustWatch to verify catalog routing, rank order, regional provider filters, title details, and cache behavior. GitHub Actions runs formatting, vet, the race detector, and a build for pushes and pull requests targeting `main`.

After **Go checks** has passed in GitHub Actions, a repository admin can protect `main` under **Settings → Branches**. Require pull requests and the **Go checks** status from GitHub Actions, and enable **Require branches to be up to date before merging**. GitHub Free supports branch protection for public repositories. [GitHub protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule)
