import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { setTimeout } from "node:timers/promises";

const key = "trendio_ci_example_key_for_local_tests_2026";
const mount = "/access/" + key;
const port = process.env.TRENDIO_SMOKE_PORT || "18787";
const base = "http://127.0.0.1:" + port;

// A slow JustWatch stand-in, so that requests for different charts overlap.
let upstreamRequests = 0;
const upstream = createServer(async (request, response) => {
  upstreamRequests++;
  let body = "";
  for await (const chunk of request) body += chunk;
  const { query, variables } = JSON.parse(body);
  const { filter } = variables;
  const popular = query.includes("popularTitles");
  const service = filter.packages.includes("nfx") ? "netflix" : "amazonprimevideo";
  const series = (filter.objectType ?? filter.objectTypes[0]) === "SHOW";
  await setTimeout(150);
  const edge = {
    streamingChartInfo: { rank: 1 },
    node: {
      id: series ? "ts1" : "tm1",
      content: {
        title: [service, series ? "series" : "movie", popular ? "popular" : "trending"].join(" "),
        externalIds: { imdbId: "tt0000001" },
      },
      offers: [{ monetizationType: "FLATRATE", package: { technicalName: service } }],
    },
  };
  response.setHeader("Content-Type", "application/json");
  response.end(JSON.stringify({
    data: { [popular ? "popularTitles" : "streamingCharts"]: { pageInfo: { hasNextPage: false }, edges: [edge] } },
  }));
}).listen(0, "127.0.0.1");
await once(upstream, "listening");

const worker = spawn("wrangler", [
  "dev", "--local", "--port", port, "--inspector-port", "0",
  "--var", "TRENDIO_ACCESS_KEY:" + key,
  "--var", "TRENDIO_JUSTWATCH_URL:http://127.0.0.1:" + upstream.address().port + "/graphql",
], {
  stdio: "inherit",
  env: { ...process.env, WRANGLER_SEND_METRICS: "false", WRANGLER_HIDE_BANNER: "true" },
});

try {
  let response;
  for (let attempt = 0; attempt < 120; attempt++) {
    if (worker.exitCode !== null) throw new Error("Wrangler stopped before the Worker was ready");
    response = await fetch(base + mount + "/healthz").catch(() => undefined);
    if (response?.status === 204) break;
    await setTimeout(500);
  }
  assert.equal(response?.status, 204);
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
  for (const round of ["first load", "from cache"]) {
    const results = await Promise.all([...catalogs, ...catalogs].map(async ({ type, id }) => {
      const url = base + manifestPath.replace("manifest.json", `catalog/${type}/${id}.json`);
      const reply = await fetch(url, { signal: AbortSignal.timeout(10000) }).catch((error) => ({ status: error.name }));
      const names = reply.ok ? (await reply.json()).metas.map((title) => title.name) : [];
      return `${id}: ${reply.status} ${names}`;
    }));
    const expected = [...catalogs, ...catalogs].map(({ type, id }) => {
      const service = id.includes("netflix") ? "netflix" : "amazonprimevideo";
      return `${id}: 200 ${service} ${type} ${id.endsWith("popular") ? "popular" : "trending"}`;
    });
    assert.deepEqual(results, expected, round);
  }
  assert.equal(upstreamRequests, 8, "each chart should be fetched once");
  console.log("Verified that 16 simultaneous catalog requests all load.");
  console.log("Verified that a private Worker profile keeps its manifest URL when its catalogs change.");
} finally {
  worker.kill("SIGTERM");
  upstream.close();
}
