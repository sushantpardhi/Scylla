importScripts('/wasm_exec.js');

const go = new Go();
let initialized = false;
let initPromise = null;

async function fetchOptionalBytes(url) {
  try {
    const res = await fetch(url);
    if (!res.ok) return null;
    return new Uint8Array(await res.arrayBuffer());
  } catch {
    return null;
  }
}

async function fetchLatestNNUEBytes() {
  try {
    const manifestRes = await fetch('/nnue-manifest.json', { cache: 'no-store' });
    if (!manifestRes.ok) return null;
    const manifest = await manifestRes.json();
    if (!manifest || !manifest.file) return null;
    return await fetchOptionalBytes('/' + manifest.file);
  } catch {
    return null;
  }
}

async function fetchLatestWasmURL() {
  try {
    const manifestRes = await fetch('/wasm-manifest.json', { cache: 'no-store' });
    if (!manifestRes.ok) return '/scylla.wasm';
    const manifest = await manifestRes.json();
    if (!manifest || !manifest.file) return '/scylla.wasm';
    return '/' + manifest.file;
  } catch {
    return '/scylla.wasm';
  }
}

async function ensureInit() {
  if (initialized) return;
  if (initPromise) return initPromise;

  initPromise = (async () => {
    const wasmURL = await fetchLatestWasmURL();
    const [wasmResult, nnueBytes, bookBytes] = await Promise.all([
      WebAssembly.instantiateStreaming(fetch(wasmURL), go.importObject),
      fetchLatestNNUEBytes(),
      fetchOptionalBytes('/gm2001.bin'),
    ]);

    go.run(wasmResult.instance);

    scyllaSetCallback((id, ok, jsonStr) => {
      self.postMessage({ id, ok, jsonStr });
    });

    scyllaLoadAssets(nnueBytes, bookBytes);
    initialized = true;
  })();

  return initPromise;
}

self.onmessage = async (e) => {
  const { id, type, action, body } = e.data;
  if (type === 'stop') {
    if (initialized && typeof scyllaStop === 'function') {
      scyllaStop();
    }
    return;
  }

  try {
    await ensureInit();
    scyllaRequest(id, action, body);
  } catch (err) {
    self.postMessage({
      id,
      ok: false,
      jsonStr: JSON.stringify({ error: err instanceof Error ? err.message : String(err) }),
    });
  }
};
