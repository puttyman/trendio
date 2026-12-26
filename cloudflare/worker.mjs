import { DurableObject } from "cloudflare:workers";
import "./.build/wasm_exec.js";
import trendioWasm from "./.build/trendio.wasm";

const maxFormBytes = 8192;

export class TrendioProfile extends DurableObject {
  async load() {
    return (await this.ctx.storage.get("settings")) ?? null;
  }

  async save(settings) {
    await this.ctx.storage.put("settings", settings);
  }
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

// Every request runs in this one object. Go shares its cache and its JustWatch connections between requests,
// and a plain Worker cancels a request that waits on network activity started by another.
export class TrendioApp extends DurableObject {
  startGo() {
    if (!this.handle) {
      const go = new globalThis.Go();
      const upstream = this.env.TRENDIO_JUSTWATCH_URL;
      go.env = upstream ? { TRENDIO_JUSTWATCH_URL: upstream } : {};
      const module = new WebAssembly.Instance(trendioWasm, go.importObject);
      const stopped = go.run(module);
      // Keep the handler on this object, so a replacement object never reuses an old runtime.
      const handle = globalThis.trendioHandle;
      delete globalThis.trendioHandle;
      this.handle = handle;
      stopped.catch((error) => console.error("Trendio runtime stopped", error)).finally(() => {
        if (this.handle === handle) this.handle = undefined;
      });
    }
    return this.handle;
  }

  async fetch(request) {
    const body = await readForm(request);
    if (body === null) return new Response("Configuration form is too large.", { status: 413 });

    const requestHeaders = Object.fromEntries([...request.headers].map(([name, value]) => [name, [value]]));
    const profileStorage = (id, settings) => {
      const profile = this.env.TRENDIO_PROFILES.getByName(id);
      return settings === null ? profile.load() : profile.save(settings);
    };
    return await new Promise((resolve) => {
      this.startGo()(
        request.method, request.url, JSON.stringify(requestHeaders), body, this.env.TRENDIO_ACCESS_KEY ?? null, profileStorage,
        (status, headerJSON, text) => {
          const headers = new Headers();
          for (const [name, values] of Object.entries(JSON.parse(headerJSON))) {
            for (const value of values) headers.append(name, value);
          }
          const noBody = request.method === "HEAD" || status === 204 || status === 205 || status === 304;
          resolve(new Response(noBody ? null : text, { status, headers }));
        },
      );
    });
  }
}

export default {
  fetch(request, env) {
    return env.TRENDIO_APP.getByName("main").fetch(request);
  },
};
