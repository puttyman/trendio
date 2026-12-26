import "./.build/wasm_exec.js";
import trendioWasm from "./.build/trendio.wasm";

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

export default {
  async fetch(request, env) {
    const body = await readForm(request);
    if (body === null) return new Response("Configuration form is too large.", { status: 413 });

    const requestHeaders = Object.fromEntries([...request.headers].map(([name, value]) => [name, [value]]));
    return await new Promise((resolve) => {
      startGo()(
        request.method, request.url, JSON.stringify(requestHeaders), body, env.TRENDIO_ACCESS_KEY ?? null,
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
  },
};
