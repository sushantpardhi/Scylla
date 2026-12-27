export interface PresetConfig {
  depth?: number;
  movetime_ms?: number;
  use_book?: boolean;
  use_nnue?: boolean;
}

export interface EngineInfo {
  name: string;
  nnue_enabled: boolean;
  book_loaded: boolean;
  book_entries: number;
  books: string[];
  max_movetime_ms: number;
  max_depth: number;
  presets: Record<string, PresetConfig>;
}

export interface MoveRequest {
  fen?: string;
  moves: string[];
  movetime_ms?: number;
  depth?: number;
  use_book?: boolean;
  use_nnue?: boolean;
  book_best_move?: boolean;
}

export interface MoveResponse {
  bestmove: string | null;
  source: 'book' | 'search' | 'none';
  weight?: number;
  score_cp: number | null;
  mate_in: number | null;
  depth: number;
  nodes: number;
  time_ms: number;
  pv: string[];
  game_over: boolean;
}

const API_BASE = (import.meta.env.VITE_API_BASE as string | undefined)?.replace(/\/$/, '') ?? '';
const USE_WASM = !API_BASE && import.meta.env.VITE_USE_HTTP !== 'true';

let wasmWorker: Worker | null = null;
let reqSeq = 0;
const pending = new Map<string, { resolve: (val: unknown) => void; reject: (err: Error) => void }>();

function getWasmWorker(): Worker {
  if (!wasmWorker) {
    wasmWorker = new Worker('/scylla-worker.js');
    wasmWorker.onmessage = (e: MessageEvent<{ id: string; ok: boolean; jsonStr: string }>) => {
      const { id, ok, jsonStr } = e.data;
      const entry = pending.get(id);
      if (!entry) return;
      pending.delete(id);
      try {
        const parsed = JSON.parse(jsonStr);
        if (ok) {
          entry.resolve(parsed);
        } else {
          entry.reject(new Error((parsed as { error?: string }).error ?? 'WASM request failed'));
        }
      } catch {
        entry.reject(new Error('Invalid response from WASM engine'));
      }
    };
  }
  return wasmWorker;
}

function callWasm<T>(action: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  if (signal?.aborted) {
    return Promise.reject(new DOMException('Aborted', 'AbortError'));
  }
  const worker = getWasmWorker();
  const id = String(++reqSeq);

  return new Promise<T>((resolve, reject) => {
    const onAbort = () => {
      if (pending.has(id)) {
        pending.delete(id);
        worker.postMessage({ type: 'stop' });
        reject(new DOMException('Aborted', 'AbortError'));
      }
    };
    signal?.addEventListener('abort', onAbort, { once: true });

    pending.set(id, {
      resolve: (val) => {
        signal?.removeEventListener('abort', onAbort);
        resolve(val as T);
      },
      reject: (err) => {
        signal?.removeEventListener('abort', onAbort);
        reject(err);
      },
    });

    worker.postMessage({
      id,
      type: 'request',
      action,
      body: body !== undefined ? JSON.stringify(body) : '{}',
    });
  });
}

async function parseError(res: Response): Promise<string> {
  try {
    const data = (await res.json()) as { error?: string };
    if (data.error) return data.error;
  } catch {
    // ignore non-JSON body
  }
  return `Request failed (${res.status})`;
}

export async function fetchEngineInfo(signal?: AbortSignal): Promise<EngineInfo> {
  if (USE_WASM) return callWasm<EngineInfo>('info', undefined, signal);
  const res = await fetch(`${API_BASE}/api/info`, { signal });
  if (!res.ok) {
    throw new Error(await parseError(res));
  }
  return (await res.json()) as EngineInfo;
}

export interface AnalyzeRequest {
  fen?: string;
  moves: string[];
  multipv?: number;
  movetime_ms?: number;
  depth?: number;
  use_nnue?: boolean;
}

export interface AnalyzeLine {
  bestmove: string;
  score_cp: number | null;
  mate_in: number | null;
  depth: number;
  nodes: number;
  pv: string[];
}

export interface AnalyzeResponse {
  lines: AnalyzeLine[];
  time_ms: number;
  game_over: boolean;
}

export async function requestAnalysis(
  body: AnalyzeRequest,
  signal?: AbortSignal,
): Promise<AnalyzeResponse> {
  if (USE_WASM) return callWasm<AnalyzeResponse>('analyze', body, signal);
  const res = await fetch(`${API_BASE}/api/analyze`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    throw new Error(await parseError(res));
  }
  return (await res.json()) as AnalyzeResponse;
}

export interface BookMoveItem {
  move: string;
  weight: number;
  pct: number;
}

export interface BookResponse {
  moves: BookMoveItem[];
  book?: string;
}

export async function requestBookMoves(
  body: { fen?: string; moves: string[] },
  signal?: AbortSignal,
): Promise<BookResponse> {
  if (USE_WASM) return callWasm<BookResponse>('book', body, signal);
  const res = await fetch(`${API_BASE}/api/book`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    throw new Error(await parseError(res));
  }
  return (await res.json()) as BookResponse;
}

export async function requestEngineMove(
  body: MoveRequest,
  signal?: AbortSignal,
): Promise<MoveResponse> {
  if (USE_WASM) return callWasm<MoveResponse>('move', body, signal);
  const res = await fetch(`${API_BASE}/api/move`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    throw new Error(await parseError(res));
  }
  return (await res.json()) as MoveResponse;
}
