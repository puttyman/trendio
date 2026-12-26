import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout } from "node:timers/promises";

const key = "trendio_ci_example_key_for_local_tests_2026";
const mount = "/access/" + key;
const port = process.env.TRENDIO_SMOKE_PORT || "18787";
const base = "http://127.0.0.1:" + port;

// A slow JustWatch stand-in, so that requests for different charts overlap.
const upstreamRequests = [];
const upstream = createServer(async (request, response) => {
  let body = "";
  for await (const chunk of request) body += chunk;
  const { query, variables } = JSON.parse(body);
  const { filter } = variables;
  const popular = query.includes("popularTitles");
  // Charts for all services together have no package filter.
  const service = !filter.packages ? "combined" : filter.packages.includes("nfx") ? "netflix" : "amazonprimevideo";
  const series = (filter.objectType ?? filter.objectTypes[0]) === "SHOW";
  const name = [service, series ? "series" : "movie", popular ? "popular" : "trending"].join(" ");
  // One chart has a second page, which only the background refresh loads.
  const second = variables.after === "2";
  const hasNextPage = name === "netflix movie popular" && !second;
  upstreamRequests.push(name + variables.after);
  await setTimeout(150);
  const edge = {
    streamingChartInfo: { rank: 1 },
    node: {
      id: series ? "ts1" : "tm1",
      content: {
        title: name,
        externalIds: { imdbId: second ? "tt0000002" : "tt0000001" },
      },
      offers: [{ monetizationType: "FLATRATE", package: { technicalName: service } }],
    },
  };
  response.setHeader("Content-Type", "application/json");
  response.end(JSON.stringify({
    data: { [popular ? "popularTitles" : "streamingCharts"]: { pageInfo: { hasNextPage, endCursor: "2" }, edges: [edge] } },
  }));
}).listen(0, "127.0.0.1");
await once(upstream, "listening");
const upstreamPort = upstream.address().port;

const storage = await mkdtemp(join(tmpdir(), "trendio-smoke-"));
const startWorker = () => spawn("wrangler", [
  "dev", "--local", "--persist-to", storage, "--port", port, "--inspector-port", "0",
  "--var", "TRENDIO_ACCESS_KEY:" + key,
  "--var", "TRENDIO_JUSTWATCH_URL:http://127.0.0.1:" + upstreamPort + "/graphql",
], {
  stdio: "inherit",
  env: { ...process.env, WRANGLER_SEND_METRICS: "false", WRANGLER_HIDE_BANNER: "true" },
});

let worker = startWorker();
let response;
async function untilReady() {
  for (let attempt = 0; attempt < 120; attempt++) {
    if (worker.exitCode !== null) throw new Error("Wrangler stopped before the Worker was ready");
    response = await fetch(base + mount + "/healthz").catch(() => undefined);
    if (response?.status === 204) break;
    await setTimeout(500);
  }
  assert.equal(response?.status, 204);
}

try {
  await untilReady();
  const publicSetup = await fetch(base + "/configure");
  assert.equal(publicSetup.status, 200);
  const setupHTML = await publicSetup.text();
  assert.ok(setupHTML.includes('name="access-key"'));
  assert.ok(!setupHTML.includes(key));
  assert.equal((await fetch(base + "/manifest.json")).status, 404);
  assert.equal((await fetch(base + mount + "wrong/configure")).status, 404);

  const fields = { country: "ca", type: "series", period: "0", access: "free" };
  response = await fetch(base + "/configure", {
    method: "POST",
    body: new URLSearchParams({ ...fields, "access-key": "incorrect" }),
    redirect: "manual",
  });
  assert.equal(response.status, 401);
  assert.equal(response.headers.get("location"), null);
  response = await fetch(base + "/configure", {
    method: "POST",
    body: new URLSearchParams({ ...fields, "access-key": key }),
    redirect: "manual",
  });
  assert.equal(response.status, 303);
  const configurePath = response.headers.get("location");
  assert.ok(configurePath.startsWith(mount + "/c/p_"));
  const setup = await fetch(base + configurePath);
  assert.ok((await setup.text()).includes(mount + "/static/web/configure.js"));
  assert.equal((await fetch(base + mount + "/static/web/configure.js")).status, 200);

  const manifestPath = configurePath.replace("/configure#install", "/manifest.json");
  const manifest = await fetch(base + manifestPath);
  assert.equal(manifest.headers.get("cache-control"), "private, no-store");
  assert.equal(manifest.headers.get("referrer-policy"), "no-referrer");
  const data = await manifest.json();
  assert.deepEqual(data.types, ["series"]);
  assert.deepEqual(data.catalogs.map((catalog) => catalog.id), ["trendio-ca-series"]);
  response = await fetch(base + configurePath.replace("#install", ""), {
    method: "POST",
    body: new URLSearchParams({
      ...fields, "service-mode": "separate", provider: "netflix", ranking: "popular",
    }),
    redirect: "manual",
  });
  assert.equal(response.status, 303);
  assert.equal(response.headers.get("location"), configurePath);
  const refreshed = await (await fetch(base + manifestPath)).json();
  assert.deepEqual(refreshed.catalogs.map((catalog) => catalog.id), ["trendio-ca-series-netflix-popular"]);

  // TV apps load every catalog at once. Each one must load, even while another request is waiting on JustWatch.
  response = await fetch(base + configurePath.replace("#install", ""), {
    method: "POST",
    body: new URLSearchParams([
      ["country", "ca"], ["type", "movie"], ["type", "series"], ["period", "0"], ["service-mode", "separate"],
      ["provider", "netflix"], ["provider", "prime"], ["ranking", "trending"], ["ranking", "popular"],
    ]),
    redirect: "manual",
  });
  assert.equal(response.status, 303);
  const { catalogs } = await (await fetch(base + manifestPath)).json();
  assert.equal(catalogs.length, 8);
  const loadCatalog = async ({ type, id }) => {
    const url = base + manifestPath.replace("manifest.json", `catalog/${type}/${id}.json`);
    const reply = await fetch(url, { signal: AbortSignal.timeout(10000) }).catch((error) => ({ status: error.name }));
    return { status: reply.status, titles: reply.ok ? (await reply.json()).metas : [] };
  };
  const paged = catalogs.find(({ id }) => id === "trendio-ca-movie-netflix-popular");
  for (const round of ["first load", "from storage"]) {
    const results = await Promise.all([...catalogs, ...catalogs].map(async (catalog) => {
      const { status, titles } = await loadCatalog(catalog);
      return `${catalog.id}: ${status} ${titles[0]?.name}`;
    }));
    const expected = [...catalogs, ...catalogs].map(({ type, id }) => {
      const service = id.includes("netflix") ? "netflix" : "amazonprimevideo";
      return `${id}: 200 ${service} ${type} ${id.endsWith("popular") ? "popular" : "trending"}`;
    });
    assert.deepEqual(results, expected, round);
  }
  const others = upstreamRequests.filter((name) => !name.startsWith("netflix movie popular"));
  assert.deepEqual(others.sort(), [...new Set(others)], "each chart should be fetched once");
  console.log("Verified that 16 simultaneous catalog requests all load.");

  // The alarm finishes the chart that has more pages.
  for (let attempt = 0; attempt < 40 && (await loadCatalog(paged)).titles.length < 2; attempt++) await setTimeout(500);
  assert.equal((await loadCatalog(paged)).titles.length, 2, "the alarm should load the second page");
  console.log("Verified that the alarm refreshes charts in the background.");

  // Stored charts survive a restart, and need nothing from JustWatch.
  worker.kill("SIGTERM");
  await once(worker, "exit");
  upstream.close();
  upstream.closeAllConnections();
  const requestsBefore = upstreamRequests.length;
  worker = startWorker();
  await untilReady();
  for (const catalog of catalogs) {
    const { status, titles } = await loadCatalog(catalog);
    assert.equal(`${status} ${titles.length}`, catalog === paged ? "200 2" : "200 1", catalog.id);
  }
  assert.equal(upstreamRequests.length, requestsBefore);
  console.log("Verified that stored charts are served after a restart without JustWatch.");
  console.log("Verified that a private Worker profile keeps its manifest URL when its catalogs change.");
} finally {
  worker.kill("SIGTERM");
  upstream.close();
  if (worker.exitCode === null) await once(worker, "exit");
  await rm(storage, { recursive: true, force: true });
}
