import "./.build/wasm_exec.js";
import trendioWasm from "./.build/trendio.wasm";

const keyPattern = /^[A-Za-z0-9_-]{32,128}$/;
const encoder = new TextEncoder();
const maxFormBytes = 8192;

function startGo() {
  if (typeof globalThis.trendioHandle !== "function") {
    const go = new globalThis.Go();
    const module = new WebAssembly.Instance(trendioWasm, go.importObject);
    go.run(module).catch((error) => {
      delete globalThis.trendioHandle;
      console.error("Trendio runtime stopped", error);
    });
  }
  return globalThis.trendioHandle;
}

async function readForm(request) {
  if (request.method !== "POST" || request.body === null) return "";
  const reader = request.body.getReader();
  const decoder = new TextDecoder();
  let bytes = 0;
  let text = "";
  while (true) {
    const { value, done } = await reader.read();
    if (done) return text + decoder.decode();
    bytes += value.byteLength;
    if (bytes > maxFormBytes) {
      await reader.cancel();
      return null;
    }
    text += decoder.decode(value, { stream: true });
  }
}

function accessPath(url, key) {
  const [, route, supplied] = url.pathname.split("/", 3);
  if (route !== "access" || supplied?.length !== key.length || !keyPattern.test(supplied)) return null;
  if (!crypto.subtle.timingSafeEqual(encoder.encode(supplied), encoder.encode(key))) return null;
  const prefix = "/access/" + supplied;
  url.pathname = url.pathname.slice(prefix.length) || "/";
  return prefix;
}

function addonResponse(status, body = "") {
  return new Response(body, {
    status,
    headers: {
      "Access-Control-Allow-Origin": "*",
      "Cache-Control": "no-store",
      "Referrer-Policy": "no-referrer",
    },
  });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    let mount = "";
    if (env.TRENDIO_ACCESS_KEY !== undefined) {
      if (!keyPattern.test(env.TRENDIO_ACCESS_KEY)) {
        return addonResponse(503, "Trendio access key is not configured correctly.");
      }
      mount = accessPath(url, env.TRENDIO_ACCESS_KEY);
      if (mount === null) return addonResponse(404, "Not found");
    }

    const body = await readForm(request);
    if (body === null) return addonResponse(413, "Configuration form is too large.");

    const requestHeaders = Object.fromEntries([...request.headers].map(([name, value]) => [name, [value]]));
    return await new Promise((resolve) => {
      startGo()(request.method, url.href, JSON.stringify(requestHeaders), body, mount, (status, headerJSON, text) => {
        const headers = new Headers();
        for (const [name, values] of Object.entries(JSON.parse(headerJSON))) {
          for (const value of values) headers.append(name, value);
        }
        if (mount) {
          headers.set("Cache-Control", "private, no-store");
          headers.set("Referrer-Policy", "no-referrer");
        }
        const noBody = request.method === "HEAD" || status === 204 || status === 205 || status === 304;
        resolve(new Response(noBody ? null : text, { status, headers }));
      });
    });
  },
};
