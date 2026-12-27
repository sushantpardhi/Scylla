export type PresetKey = 'casual' | 'club' | 'strong' | 'max';

export interface TierRecord {
  wins: number;
  draws: number;
  losses: number;
}

export type StatsMap = Record<PresetKey, TierRecord>;

const STATS_KEY = 'scylla-stats-v1';

const EMPTY_STATS: StatsMap = {
  casual: { wins: 0, draws: 0, losses: 0 },
  club: { wins: 0, draws: 0, losses: 0 },
  strong: { wins: 0, draws: 0, losses: 0 },
  max: { wins: 0, draws: 0, losses: 0 },
};

export function loadStats(): StatsMap {
  try {
    const raw = window.localStorage.getItem(STATS_KEY);
    if (!raw) return structuredClone(EMPTY_STATS);
    const parsed = JSON.parse(raw) as Partial<StatsMap>;
    const out = structuredClone(EMPTY_STATS);
    for (const k of ['casual', 'club', 'strong', 'max'] as PresetKey[]) {
      const r = parsed[k];
      if (r && typeof r.wins === 'number' && typeof r.draws === 'number' && typeof r.losses === 'number') {
        out[k] = { wins: r.wins, draws: r.draws, losses: r.losses };
      }
    }
    return out;
  } catch {
    return structuredClone(EMPTY_STATS);
  }
}

export function saveStats(stats: StatsMap): void {
  try {
    window.localStorage.setItem(STATS_KEY, JSON.stringify(stats));
  } catch {
    // storage quota or privacy mode
  }
}

export interface SharedGamePayload {
  f?: string; // custom start FEN (omitted if startpos)
  m: string[]; // UCI moves
  p?: 'w' | 'b'; // player color
}

function toBase64Url(str: string): string {
  const bytes = new TextEncoder().encode(str);
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromBase64Url(b64: string): string {
  const padded = b64.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(b64.length / 4) * 4, '=');
  const bin = atob(padded);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new TextDecoder().decode(bytes);
}

export function buildShareURL(payload: SharedGamePayload): string {
  const encoded = toBase64Url(JSON.stringify(payload));
  return `${window.location.origin}${window.location.pathname}#g=${encoded}`;
}

export function readSharedGameFromHash(): SharedGamePayload | null {
  try {
    const hash = window.location.hash;
    if (!hash.startsWith('#g=')) return null;
    const raw = fromBase64Url(hash.slice(3));
    const parsed = JSON.parse(raw) as Partial<SharedGamePayload>;
    if (!Array.isArray(parsed.m) || !parsed.m.every((x) => typeof x === 'string')) return null;
    return {
      f: typeof parsed.f === 'string' && parsed.f ? parsed.f : undefined,
      m: parsed.m,
      p: parsed.p === 'b' ? 'b' : 'w',
    };
  } catch {
    return null;
  }
}

export interface SavedGameState {
  baseFen: string;
  moves: string[]; // UCI moves
  playerColor: 'white' | 'black';
  orientation: 'white' | 'black';
  preset: PresetKey;
  timeControl: 'untimed' | '1+0' | '3+2' | '10+0' | 'custom';
  clockWhiteMs: number;
  clockBlackMs: number;
  evalHistory: ({ cp: number | null; mate: number | null } | null)[];
  lastEval: { cp: number | null; mate: number | null } | null;
  resignedBy: 'white' | 'black' | null;
  flaggedBy: 'white' | 'black' | null;
  recorded: boolean;
  savedAt: number;
}

const ACTIVE_GAME_KEY = 'scylla-active-game-v1';

export function saveActiveGame(state: SavedGameState): void {
  try {
    window.localStorage.setItem(ACTIVE_GAME_KEY, JSON.stringify(state));
  } catch {
    // ignore storage quota errors
  }
}

export function loadActiveGame(): SavedGameState | null {
  try {
    const raw = window.localStorage.getItem(ACTIVE_GAME_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<SavedGameState>;
    if (!Array.isArray(parsed.moves) || !parsed.moves.every((m) => typeof m === 'string')) {
      return null;
    }
    if (typeof parsed.baseFen !== 'string' || !parsed.baseFen) return null;
    return {
      baseFen: parsed.baseFen,
      moves: parsed.moves,
      playerColor: parsed.playerColor === 'black' ? 'black' : 'white',
      orientation: parsed.orientation === 'black' ? 'black' : 'white',
      preset:
        parsed.preset === 'casual' ||
        parsed.preset === 'club' ||
        parsed.preset === 'strong' ||
        parsed.preset === 'max'
          ? parsed.preset
          : 'strong',
      timeControl:
        parsed.timeControl === '1+0' ||
        parsed.timeControl === '3+2' ||
        parsed.timeControl === '10+0' ||
        parsed.timeControl === 'custom'
          ? parsed.timeControl
          : 'untimed',
      clockWhiteMs: typeof parsed.clockWhiteMs === 'number' ? parsed.clockWhiteMs : 0,
      clockBlackMs: typeof parsed.clockBlackMs === 'number' ? parsed.clockBlackMs : 0,
      evalHistory: Array.isArray(parsed.evalHistory) ? parsed.evalHistory : [null],
      lastEval: parsed.lastEval ?? null,
      resignedBy: parsed.resignedBy === 'white' || parsed.resignedBy === 'black' ? parsed.resignedBy : null,
      flaggedBy: parsed.flaggedBy === 'white' || parsed.flaggedBy === 'black' ? parsed.flaggedBy : null,
      recorded: Boolean(parsed.recorded),
      savedAt: typeof parsed.savedAt === 'number' ? parsed.savedAt : Date.now(),
    };
  } catch {
    return null;
  }
}

export function clearActiveGame(): void {
  try {
    window.localStorage.removeItem(ACTIVE_GAME_KEY);
  } catch {
    // ignore storage errors
  }
}
