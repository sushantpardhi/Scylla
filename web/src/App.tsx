import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Chess, type PieceSymbol, type Square } from 'chess.js';
import type { Key } from 'chessground/types';
import {
  fetchEngineInfo,
  requestAnalysis,
  requestBookMoves,
  requestEngineMove,
  type EngineInfo,
  type MoveResponse,
} from './api';
import { Board, type BoardHandle, type BoardTheme, type PieceTheme } from './components/Board';
import { EvalGraph } from './components/EvalGraph';
import {
  PIECE_GLYPHS_OUTLINE,
  PIECE_GLYPHS_SOLID,
  buildGamePGN,
  classifyPlyQuality,
  computeCaptured,
  computeDests,
  computeSideAccuracy,
  evalToWhitePercent,
  formatEval,
  formatNodes,
  formatPVAsSAN,
  getGameOverInfo,
  type EvalState,
} from './chessUtils';
import { detectOpening } from './openings';
import { playSound } from './sound';
import {
  buildShareURL,
  clearActiveGame,
  loadActiveGame,
  loadStats,
  readSharedGameFromHash,
  saveActiveGame,
  saveStats,
  type PresetKey,
  type StatsMap,
} from './stats';

type SidePref = 'white' | 'random' | 'black';
type ThemeMode = 'dark' | 'light';
type TimeControlKey = 'untimed' | '1+0' | '3+2' | '10+0' | 'custom';
type AppMode = 'play' | 'analyze';

interface BookMoveView {
  uci: string;
  san: string;
  pct: number;
  arrow: [Key, Key] | null;
}

interface AnalysisLineView {
  bestmove: string;
  evalState: EvalState | null;
  depth: number;
  nodes: number;
  bestMoveSan: string;
  bestArrow: [Key, Key] | null;
  pvSan: string;
}

interface AnalysisInfo {
  lines: AnalysisLineView[];
  timeMs: number;
}

interface TimeControlDef {
  key: TimeControlKey;
  label: string;
  baseMs: number;
  incMs: number;
}

const TIME_CONTROLS: TimeControlDef[] = [
  { key: 'untimed', label: '∞', baseMs: 0, incMs: 0 },
  { key: '1+0', label: '1+0', baseMs: 60_000, incMs: 0 },
  { key: '3+2', label: '3+2', baseMs: 180_000, incMs: 2_000 },
  { key: '10+0', label: '10+0', baseMs: 600_000, incMs: 0 },
  { key: 'custom', label: 'Custom', baseMs: 300_000, incMs: 3_000 },
];

function getTimeControlDef(key: TimeControlKey, customMin: number, customInc: number): TimeControlDef {
  if (key === 'custom') {
    const mins = Math.max(1, Math.min(180, customMin));
    const inc = Math.max(0, Math.min(60, customInc));
    return {
      key: 'custom',
      label: `${mins}+${inc}`,
      baseMs: mins * 60_000,
      incMs: inc * 1_000,
    };
  }
  return TIME_CONTROLS.find((t) => t.key === key) ?? TIME_CONTROLS[0];
}

const PIECE_THEMES: { key: PieceTheme; label: string }[] = [
  { key: 'classic', label: 'Classic' },
  { key: 'ivory', label: 'Ivory' },
  { key: 'contrast', label: 'Contrast' },
];

const BOARD_THEMES: { key: BoardTheme; label: string }[] = [
  { key: 'brown', label: 'Wood' },
  { key: 'green', label: 'Green' },
  { key: 'blue', label: 'Blue' },
  { key: 'slate', label: 'Slate' },
];

interface PendingPromotion {
  from: Square;
  to: Square;
}

interface MoveSnapshot {
  fen: string;
  san: string;
  uci: string;
  lastMove: [Key, Key];
  inCheck: boolean;
}

interface LastEngineMeta {
  source: 'book' | 'search' | 'none';
  depth: number;
  nodes: number;
  timeMs: number;
  pvSan: string;
}

const START_FEN = 'rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1';

const PRESET_ORDER: {
  key: PresetKey;
  label: string;
  fallbackDepth?: number;
  fallbackMs?: number;
  useBook: boolean;
  useNNUE: boolean;
}[] = [
  { key: 'casual', label: 'Casual', fallbackDepth: 3, useBook: false, useNNUE: false },
  { key: 'club', label: 'Club', fallbackDepth: 6, useBook: true, useNNUE: false },
  { key: 'strong', label: 'Strong', fallbackMs: 500, useBook: true, useNNUE: true },
  { key: 'max', label: 'Max', fallbackMs: 2000, useBook: true, useNNUE: true },
];

const PROMO_OPTIONS: { piece: 'q' | 'r' | 'b' | 'n'; label: string; whiteGlyph: string; blackGlyph: string }[] = [
  { piece: 'q', label: 'Queen', whiteGlyph: '♕', blackGlyph: '♛' },
  { piece: 'r', label: 'Rook', whiteGlyph: '♖', blackGlyph: '♜' },
  { piece: 'b', label: 'Bishop', whiteGlyph: '♗', blackGlyph: '♝' },
  { piece: 'n', label: 'Knight', whiteGlyph: '♘', blackGlyph: '♞' },
];

function resolveSide(pref: SidePref): 'white' | 'black' {
  if (pref === 'random') return Math.random() < 0.5 ? 'white' : 'black';
  return pref;
}

function readStored<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  const val = window.localStorage.getItem(key);
  if (val && (allowed as readonly string[]).includes(val)) return val as T;
  return fallback;
}

function readStoredBool(key: string, fallback: boolean): boolean {
  const saved = window.localStorage.getItem(key);
  return saved === null ? fallback : saved === 'true';
}

function buildSnapshots(chess: Chess, baseFen: string): MoveSnapshot[] {
  const history = chess.history({ verbose: true });
  const tmp = new Chess(baseFen);
  const snaps: MoveSnapshot[] = [];
  for (const m of history) {
    tmp.move(m);
    snaps.push({
      fen: tmp.fen(),
      san: m.san,
      uci: `${m.from}${m.to}${m.promotion ?? ''}`,
      lastMove: [m.from as Key, m.to as Key],
      inCheck: tmp.inCheck(),
    });
  }
  return snaps;
}

function formatClock(ms: number): string {
  const clamped = Math.max(0, ms);
  const totalSec = Math.ceil(clamped / 1000);
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  if (clamped < 10_000) {
    const tenths = Math.floor((clamped % 1000) / 100);
    return `${min}:${String(sec).padStart(2, '0')}.${tenths}`;
  }
  return `${min}:${String(sec).padStart(2, '0')}`;
}

function evalToScalar(ev: EvalState | null): number | null {
  if (!ev) return null;
  if (ev.mate !== null) return ev.mate > 0 ? 1500 : -1500;
  return ev.cp;
}

function findBiggestSwingPly(evalHistory: (EvalState | null)[]): number | null {
  let bestPly: number | null = null;
  let bestDiff = 0;
  let prevVal: number | null = 0;
  for (let i = 1; i < evalHistory.length; i++) {
    const curr = evalToScalar(evalHistory[i]);
    if (curr === null) continue;
    if (prevVal !== null) {
      const diff = Math.abs(curr - prevVal);
      if (diff > bestDiff && diff >= 80) {
        bestDiff = diff;
        bestPly = i;
      }
    }
    prevVal = curr;
  }
  return bestPly;
}

function soundForMove(
  chess: Chess,
  san: string,
  captured: boolean,
  flags: string,
): 'move' | 'capture' | 'castle' | 'check' | 'gameOver' {
  if (chess.isGameOver()) return 'gameOver';
  if (chess.inCheck()) return 'check';
  if (flags.includes('k') || flags.includes('q') || san.startsWith('O-O')) return 'castle';
  if (captured) return 'capture';
  return 'move';
}

export function App() {
  const chessRef = useRef(new Chess());
  const boardRef = useRef<BoardHandle | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const hintAbortRef = useRef<AbortController | null>(null);
  const analyzeAbortRef = useRef<AbortController | null>(null);
  const reviewAbortRef = useRef<AbortController | null>(null);
  const promoDialogRef = useRef<HTMLDialogElement | null>(null);
  const importDialogRef = useRef<HTMLDialogElement | null>(null);
  const activeMoveRef = useRef<HTMLButtonElement | null>(null);
  const premoveRef = useRef<{ from: Square; to: Square } | null>(null);
  const recordedGameRef = useRef<boolean>(false);
  const restoredPendingEngineRef = useRef<{
    moves: string[];
    engineColor: 'white' | 'black';
    fenBeforeMove: string;
    startFen: string;
  } | null>(null);
  const lowTimePlayedRef = useRef<boolean>(false);
  const resignTimerRef = useRef<number | null>(null);
  const lastTickRef = useRef<number>(Date.now());

  const [baseFen, setBaseFen] = useState<string>(START_FEN);
  const [snapshots, setSnapshots] = useState<MoveSnapshot[]>([]);
  const [viewPly, setViewPly] = useState<number>(0);
  const [evalHistory, setEvalHistory] = useState<(EvalState | null)[]>([null]);
  const [gameStarted, setGameStarted] = useState<boolean>(false);
  const [mode, setMode] = useState<AppMode>('play');
  const [analyzeEngineOn, setAnalyzeEngineOn] = useState<boolean>(true);
  const [analyzeLoading, setAnalyzeLoading] = useState<boolean>(false);
  const [analysisInfo, setAnalysisInfo] = useState<AnalysisInfo | null>(null);
  const [multiPV, setMultiPV] = useState<number>(() => {
    const saved = Number(window.localStorage.getItem('scylla-multipv'));
    return saved >= 1 && saved <= 5 ? saved : 3;
  });
  const [analysisDepth, setAnalysisDepth] = useState<number>(() => {
    const saved = Number(window.localStorage.getItem('scylla-analyze-depth'));
    return saved >= 1 && saved <= 20 ? saved : 12;
  });
  const [analysisTimeMs, setAnalysisTimeMs] = useState<number>(() => {
    const saved = Number(window.localStorage.getItem('scylla-analyze-time'));
    return saved >= 200 && saved <= 10000 ? saved : 1200;
  });
  const [analysisUseNNUE, setAnalysisUseNNUE] = useState<boolean>(() =>
    readStoredBool('scylla-analyze-nnue', true),
  );
  const [bookMoves, setBookMoves] = useState<BookMoveView[]>([]);
  const [bookName, setBookName] = useState<string | null>(null);
  const [reviewProgress, setReviewProgress] = useState<{ done: number; total: number } | null>(null);
  const [hoveredArrow, setHoveredArrow] = useState<[Key, Key] | null>(null);

  const [sidePref, setSidePref] = useState<SidePref>(() =>
    readStored('scylla-side', ['white', 'random', 'black'] as const, 'white'),
  );
  const [playerColor, setPlayerColor] = useState<'white' | 'black'>('white');
  const [orientation, setOrientation] = useState<'white' | 'black'>('white');
  const [preset, setPreset] = useState<PresetKey>(() =>
    readStored('scylla-preset', ['casual', 'club', 'strong', 'max'] as const, 'strong'),
  );
  const [timeControl, setTimeControl] = useState<TimeControlKey>(() =>
    readStored('scylla-tc', ['untimed', '1+0', '3+2', '10+0', 'custom'] as const, 'untimed'),
  );
  const [customMin, setCustomMin] = useState<number>(() => {
    const n = Number(window.localStorage.getItem('scylla-custom-min'));
    return n >= 1 && n <= 180 ? n : 5;
  });
  const [customInc, setCustomInc] = useState<number>(() => {
    const n = Number(window.localStorage.getItem('scylla-custom-inc'));
    return !Number.isNaN(n) && n >= 0 && n <= 60 ? n : 3;
  });
  const [boardTheme, setBoardTheme] = useState<BoardTheme>(() =>
    readStored('scylla-board-theme', ['brown', 'green', 'blue', 'slate'] as const, 'brown'),
  );
  const [pieceTheme, setPieceTheme] = useState<PieceTheme>(() =>
    readStored('scylla-piece-theme', ['classic', 'ivory', 'contrast'] as const, 'classic'),
  );
  const [showCoords, setShowCoords] = useState<boolean>(() => readStoredBool('scylla-coords', true));
  const [soundEnabled, setSoundEnabled] = useState<boolean>(() => readStoredBool('scylla-sound', true));
  const [autoQueen, setAutoQueen] = useState<boolean>(() => readStoredBool('scylla-auto-queen', false));
  const [showEval, setShowEval] = useState<boolean>(() => readStoredBool('scylla-show-eval', true));
  const [zenMode, setZenMode] = useState<boolean>(false);
  const [theme, setTheme] = useState<ThemeMode>(() => {
    const saved = window.localStorage.getItem('scylla-theme');
    if (saved === 'light' || saved === 'dark') return saved;
    return window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  });

  const [stats, setStats] = useState<StatsMap>(() => loadStats());
  const [clockWhiteMs, setClockWhiteMs] = useState<number>(() => {
    const tcKey = readStored('scylla-tc', ['untimed', '1+0', '3+2', '10+0', 'custom'] as const, 'untimed');
    const mins = Number(window.localStorage.getItem('scylla-custom-min'));
    const inc = Number(window.localStorage.getItem('scylla-custom-inc'));
    return getTimeControlDef(
      tcKey,
      mins >= 1 && mins <= 180 ? mins : 5,
      !Number.isNaN(inc) && inc >= 0 && inc <= 60 ? inc : 3,
    ).baseMs;
  });
  const [clockBlackMs, setClockBlackMs] = useState<number>(() => {
    const tcKey = readStored('scylla-tc', ['untimed', '1+0', '3+2', '10+0', 'custom'] as const, 'untimed');
    const mins = Number(window.localStorage.getItem('scylla-custom-min'));
    const inc = Number(window.localStorage.getItem('scylla-custom-inc'));
    return getTimeControlDef(
      tcKey,
      mins >= 1 && mins <= 180 ? mins : 5,
      !Number.isNaN(inc) && inc >= 0 && inc <= 60 ? inc : 3,
    ).baseMs;
  });
  const [flaggedBy, setFlaggedBy] = useState<'white' | 'black' | null>(null);

  const [engineInfo, setEngineInfo] = useState<EngineInfo | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  const [thinking, setThinking] = useState(false);
  const [confirmResign, setConfirmResign] = useState(false);
  const [hintLoading, setHintLoading] = useState(false);
  const [hintArrow, setHintArrow] = useState<[Key, Key] | null>(null);
  const [hintText, setHintText] = useState<string | null>(null);
  const [resignedBy, setResignedBy] = useState<'white' | 'black' | null>(null);
  const [evalState, setEvalState] = useState<EvalState | null>(null);
  const [lastMeta, setLastMeta] = useState<LastEngineMeta | null>(null);
  const [copyFeedback, setCopyFeedback] = useState<'pgn' | 'fen' | 'share' | null>(null);
  const [pendingPromo, setPendingPromo] = useState<PendingPromotion | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [importText, setImportText] = useState('');
  const [importError, setImportError] = useState<string | null>(null);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    window.localStorage.setItem('scylla-theme', theme);
  }, [theme]);

  useEffect(() => { window.localStorage.setItem('scylla-side', sidePref); }, [sidePref]);
  useEffect(() => { window.localStorage.setItem('scylla-preset', preset); }, [preset]);
  useEffect(() => { window.localStorage.setItem('scylla-tc', timeControl); }, [timeControl]);
  useEffect(() => { window.localStorage.setItem('scylla-custom-min', String(customMin)); }, [customMin]);
  useEffect(() => { window.localStorage.setItem('scylla-custom-inc', String(customInc)); }, [customInc]);
  useEffect(() => { window.localStorage.setItem('scylla-board-theme', boardTheme); }, [boardTheme]);
  useEffect(() => { window.localStorage.setItem('scylla-piece-theme', pieceTheme); }, [pieceTheme]);
  useEffect(() => { window.localStorage.setItem('scylla-coords', String(showCoords)); }, [showCoords]);
  useEffect(() => { window.localStorage.setItem('scylla-sound', String(soundEnabled)); }, [soundEnabled]);
  useEffect(() => { window.localStorage.setItem('scylla-auto-queen', String(autoQueen)); }, [autoQueen]);
  useEffect(() => { window.localStorage.setItem('scylla-show-eval', String(showEval)); }, [showEval]);
  useEffect(() => { window.localStorage.setItem('scylla-multipv', String(multiPV)); }, [multiPV]);
  useEffect(() => { window.localStorage.setItem('scylla-analyze-depth', String(analysisDepth)); }, [analysisDepth]);
  useEffect(() => { window.localStorage.setItem('scylla-analyze-time', String(analysisTimeMs)); }, [analysisTimeMs]);
  useEffect(() => { window.localStorage.setItem('scylla-analyze-nnue', String(analysisUseNNUE)); }, [analysisUseNNUE]);
  useEffect(() => { saveStats(stats); }, [stats]);

  const loadEngineInfo = useCallback((signal?: AbortSignal) => {
    fetchEngineInfo(signal)
      .then((info) => {
        setEngineInfo(info);
        setServerError(null);
      })
      .catch((err) => {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setServerError('Unable to reach engine server.');
      });
  }, []);

  useEffect(() => {
    const ctrl = new AbortController();
    loadEngineInfo(ctrl.signal);
    return () => ctrl.abort();
  }, [loadEngineInfo]);

  useEffect(() => {
    const shared = readSharedGameFromHash();
    if (shared) {
      try {
        const start = shared.f ?? START_FEN;
        const c = new Chess(start);
        for (const uci of shared.m) {
          if (uci.length < 4) break;
          const mv = c.move({
            from: uci.slice(0, 2) as Square,
            to: uci.slice(2, 4) as Square,
            promotion: uci.length >= 5 ? (uci[4] as PieceSymbol) : undefined,
          });
          if (!mv) break;
        }
        chessRef.current = c;
        const pColor = shared.p === 'b' ? 'black' : 'white';
        setBaseFen(start);
        setPlayerColor(pColor);
        setOrientation(pColor);
        const snaps = buildSnapshots(c, start);
        setSnapshots(snaps);
        setViewPly(snaps.length);
        setEvalHistory(new Array(snaps.length + 1).fill(null));
        setGameStarted(true);
        recordedGameRef.current = true;
      } catch {
        // ignore invalid hash
      }
      return;
    }

    const saved = loadActiveGame();
    if (!saved) return;
    try {
      const c = new Chess(saved.baseFen);
      const validUci: string[] = [];
      for (const uci of saved.moves) {
        if (uci.length < 4) break;
        const mv = c.move({
          from: uci.slice(0, 2) as Square,
          to: uci.slice(2, 4) as Square,
          promotion: uci.length >= 5 ? (uci[4] as PieceSymbol) : undefined,
        });
        if (!mv) break;
        validUci.push(uci);
      }
      chessRef.current = c;
      const snaps = buildSnapshots(c, saved.baseFen);
      setBaseFen(saved.baseFen);
      setPlayerColor(saved.playerColor);
      setOrientation(saved.orientation);
      setPreset(saved.preset);
      setTimeControl(saved.timeControl);
      setClockWhiteMs(saved.clockWhiteMs);
      setClockBlackMs(saved.clockBlackMs);
      setSnapshots(snaps);
      setViewPly(snaps.length);
      setEvalHistory(
        saved.evalHistory.length === snaps.length + 1
          ? saved.evalHistory
          : new Array(snaps.length + 1).fill(null),
      );
      setEvalState(saved.lastEval);
      setResignedBy(saved.resignedBy);
      setFlaggedBy(saved.flaggedBy);
      recordedGameRef.current = saved.recorded;
      setGameStarted(true);

      // If the page refreshed while it was Scylla's turn, queue resuming its move once mounted.
      const engineColor: 'white' | 'black' = saved.playerColor === 'white' ? 'black' : 'white';
      const turnColor: 'white' | 'black' = c.turn() === 'w' ? 'white' : 'black';
      if (!c.isGameOver() && !saved.resignedBy && !saved.flaggedBy && turnColor === engineColor) {
        restoredPendingEngineRef.current = {
          moves: validUci,
          engineColor,
          fenBeforeMove: c.fen(),
          startFen: saved.baseFen,
        };
      }
    } catch {
      clearActiveGame();
    }
  }, []);

  useEffect(() => {
    const dlg = promoDialogRef.current;
    if (!dlg) return;
    if (pendingPromo && !dlg.open) dlg.showModal();
    else if (!pendingPromo && dlg.open) dlg.close();
  }, [pendingPromo]);

  useEffect(() => {
    const dlg = importDialogRef.current;
    if (!dlg) return;
    if (importOpen && !dlg.open) dlg.showModal();
    else if (!importOpen && dlg.open) dlg.close();
  }, [importOpen]);

  useEffect(() => {
    activeMoveRef.current?.scrollIntoView({ block: 'nearest' });
  }, [viewPly, snapshots.length]);

  const clearHint = useCallback(() => {
    if (hintAbortRef.current) {
      hintAbortRef.current.abort();
      hintAbortRef.current = null;
    }
    setHintLoading(false);
    setHintArrow(null);
    setHintText(null);
  }, []);

  const clearPremove = useCallback(() => {
    premoveRef.current = null;
    boardRef.current?.cancelPremove();
  }, []);

  const cancelPendingSearch = useCallback(() => {
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
    }
    setThinking(false);
  }, []);

  const resetResignConfirm = useCallback(() => {
    setConfirmResign(false);
    if (resignTimerRef.current !== null) {
      window.clearTimeout(resignTimerRef.current);
      resignTimerRef.current = null;
    }
  }, []);

  useEffect(() => () => {
    if (resignTimerRef.current !== null) window.clearTimeout(resignTimerRef.current);
  }, []);

  const gameOver = getGameOverInfo(chessRef.current, resignedBy ?? flaggedBy);
  const gameOverDisplay = flaggedBy
    ? {
        title: `${flaggedBy === 'white' ? 'Black' : 'White'} wins`,
        result: (flaggedBy === 'white' ? '0-1' : '1-0') as '0-1' | '1-0',
        reason: 'Time out',
      }
    : gameOver;

  useEffect(() => {
    if (!gameOverDisplay || recordedGameRef.current || snapshots.length === 0) return;
    recordedGameRef.current = true;
    resetResignConfirm();
    setStats((prev) => {
      const next = structuredClone(prev);
      const bucket = next[preset];
      if (gameOverDisplay.result === '1/2-1/2') {
        bucket.draws++;
      } else {
        const whiteWon = gameOverDisplay.result === '1-0';
        if ((whiteWon && playerColor === 'white') || (!whiteWon && playerColor === 'black')) {
          bucket.wins++;
        } else {
          bucket.losses++;
        }
      }
      return next;
    });
  }, [gameOverDisplay, playerColor, preset, resetResignConfirm, snapshots.length]);

  // Active chess clock ticking (starts after move 1) with Lichess-style low-time alert.
  useEffect(() => {
    if (mode !== 'play' || timeControl === 'untimed' || snapshots.length === 0 || Boolean(gameOverDisplay)) return;
    lastTickRef.current = Date.now();
    const id = window.setInterval(() => {
      const now = Date.now();
      const delta = now - lastTickRef.current;
      lastTickRef.current = now;
      const turn = chessRef.current.turn();
      const playerTurnChar = playerColor === 'white' ? 'w' : 'b';
      const apply = (prev: number, side: 'white' | 'black') => {
        const next = Math.max(0, prev - delta);
        if (turn === playerTurnChar && next > 0 && next < 10_000 && !lowTimePlayedRef.current) {
          lowTimePlayedRef.current = true;
          playSound('lowTime', soundEnabled);
        }
        if (next === 0) {
          cancelPendingSearch();
          setFlaggedBy(side);
          playSound('gameOver', soundEnabled);
        }
        return next;
      };
      if (turn === 'w') setClockWhiteMs((prev) => apply(prev, 'white'));
      else setClockBlackMs((prev) => apply(prev, 'black'));
    }, 100);
    return () => window.clearInterval(id);
  }, [cancelPendingSearch, gameOverDisplay, mode, playerColor, snapshots.length, soundEnabled, timeControl]);

  const syncFromChess = useCallback(
    (jumpToLatest = true) => {
      const nextSnaps = buildSnapshots(chessRef.current, baseFen);
      setSnapshots(nextSnaps);
      if (jumpToLatest) setViewPly(nextSnaps.length);
      else setViewPly((prev) => Math.min(prev, nextSnaps.length));
    },
    [baseFen],
  );

  const commitPlayerMoveRef = useRef<
    ((from: Square, to: Square, promotion?: 'q' | 'r' | 'b' | 'n') => void) | null
  >(null);

  const runEngineTurn = useCallback(
    async (
      movesHistory: string[],
      engineColor: 'white' | 'black',
      fenBeforeMove: string,
      startFen: string,
    ) => {
      cancelPendingSearch();
      clearHint();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      setThinking(true);
      setServerError(null);

      const pMeta = PRESET_ORDER.find((p) => p.key === preset);
      const serverPreset = engineInfo?.presets?.[preset];
      const depth = serverPreset?.depth ?? pMeta?.fallbackDepth;
      let movetime_ms = serverPreset?.movetime_ms ?? pMeta?.fallbackMs;
      const use_book = serverPreset?.use_book ?? pMeta?.useBook ?? true;
      const use_nnue = serverPreset?.use_nnue ?? pMeta?.useNNUE ?? true;

      if (timeControl !== 'untimed') {
        const rem = engineColor === 'white' ? clockWhiteMs : clockBlackMs;
        if (rem > 0) {
          const cap = Math.max(80, Math.floor(rem / 16));
          movetime_ms = movetime_ms ? Math.min(movetime_ms, cap) : cap;
        }
      }

      try {
        const res: MoveResponse = await requestEngineMove(
          {
            fen: startFen,
            moves: movesHistory,
            depth,
            movetime_ms,
            use_book,
            use_nnue,
            book_best_move: false,
          },
          ctrl.signal,
        );
        if (ctrl.signal.aborted) return;

        let newEval: EvalState | null = null;
        if (res.source === 'search') {
          const sign = engineColor === 'white' ? 1 : -1;
          newEval = {
            cp: res.score_cp !== null ? res.score_cp * sign : null,
            mate: res.mate_in !== null ? res.mate_in * sign : null,
          };
          setEvalState(newEval);
        } else if (res.source === 'book') {
          setEvalState(null);
        }

        setLastMeta({
          source: res.source,
          depth: res.depth,
          nodes: res.nodes,
          timeMs: res.time_ms,
          pvSan: res.source === 'search' ? formatPVAsSAN(fenBeforeMove, res.pv ?? [], 6) : '',
        });

        if (res.game_over || !res.bestmove) {
          syncFromChess(true);
          return;
        }

        const from = res.bestmove.slice(0, 2) as Square;
        const to = res.bestmove.slice(2, 4) as Square;
        const promotion = res.bestmove.length >= 5 ? (res.bestmove[4] as PieceSymbol) : undefined;
        const applied = chessRef.current.move({ from, to, promotion });
        if (!applied) {
          setServerError(`Engine returned an illegal move (${res.bestmove}).`);
          return;
        }

        const tc = getTimeControlDef(timeControl, customMin, customInc);
        if (tc.incMs > 0) {
          if (engineColor === 'white') setClockWhiteMs((m) => m + tc.incMs);
          else setClockBlackMs((m) => m + tc.incMs);
        }

        const nextLen = chessRef.current.history().length;
        setEvalHistory((prev) => {
          const copy = prev.slice(0, nextLen);
          while (copy.length < nextLen) copy.push(null);
          copy.push(newEval);
          return copy;
        });

        playSound(
          soundForMove(chessRef.current, applied.san, Boolean(applied.captured), applied.flags),
          soundEnabled,
        );
        syncFromChess(true);

        const pm = premoveRef.current;
        if (pm && !chessRef.current.isGameOver()) {
          clearPremove();
          const legal = chessRef.current
            .moves({ square: pm.from, verbose: true })
            .filter((m) => m.to === pm.to);
          if (legal.length > 0) {
            const promo = legal.some((m) => m.promotion) ? 'q' : undefined;
            window.setTimeout(() => {
              commitPlayerMoveRef.current?.(pm.from, pm.to, promo);
            }, 60);
          }
        }
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setServerError(err instanceof Error ? err.message : 'Engine request failed.');
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
          setThinking(false);
        }
      }
    },
    [
      cancelPendingSearch,
      clearHint,
      clearPremove,
      clockBlackMs,
      clockWhiteMs,
      engineInfo,
      preset,
      soundEnabled,
      syncFromChess,
      timeControl,
    ],
  );

  const commitPlayerMove = useCallback(
    (from: Square, to: Square, promotion?: 'q' | 'r' | 'b' | 'n') => {
      clearHint();
      clearPremove();
      resetResignConfirm();
      const c = chessRef.current;
      const applied = c.move({ from, to, promotion });
      if (!applied) {
        syncFromChess(true);
        return;
      }

      const tc = getTimeControlDef(timeControl, customMin, customInc);
      if (tc.incMs > 0) {
        if (playerColor === 'white') setClockWhiteMs((m) => m + tc.incMs);
        else setClockBlackMs((m) => m + tc.incMs);
      }

      const nextLen = c.history().length;
      setEvalHistory((prev) => {
        const copy = prev.slice(0, nextLen);
        while (copy.length <= nextLen) copy.push(null);
        return copy;
      });

      playSound(
        soundForMove(c, applied.san, Boolean(applied.captured), applied.flags),
        soundEnabled,
      );
      const nextUci = c.history({ verbose: true }).map((m) => `${m.from}${m.to}${m.promotion ?? ''}`);
      const fenBeforeEngine = c.fen();
      syncFromChess(true);

      if (!c.isGameOver()) {
        const engineColor = playerColor === 'white' ? 'black' : 'white';
        void runEngineTurn(nextUci, engineColor, fenBeforeEngine, baseFen);
      }
    },
    [baseFen, clearHint, clearPremove, playerColor, resetResignConfirm, runEngineTurn, soundEnabled, syncFromChess, timeControl],
  );

  commitPlayerMoveRef.current = commitPlayerMove;

  // Resume engine turn if the page was refreshed while Scylla was thinking.
  useEffect(() => {
    const pending = restoredPendingEngineRef.current;
    if (!pending) return;
    restoredPendingEngineRef.current = null;
    void runEngineTurn(pending.moves, pending.engineColor, pending.fenBeforeMove, pending.startFen);
  }, [runEngineTurn]);

  // Persist active game to localStorage so refreshing resumes right where you left off.
  useEffect(() => {
    if (mode !== 'play' || !gameStarted) return;
    saveActiveGame({
      baseFen,
      moves: snapshots.map((s) => s.uci),
      playerColor,
      orientation,
      preset,
      timeControl,
      clockWhiteMs,
      clockBlackMs,
      evalHistory,
      lastEval: evalState,
      resignedBy,
      flaggedBy,
      recorded: recordedGameRef.current,
      savedAt: Date.now(),
    });
  }, [
    baseFen,
    clockBlackMs,
    clockWhiteMs,
    evalHistory,
    evalState,
    flaggedBy,
    gameStarted,
    mode,
    orientation,
    playerColor,
    preset,
    resignedBy,
    snapshots,
    timeControl,
  ]);

  const stopAnalysis = useCallback(() => {
    if (analyzeAbortRef.current) {
      analyzeAbortRef.current.abort();
      analyzeAbortRef.current = null;
    }
    if (reviewAbortRef.current) {
      reviewAbortRef.current.abort();
      reviewAbortRef.current = null;
    }
    setAnalyzeLoading(false);
    setReviewProgress(null);
  }, []);

  const resetClocks = useCallback(
    (tcKey: TimeControlKey, minOverride?: number, incOverride?: number) => {
      const tc = getTimeControlDef(tcKey, minOverride ?? customMin, incOverride ?? customInc);
      setClockWhiteMs(tc.baseMs);
      setClockBlackMs(tc.baseMs);
      setFlaggedBy(null);
      lowTimePlayedRef.current = false;
    },
    [customInc, customMin],
  );

  const switchMode = useCallback(
    (nextMode: AppMode) => {
      if (nextMode === mode) return;
      clearHint();
      clearPremove();
      resetResignConfirm();
      setHoveredArrow(null);
      setServerError(null);

      if (nextMode === 'analyze') {
        // Switching to Analyze ends the live game and clears saved game storage,
        // while keeping the game's moves on the analysis board to review.
        cancelPendingSearch();
        clearActiveGame();
        setGameStarted(false);
        setResignedBy(null);
        setFlaggedBy(null);
        recordedGameRef.current = true;
        resetClocks(timeControl);

        const tmp = new Chess(baseFen);
        for (const s of snapshots) {
          tmp.move({
            from: s.uci.slice(0, 2) as Square,
            to: s.uci.slice(2, 4) as Square,
            promotion: s.uci.length >= 5 ? (s.uci[4] as PieceSymbol) : undefined,
          });
        }
        chessRef.current = tmp;
        setAnalysisInfo(null);
        setMode('analyze');
      } else {
        // Returning to Play lands on a clean pre-game lobby.
        stopAnalysis();
        setAnalysisInfo(null);
        setEvalState(null);
        setLastMeta(null);
        setResignedBy(null);
        setFlaggedBy(null);
        recordedGameRef.current = false;
        chessRef.current = new Chess();
        setBaseFen(START_FEN);
        setSnapshots([]);
        setViewPly(0);
        setEvalHistory([null]);
        resetClocks(timeControl);
        const preview: 'white' | 'black' = sidePref === 'black' ? 'black' : 'white';
        setPlayerColor(preview);
        setOrientation(preview);
        setGameStarted(false);
        setMode('play');
      }
    },
    [
      baseFen,
      cancelPendingSearch,
      clearHint,
      clearPremove,
      mode,
      resetClocks,
      resetResignConfirm,
      sidePref,
      snapshots,
      stopAnalysis,
      timeControl,
    ],
  );

  // Automatic MultiPV Scylla analysis whenever the displayed position changes in Analyze mode.
  useEffect(() => {
    if (mode !== 'analyze' || !analyzeEngineOn) {
      stopAnalysis();
      setHoveredArrow(null);
      if (mode === 'analyze' && !analyzeEngineOn) setAnalysisInfo(null);
      return;
    }

    stopAnalysis();
    setHoveredArrow(null);
    const curFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
    const curChess = new Chess(curFen);
    if (curChess.isGameOver()) {
      setAnalysisInfo({ lines: [], timeMs: 0 });
      return;
    }

    const ctrl = new AbortController();
    analyzeAbortRef.current = ctrl;
    setAnalyzeLoading(true);
    const movesSlice = snapshots.slice(0, viewPly).map((s) => s.uci);
    const sideToMove = curChess.turn();
    const maxD = engineInfo?.max_depth ?? 14;
    const maxT = engineInfo?.max_movetime_ms ?? 2000;
    const effectiveDepth = Math.max(1, Math.min(analysisDepth, maxD));
    const effectiveTime = Math.max(200, Math.min(analysisTimeMs, maxT));

    const timer = window.setTimeout(() => {
      requestAnalysis(
        {
          fen: baseFen,
          moves: movesSlice,
          multipv: multiPV,
          depth: effectiveDepth,
          movetime_ms: effectiveTime,
          use_nnue: analysisUseNNUE,
        },
        ctrl.signal,
      )
        .then((res) => {
          if (ctrl.signal.aborted) return;
          const sign = sideToMove === 'w' ? 1 : -1;
          const parsedLines: AnalysisLineView[] = (res.lines ?? []).map((ln) => ({
            bestmove: ln.bestmove,
            evalState: {
              cp: ln.score_cp !== null ? ln.score_cp * sign : null,
              mate: ln.mate_in !== null ? ln.mate_in * sign : null,
            },
            depth: ln.depth,
            nodes: ln.nodes,
            bestMoveSan: ln.bestmove ? formatPVAsSAN(curFen, [ln.bestmove], 1) || ln.bestmove : '',
            bestArrow:
              ln.bestmove && ln.bestmove.length >= 4
                ? [ln.bestmove.slice(0, 2) as Key, ln.bestmove.slice(2, 4) as Key]
                : null,
            pvSan: formatPVAsSAN(curFen, ln.pv ?? [], 10),
          }));

          setAnalysisInfo({
            lines: parsedLines,
            timeMs: res.time_ms,
          });
          if (parsedLines[0]?.evalState) {
            const topEv = parsedLines[0].evalState;
            setEvalHistory((prev) => {
              const next = prev.slice(0, Math.max(prev.length, viewPly + 1));
              while (next.length <= viewPly) next.push(null);
              next[viewPly] = topEv;
              return next;
            });
          }
        })
        .catch((err) => {
          if (err instanceof DOMException && err.name === 'AbortError') return;
          setServerError(err instanceof Error ? err.message : 'Analysis failed.');
        })
        .finally(() => {
          if (analyzeAbortRef.current === ctrl) {
            analyzeAbortRef.current = null;
            setAnalyzeLoading(false);
          }
        });
    }, 180);

    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [
    analysisDepth,
    analysisTimeMs,
    analysisUseNNUE,
    analyzeEngineOn,
    baseFen,
    engineInfo?.max_depth,
    engineInfo?.max_movetime_ms,
    mode,
    multiPV,
    snapshots,
    stopAnalysis,
    viewPly,
  ]);

  // Opening Book Explorer in Analyze mode.
  useEffect(() => {
    if (mode !== 'analyze') {
      setBookMoves([]);
      setBookName(null);
      return;
    }
    const curFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
    const movesSlice = snapshots.slice(0, viewPly).map((s) => s.uci);
    const ctrl = new AbortController();
    requestBookMoves({ fen: baseFen, moves: movesSlice }, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        const mapped: BookMoveView[] = (res.moves ?? []).slice(0, 6).map((bm) => ({
          uci: bm.move,
          san: formatPVAsSAN(curFen, [bm.move], 1) || bm.move,
          pct: bm.pct,
          arrow:
            bm.move.length >= 4
              ? [bm.move.slice(0, 2) as Key, bm.move.slice(2, 4) as Key]
              : null,
        }));
        setBookMoves(mapped);
        setBookName(res.book ?? null);
      })
      .catch(() => {
        if (!ctrl.signal.aborted) {
          setBookMoves([]);
          setBookName(null);
        }
      });
    return () => ctrl.abort();
  }, [baseFen, mode, snapshots, viewPly]);

  const handlePlayFromHere = useCallback(() => {
    if (mode !== 'analyze') return;
    stopAnalysis();
    const slicedSnaps = snapshots.slice(0, viewPly);
    const branch = new Chess(baseFen);
    for (const s of slicedSnaps) {
      branch.move({
        from: s.uci.slice(0, 2) as Square,
        to: s.uci.slice(2, 4) as Square,
        promotion: s.uci.length >= 5 ? (s.uci[4] as PieceSymbol) : undefined,
      });
    }
    chessRef.current = branch;
    setSnapshots(slicedSnaps);
    setViewPly(slicedSnaps.length);
    setEvalHistory((prev) => {
      const copy = prev.slice(0, slicedSnaps.length + 1);
      while (copy.length <= slicedSnaps.length) copy.push(null);
      return copy;
    });
    setResignedBy(null);
    setFlaggedBy(null);
    recordedGameRef.current = false;
    resetClocks(timeControl);

    const chosenColor = orientation;
    setPlayerColor(chosenColor);
    setGameStarted(true);
    setMode('play');

    const turnColor: 'white' | 'black' = branch.turn() === 'w' ? 'white' : 'black';
    if (!branch.isGameOver() && turnColor !== chosenColor) {
      const uciMoves = slicedSnaps.map((s) => s.uci);
      void runEngineTurn(uciMoves, turnColor, branch.fen(), baseFen);
    }
  }, [baseFen, mode, orientation, resetClocks, runEngineTurn, snapshots, stopAnalysis, timeControl, viewPly]);

  const handleReviewGame = useCallback(async () => {
    if (mode !== 'analyze' || snapshots.length === 0) return;
    if (reviewAbortRef.current) {
      reviewAbortRef.current.abort();
      reviewAbortRef.current = null;
      setReviewProgress(null);
      return;
    }
    const ctrl = new AbortController();
    reviewAbortRef.current = ctrl;
    const total = snapshots.length + 1;
    setReviewProgress({ done: 0, total });

    try {
      const tmp = new Chess(baseFen);
      for (let ply = 0; ply <= snapshots.length; ply++) {
        if (ctrl.signal.aborted) break;
        if (ply > 0) {
          const s = snapshots[ply - 1];
          tmp.move({
            from: s.uci.slice(0, 2) as Square,
            to: s.uci.slice(2, 4) as Square,
            promotion: s.uci.length >= 5 ? (s.uci[4] as PieceSymbol) : undefined,
          });
        }
        if (tmp.isGameOver()) {
          setReviewProgress({ done: ply + 1, total });
          continue;
        }
        const movesSlice = snapshots.slice(0, ply).map((s) => s.uci);
        const sideToMove = tmp.turn();
        const res = await requestAnalysis(
          {
            fen: baseFen,
            moves: movesSlice,
            multipv: 1,
            depth: 8,
            movetime_ms: 250,
            use_nnue: analysisUseNNUE,
          },
          ctrl.signal,
        );
        if (ctrl.signal.aborted) break;
        const ln = res.lines?.[0];
        if (ln) {
          const sign = sideToMove === 'w' ? 1 : -1;
          const ev: EvalState = {
            cp: ln.score_cp !== null ? ln.score_cp * sign : null,
            mate: ln.mate_in !== null ? ln.mate_in * sign : null,
          };
          setEvalHistory((prev) => {
            const next = prev.slice(0, Math.max(prev.length, ply + 1));
            while (next.length <= ply) next.push(null);
            next[ply] = ev;
            return next;
          });
        }
        setReviewProgress({ done: ply + 1, total });
      }
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError')) {
        setServerError(err instanceof Error ? err.message : 'Game review failed.');
      }
    } finally {
      if (reviewAbortRef.current === ctrl) {
        reviewAbortRef.current = null;
        setReviewProgress(null);
      }
    }
  }, [analysisUseNNUE, baseFen, mode, snapshots]);

  const commitAnalyzeMove = useCallback(
    (from: Square, to: Square, promotion?: 'q' | 'r' | 'b' | 'n') => {
      const startFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
      const branch = new Chess(baseFen);
      for (let i = 0; i < viewPly; i++) {
        const s = snapshots[i];
        branch.move({
          from: s.uci.slice(0, 2) as Square,
          to: s.uci.slice(2, 4) as Square,
          promotion: s.uci.length >= 5 ? (s.uci[4] as PieceSymbol) : undefined,
        });
      }
      if (branch.fen() !== startFen) return;
      const applied = branch.move({ from, to, promotion });
      if (!applied) {
        syncFromChess(false);
        return;
      }
      chessRef.current = branch;
      playSound(
        soundForMove(branch, applied.san, Boolean(applied.captured), applied.flags),
        soundEnabled,
      );
      const nextSnaps = buildSnapshots(branch, baseFen);
      setSnapshots(nextSnaps);
      setViewPly(nextSnaps.length);
      setEvalHistory((prev) => {
        const copy = prev.slice(0, nextSnaps.length);
        while (copy.length <= nextSnaps.length) copy.push(null);
        return copy;
      });
    },
    [baseFen, snapshots, soundEnabled, syncFromChess, viewPly],
  );

  const handleBoardMove = useCallback(
    (orig: Key, dest: Key) => {
      const from = orig as Square;
      const to = dest as Square;

      if (mode === 'analyze') {
        const curFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
        const curChess = new Chess(curFen);
        const legal = curChess.moves({ square: from, verbose: true }).filter((m) => m.to === to);
        if (legal.length === 0) return;
        if (legal.some((m) => m.promotion)) {
          if (autoQueen) {
            commitAnalyzeMove(from, to, 'q');
            return;
          }
          setPendingPromo({ from, to });
          return;
        }
        commitAnalyzeMove(from, to);
        return;
      }

      if (viewPly !== snapshots.length || gameOverDisplay) return;
      const c = chessRef.current;
      const legal = c.moves({ square: from, verbose: true }).filter((m) => m.to === to);
      if (legal.length === 0) {
        syncFromChess(true);
        return;
      }
      if (legal.some((m) => m.promotion)) {
        if (autoQueen) {
          commitPlayerMove(from, to, 'q');
          return;
        }
        setPendingPromo({ from, to });
        return;
      }
      commitPlayerMove(from, to);
    },
    [autoQueen, baseFen, commitAnalyzeMove, commitPlayerMove, gameOverDisplay, mode, snapshots, syncFromChess, viewPly],
  );

  const startNewGame = useCallback(
    (overrideSide?: SidePref | 'swap', overrideTc?: TimeControlKey) => {
      cancelPendingSearch();
      clearHint();
      clearPremove();
      resetResignConfirm();
      setPendingPromo(null);
      setServerError(null);
      setResignedBy(null);
      setEvalState(null);
      setLastMeta(null);
      recordedGameRef.current = false;

      if (window.location.hash.startsWith('#g=')) {
        window.history.replaceState(null, '', window.location.pathname + window.location.search);
      }

      const nextTc = overrideTc ?? timeControl;
      resetClocks(nextTc);

      const nextSide: 'white' | 'black' =
        overrideSide === 'swap'
          ? playerColor === 'white'
            ? 'black'
            : 'white'
          : resolveSide(overrideSide ?? sidePref);

      chessRef.current.reset();
      setBaseFen(START_FEN);
      setPlayerColor(nextSide);
      setOrientation(nextSide);
      setSnapshots([]);
      setViewPly(0);
      setEvalHistory([null]);
      setGameStarted(true);

      if (nextSide === 'black') {
        void runEngineTurn([], 'white', START_FEN, START_FEN);
      }
    },
    [cancelPendingSearch, clearHint, clearPremove, playerColor, resetClocks, resetResignConfirm, runEngineTurn, sidePref, timeControl],
  );

  const prepareNewGame = useCallback(() => {
    cancelPendingSearch();
    clearHint();
    clearPremove();
    resetResignConfirm();
    clearActiveGame();
    setPendingPromo(null);
    setServerError(null);
    setResignedBy(null);
    setEvalState(null);
    setLastMeta(null);
    recordedGameRef.current = false;

    if (window.location.hash.startsWith('#g=')) {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
    }

    chessRef.current.reset();
    setBaseFen(START_FEN);
    setSnapshots([]);
    setViewPly(0);
    setEvalHistory([null]);
    resetClocks(timeControl);
    if (sidePref === 'black') {
      setPlayerColor('black');
      setOrientation('black');
    } else {
      setPlayerColor('white');
      setOrientation('white');
    }
    setGameStarted(false);
  }, [cancelPendingSearch, clearHint, clearPremove, resetClocks, resetResignConfirm, sidePref, timeControl]);

  const handleUndo = useCallback(() => {
    cancelPendingSearch();
    clearHint();
    clearPremove();
    resetResignConfirm();
    setPendingPromo(null);
    setServerError(null);
    setResignedBy(null);
    setFlaggedBy(null);

    const c = chessRef.current;
    if (c.history().length === 0) return;

    const playerTurnChar = playerColor === 'white' ? 'w' : 'b';
    if (c.turn() === playerTurnChar) {
      c.undo();
      if (c.history().length > 0) c.undo();
    } else {
      c.undo();
    }
    const newLen = c.history().length;
    setEvalHistory((prev) => prev.slice(0, newLen + 1));
    setEvalState(null);
    setLastMeta(null);
    syncFromChess(true);
  }, [cancelPendingSearch, clearHint, clearPremove, playerColor, resetResignConfirm, syncFromChess]);

  // Lichess-style two-click resign confirmation so you never misclick-resign.
  const handleResignClick = useCallback(() => {
    if (snapshots.length === 0 || gameOverDisplay) return;
    if (!confirmResign) {
      setConfirmResign(true);
      if (resignTimerRef.current !== null) window.clearTimeout(resignTimerRef.current);
      resignTimerRef.current = window.setTimeout(() => {
        setConfirmResign(false);
        resignTimerRef.current = null;
      }, 3000);
      return;
    }
    resetResignConfirm();
    cancelPendingSearch();
    clearHint();
    clearPremove();
    setResignedBy(playerColor);
    playSound('gameOver', soundEnabled);
  }, [cancelPendingSearch, clearHint, clearPremove, confirmResign, gameOverDisplay, playerColor, resetResignConfirm, snapshots.length, soundEnabled]);

  const handleHint = useCallback(async () => {
    if (!gameStarted || hintLoading || thinking) return;
    clearHint();
    const ctrl = new AbortController();
    hintAbortRef.current = ctrl;
    setHintLoading(true);
    setServerError(null);

    const fen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
    const movesSlice = snapshots.slice(0, viewPly).map((s) => s.uci);
    try {
      const res = await requestEngineMove(
        {
          fen: baseFen,
          moves: movesSlice,
          movetime_ms: 500,
          use_book: true,
          use_nnue: true,
          book_best_move: true,
        },
        ctrl.signal,
      );
      if (ctrl.signal.aborted || !res.bestmove) return;
      const from = res.bestmove.slice(0, 2) as Key;
      const to = res.bestmove.slice(2, 4) as Key;
      const san = formatPVAsSAN(fen, [res.bestmove], 1) || res.bestmove;
      setHintArrow([from, to]);
      setHintText(san);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setServerError(err instanceof Error ? err.message : 'Hint request failed.');
    } finally {
      if (hintAbortRef.current === ctrl) {
        hintAbortRef.current = null;
        setHintLoading(false);
      }
    }
  }, [baseFen, clearHint, gameStarted, hintLoading, snapshots, thinking, viewPly]);

  // Lichess keyboard shortcuts: Arrow keys, Home/End, F (flip), H (hint), U (undo), Z (zen).
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (promoDialogRef.current?.open || importDialogRef.current?.open) return;

      const key = e.key.toLowerCase();
      if (e.key === 'ArrowLeft' && snapshots.length > 0) {
        e.preventDefault();
        clearHint();
        setViewPly((p) => Math.max(0, p - 1));
      } else if (e.key === 'ArrowRight' && snapshots.length > 0) {
        e.preventDefault();
        clearHint();
        setViewPly((p) => Math.min(snapshots.length, p + 1));
      } else if (e.key === 'Home' && snapshots.length > 0) {
        e.preventDefault();
        clearHint();
        setViewPly(0);
      } else if (e.key === 'End' && snapshots.length > 0) {
        e.preventDefault();
        clearHint();
        setViewPly(snapshots.length);
      } else if (key === 'f') {
        setOrientation((o) => (o === 'white' ? 'black' : 'white'));
      } else if (key === 'h') {
        if (mode === 'play') void handleHint();
      } else if (key === 'u') {
        if (mode === 'play') handleUndo();
        else if (viewPly > 0) setViewPly(viewPly - 1);
      } else if (key === 'z') {
        setZenMode((z) => !z);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [clearHint, handleHint, handleUndo, mode, snapshots.length, viewPly]);

  const handleImportSubmit = useCallback(() => {
    const raw = importText.trim();
    if (!raw) {
      setImportError('Paste a FEN string or PGN text.');
      return;
    }

    let loaded: Chess | null = null;
    let newBase = START_FEN;

    if (!raw.includes('\n') && raw.includes('/')) {
      try {
        const tmp = new Chess(raw);
        loaded = tmp;
        newBase = tmp.fen();
      } catch {
        // fall through to PGN
      }
    }

    if (!loaded) {
      try {
        const tmp = new Chess();
        tmp.loadPgn(raw);
        const fenHeader = tmp.getHeaders().FEN;
        if (fenHeader) newBase = fenHeader;
        loaded = tmp;
      } catch {
        setImportError('Could not parse FEN or PGN. Check the formatting and try again.');
        return;
      }
    }

    cancelPendingSearch();
    clearHint();
    clearPremove();
    resetResignConfirm();
    setResignedBy(null);
    setFlaggedBy(null);
    setEvalState(null);
    setLastMeta(null);
    recordedGameRef.current = true;

    chessRef.current = loaded;
    setBaseFen(newBase);
    const nextPlayerColor: 'white' | 'black' = loaded.turn() === 'w' ? 'white' : 'black';
    setPlayerColor(nextPlayerColor);
    setOrientation(nextPlayerColor);
    const snaps = buildSnapshots(loaded, newBase);
    setSnapshots(snaps);
    setViewPly(snaps.length);
    setEvalHistory(new Array(snaps.length + 1).fill(null));
    resetClocks(timeControl);
    if (mode === 'play') {
      setGameStarted(true);
    } else {
      setAnalysisInfo(null);
    }

    setImportOpen(false);
    setImportText('');
    setImportError(null);
  }, [cancelPendingSearch, clearHint, clearPremove, importText, resetClocks, resetResignConfirm, timeControl]);

  const sanMoves = useMemo(() => snapshots.map((s) => s.san), [snapshots]);

  const flashCopy = useCallback((kind: 'pgn' | 'fen' | 'share') => {
    setCopyFeedback(kind);
    window.setTimeout(() => setCopyFeedback((curr) => (curr === kind ? null : curr)), 1500);
  }, []);

  const handleCopyPgn = useCallback(async () => {
    if (sanMoves.length === 0) return;
    const pgn = buildGamePGN(sanMoves, playerColor, gameOverDisplay?.result ?? '*', baseFen);
    try {
      await navigator.clipboard.writeText(pgn);
      flashCopy('pgn');
    } catch {
      // clipboard blocked
    }
  }, [baseFen, flashCopy, gameOverDisplay, playerColor, sanMoves]);

  const handleDownloadPgn = useCallback(() => {
    if (sanMoves.length === 0) return;
    const pgn = buildGamePGN(sanMoves, playerColor, gameOverDisplay?.result ?? '*', baseFen);
    const blob = new Blob([pgn], { type: 'application/x-chess-pgn' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `scylla-${new Date().toISOString().slice(0, 10)}.pgn`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }, [baseFen, gameOverDisplay, playerColor, sanMoves]);

  const handleCopyFen = useCallback(async () => {
    const currentFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
    try {
      await navigator.clipboard.writeText(currentFen);
      flashCopy('fen');
    } catch {
      // clipboard blocked
    }
  }, [baseFen, flashCopy, snapshots, viewPly]);

  const handleShareLink = useCallback(async () => {
    const url = buildShareURL({
      f: baseFen !== START_FEN ? baseFen : undefined,
      m: snapshots.map((s) => s.uci),
      p: playerColor === 'black' ? 'b' : 'w',
    });
    try {
      window.history.replaceState(null, '', url);
      await navigator.clipboard.writeText(url);
      flashCopy('share');
    } catch {
      // clipboard blocked
    }
  }, [baseFen, flashCopy, playerColor, snapshots]);

  const isReviewing = mode === 'play' && viewPly < snapshots.length;
  const displayFen = viewPly === 0 ? baseFen : snapshots[viewPly - 1]?.fen ?? baseFen;
  const displayLastMove = viewPly === 0 ? undefined : snapshots[viewPly - 1]?.lastMove;
  const displayInCheck = viewPly === 0 ? false : snapshots[viewPly - 1]?.inCheck ?? false;

  const displayChess = useMemo(() => new Chess(displayFen), [displayFen]);
  const liveTurnColor: 'white' | 'black' = chessRef.current.turn() === 'w' ? 'white' : 'black';
  const displayTurnColor: 'white' | 'black' = displayChess.turn() === 'w' ? 'white' : 'black';
  const interactive =
    mode === 'analyze'
      ? !displayChess.isGameOver()
      : gameStarted && !thinking && !gameOverDisplay && !isReviewing && liveTurnColor === playerColor;
  const allowPremove = mode === 'play' && gameStarted && thinking && !gameOverDisplay && !isReviewing;
  const dests = useMemo(
    () => (mode === 'analyze' ? computeDests(displayChess) : computeDests(chessRef.current)),
    [displayChess, mode, snapshots, baseFen],
  );
  const captured = useMemo(() => computeCaptured(displayChess), [displayChess]);

  const topAnalysisLine = analysisInfo?.lines[0] ?? null;
  const displayedEval =
    mode === 'analyze'
      ? analyzeLoading
        ? evalHistory[viewPly] ?? topAnalysisLine?.evalState ?? evalState
        : topAnalysisLine?.evalState ?? evalHistory[viewPly] ?? evalState
      : isReviewing
        ? evalHistory[viewPly] ?? evalState
        : evalState;
  const whitePct = evalToWhitePercent(displayedEval);
  const evalText = formatEval(displayedEval);
  const evalFavorsWhite = displayedEval
    ? displayedEval.mate !== null
      ? displayedEval.mate > 0
      : (displayedEval.cp ?? 0) >= 0
    : true;
  const evalLabelClass =
    orientation === 'white'
      ? evalFavorsWhite
        ? 'bottom on-light'
        : 'top on-dark'
      : evalFavorsWhite
        ? 'top on-light'
        : 'bottom on-dark';

  const opening = useMemo(() => {
    if (baseFen !== START_FEN) return null;
    return detectOpening(snapshots.slice(0, viewPly).map((s) => s.uci));
  }, [baseFen, snapshots, viewPly]);

  const biggestSwingPly = useMemo(() => findBiggestSwingPly(evalHistory), [evalHistory]);
  const whiteAccuracy = useMemo(() => computeSideAccuracy(evalHistory, 'white'), [evalHistory]);
  const blackAccuracy = useMemo(() => computeSideAccuracy(evalHistory, 'black'), [evalHistory]);

  const moveRows = useMemo(() => {
    const rows: { num: number; white: string; black?: string; wPly: number; bPly?: number }[] = [];
    for (let i = 0; i < snapshots.length; i += 2) {
      rows.push({
        num: i / 2 + 1,
        white: snapshots[i].san,
        black: snapshots[i + 1]?.san,
        wPly: i + 1,
        bPly: i + 1 < snapshots.length ? i + 2 : undefined,
      });
    }
    return rows;
  }, [snapshots]);

  const topColor = orientation === 'white' ? 'black' : 'white';
  const bottomColor = orientation;
  const topIsEngine = topColor !== playerColor;
  const bottomIsEngine = bottomColor !== playerColor;

  const renderCaptured = (color: 'white' | 'black') => {
    const list = color === 'white' ? captured.whiteCaptured : captured.blackCaptured;
    const adv = color === 'white' ? captured.whiteAdv : captured.blackAdv;
    if (list.length === 0 && adv === 0) return null;
    const glyphs = color === 'white' ? PIECE_GLYPHS_SOLID : PIECE_GLYPHS_OUTLINE;
    return (
      <span className="captured-strip" aria-label={`Captured by ${color}`}>
        {list.map((p, idx) => (
          <span key={`${p}-${idx}`}>{glyphs[p]}</span>
        ))}
        {adv > 0 && <span className="captured-adv">+{adv}</span>}
      </span>
    );
  };

  const renderClock = (color: 'white' | 'black') => {
    if (mode === 'analyze' || timeControl === 'untimed') return null;
    const ms = color === 'white' ? clockWhiteMs : clockBlackMs;
    const isActive = snapshots.length > 0 && !gameOverDisplay && liveTurnColor === color;
    const isLow = ms < 10_000 && ms > 0;
    return <span className={`clock-box ${isActive ? 'active' : ''} ${isLow ? 'low' : ''}`}>{formatClock(ms)}</span>;
  };

  let statusTitle =
    mode === 'analyze'
      ? displayChess.isCheckmate()
        ? 'Checkmate'
        : displayChess.isDraw()
          ? 'Draw'
          : `${displayTurnColor === 'white' ? 'White' : 'Black'} to move`
      : !gameStarted
        ? 'Ready to play'
        : liveTurnColor === playerColor
          ? 'Your turn'
          : 'Scylla is thinking…';
  if (mode === 'play' && gameOverDisplay) {
    statusTitle = gameOverDisplay.reason
      ? `${gameOverDisplay.title} · ${gameOverDisplay.reason}`
      : gameOverDisplay.title;
  } else if (mode === 'play' && gameStarted && chessRef.current.inCheck()) {
    statusTitle = liveTurnColor === playerColor ? 'Check — your turn' : 'Check — Scylla is thinking…';
  }

  let statusDetail = '';
  if (mode === 'analyze') {
    if (!analyzeEngineOn) statusDetail = 'Engine paused';
    else if (analyzeLoading) statusDetail = `Analyzing ${multiPV} line${multiPV > 1 ? 's' : ''}…`;
    else if (topAnalysisLine && topAnalysisLine.depth > 0) {
      statusDetail = `d${topAnalysisLine.depth} · ${analysisInfo?.lines.length ?? 0} lines · ${((analysisInfo?.timeMs ?? 0) / 1000).toFixed(2)}s`;
    }
  } else if (hintText) statusDetail = `Hint: ${hintText}`;
  else if (lastMeta?.source === 'book') statusDetail = 'Book move';
  else if (lastMeta?.source === 'search') {
    statusDetail = `d${lastMeta.depth} · ${formatNodes(lastMeta.nodes)} nodes · ${(lastMeta.timeMs / 1000).toFixed(2)}s`;
  }

  const tierRec = stats[preset];
  const hasStats = tierRec.wins + tierRec.draws + tierRec.losses > 0;

  return (
    <div className="app">
      <header className="topbar">
        <div className="topbar-left">
          <div className="brand">
            <span className="brand-mark" aria-hidden="true">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="currentColor">
                <path d="M6 21h12v-2H6v2zm1.5-3.5h9c.4-2.8 1.8-4.7 1.8-7.2 0-2.9-2-4.9-4.7-5.2L12.5 3 10.2 5C7.9 5.8 6.6 8 6.6 10.5l2.5.7 1.5-1.1c.9.2 1.6.7 2 1.4-2.2.7-4.5 2.1-5.1 6z" />
              </svg>
            </span>
            <span>Scylla</span>
            {engineInfo?.nnue_enabled && <span className="brand-sub">NNUE</span>}
          </div>
          <div className="mode-tabs" role="tablist" aria-label="Mode">
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'play'}
              className="mode-tab"
              onClick={() => switchMode('play')}
            >
              Play
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'analyze'}
              className="mode-tab"
              onClick={() => switchMode('analyze')}
            >
              Analyze
            </button>
          </div>
        </div>
        <div className="topbar-right">
          <span className="conn-indicator" title={engineInfo ? 'Engine connected' : 'Engine offline'}>
            <span className={`conn-dot ${engineInfo ? 'online' : serverError ? 'offline' : ''}`} />
            {engineInfo ? 'online' : serverError ? 'offline' : 'connecting'}
          </span>
          <button
            type="button"
            className="icon-btn"
            aria-pressed={zenMode}
            onClick={() => setZenMode((z) => !z)}
            title="Zen mode (Z)"
          >
            Zen
          </button>
          <button
            type="button"
            className="icon-btn"
            onClick={() => setSoundEnabled((s) => !s)}
            aria-label={soundEnabled ? 'Mute move sounds' : 'Unmute move sounds'}
            title={soundEnabled ? 'Mute move sounds' : 'Unmute move sounds'}
          >
            {soundEnabled ? (
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
                <path d="M15.54 8.46a5 5 0 0 1 0 7.07" />
                <path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
              </svg>
            ) : (
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
                <line x1="23" y1="9" x2="17" y2="15" />
                <line x1="17" y1="9" x2="23" y2="15" />
              </svg>
            )}
          </button>
          <button
            type="button"
            className="icon-btn"
            onClick={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))}
            aria-label={`Switch to ${theme === 'dark' ? 'light' : 'dark'} theme`}
            title={`Switch to ${theme === 'dark' ? 'light' : 'dark'} theme`}
          >
            {theme === 'dark' ? (
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="4" />
                <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
              </svg>
            ) : (
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
              </svg>
            )}
          </button>
        </div>
      </header>

      <main className={`workspace ${zenMode ? 'zen' : ''}`}>
        {/* Left Rail: Game Setup (Play) + Board Preferences */}
        <aside className="left-rail" aria-label={mode === 'play' ? 'Game settings' : 'Board preferences'}>
          {mode === 'play' && (() => {
            const gameInProgress = gameStarted && !gameOverDisplay;
            return (
              <div className="rail-card">
                <div className="rail-head">
                  <div className="rail-title">Game</div>
                  {gameInProgress && <span className="review-badge">In progress</span>}
                </div>

                <div className="control-group">
                  <span className="control-label">Play as</span>
                  <div className="segmented cols-3" role="group" aria-label="Play as">
                    {(['white', 'random', 'black'] as SidePref[]).map((s) => (
                      <button
                        key={s}
                        type="button"
                        className="seg-btn"
                        aria-pressed={sidePref === s}
                        disabled={gameInProgress}
                        onClick={() => {
                          setSidePref(s);
                          if (!gameStarted) {
                            const preview: 'white' | 'black' = s === 'black' ? 'black' : 'white';
                            setPlayerColor(preview);
                            setOrientation(preview);
                          }
                        }}
                      >
                        {s[0].toUpperCase() + s.slice(1)}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="control-group">
                  <span className="control-label">Time control</span>
                  <div className="segmented cols-5" role="group" aria-label="Time control">
                    {TIME_CONTROLS.map((tc) => (
                      <button
                        key={tc.key}
                        type="button"
                        className="seg-btn"
                        aria-pressed={timeControl === tc.key}
                        disabled={gameInProgress}
                        onClick={() => {
                          setTimeControl(tc.key);
                          if (!gameStarted) {
                            resetClocks(tc.key);
                          }
                        }}
                      >
                        {tc.label}
                      </button>
                    ))}
                  </div>
                  {timeControl === 'custom' && (
                    <div className="custom-tc-row">
                      <label className="custom-tc-field">
                        <span>Min</span>
                        <input
                          type="number"
                          min={1}
                          max={180}
                          value={customMin}
                          disabled={gameInProgress}
                          onChange={(e) => {
                            const val = Math.max(1, Math.min(180, Number(e.target.value) || 1));
                            setCustomMin(val);
                            if (!gameStarted) resetClocks('custom', val, customInc);
                          }}
                        />
                      </label>
                      <label className="custom-tc-field">
                        <span>Inc (s)</span>
                        <input
                          type="number"
                          min={0}
                          max={60}
                          value={customInc}
                          disabled={gameInProgress}
                          onChange={(e) => {
                            const val = Math.max(0, Math.min(60, Number(e.target.value) || 0));
                            setCustomInc(val);
                            if (!gameStarted) resetClocks('custom', customMin, val);
                          }}
                        />
                      </label>
                    </div>
                  )}
                </div>

                <div className="control-group">
                  <span className="control-label">Strength</span>
                  <div className="segmented cols-4" role="group" aria-label="Engine strength">
                    {PRESET_ORDER.map((p) => (
                      <button
                        key={p.key}
                        type="button"
                        className="seg-btn"
                        aria-pressed={preset === p.key}
                        disabled={gameInProgress}
                        onClick={() => setPreset(p.key)}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                  {hasStats && (
                    <div className="stats-line">
                      <span>
                        {preset[0].toUpperCase() + preset.slice(1)}: {tierRec.wins}W · {tierRec.draws}D · {tierRec.losses}L
                      </span>
                      <button
                        type="button"
                        className="stats-reset"
                        onClick={() =>
                          setStats((prev) => ({
                            ...prev,
                            [preset]: { wins: 0, draws: 0, losses: 0 },
                          }))
                        }
                      >
                        Reset
                      </button>
                    </div>
                  )}
                </div>
              </div>
            );
          })()}

          <div className="rail-card">
            <div className="rail-title">Board</div>
            <div className="swatch-row" role="group" aria-label="Board theme">
              {BOARD_THEMES.map((bt) => (
                <button
                  key={bt.key}
                  type="button"
                  className={`swatch-btn swatch-${bt.key}`}
                  aria-label={bt.label}
                  aria-pressed={boardTheme === bt.key}
                  title={bt.label}
                  onClick={() => setBoardTheme(bt.key)}
                />
              ))}
            </div>
            <div className="control-group">
              <span className="control-label">Pieces</span>
              <div className="segmented cols-3" role="group" aria-label="Piece style">
                {PIECE_THEMES.map((pt) => (
                  <button
                    key={pt.key}
                    type="button"
                    className="seg-btn"
                    aria-pressed={pieceTheme === pt.key}
                    onClick={() => setPieceTheme(pt.key)}
                  >
                    {pt.label}
                  </button>
                ))}
              </div>
            </div>
            <label className="pref-check">
              <span>Coordinates</span>
              <input
                type="checkbox"
                checked={showCoords}
                onChange={(e) => setShowCoords(e.target.checked)}
              />
            </label>
            <label className="pref-check">
              <span>Auto-queen</span>
              <input
                type="checkbox"
                checked={autoQueen}
                onChange={(e) => setAutoQueen(e.target.checked)}
              />
            </label>
            <label className="pref-check">
              <span>Eval bar</span>
              <input
                type="checkbox"
                checked={showEval}
                onChange={(e) => setShowEval(e.target.checked)}
              />
            </label>
          </div>

          <div className="rail-card">
            <div className="rail-title">Shortcuts</div>
            <dl className="shortcut-list">
              <dt><kbd>←</kbd> <kbd>→</kbd></dt><dd>Step moves (or scroll)</dd>
              <dt><kbd>F</kbd></dt><dd>Flip board</dd>
              <dt><kbd>H</kbd></dt><dd>Hint arrow</dd>
              <dt><kbd>U</kbd></dt><dd>Undo move</dd>
              <dt><kbd>Z</kbd></dt><dd>Zen mode</dd>
              <dt><kbd>R-click</kbd></dt><dd>Draw arrows</dd>
            </dl>
          </div>
        </aside>

        {/* Center Column: Board + Clocks + Eval Bar */}
        <section className={`board-column ${showEval ? '' : 'no-eval'}`} aria-label="Game board">
          <div className="player-bar">
            <div className="player-identity">
              <span
                className={`turn-dot ${displayTurnColor === topColor && (mode === 'analyze' || !gameOverDisplay) ? 'active' : ''} ${mode === 'play' && thinking && topIsEngine ? 'thinking' : ''}`}
              />
              <span className="player-name">
                {mode === 'analyze'
                  ? topColor === 'white' ? 'White' : 'Black'
                  : topIsEngine ? 'Scylla' : 'You'}
              </span>
              {renderCaptured(topColor)}
            </div>
            <div className="player-meta">
              {mode === 'play' && thinking && topIsEngine && <span className="thinking-label">thinking…</span>}
              {renderClock(topColor)}
            </div>
          </div>

          <div className={`board-stage ${showEval ? '' : 'no-eval'}`}>
            {showEval && (
              <div
                className={`eval-bar ${orientation === 'black' ? 'flipped' : ''}`}
                role="meter"
                aria-label="Position evaluation"
                aria-valuenow={Math.round(whitePct)}
                aria-valuemin={0}
                aria-valuemax={100}
              >
                <div className="eval-fill-dark" style={{ flexBasis: `${100 - whitePct}%` }} />
                <div className="eval-fill-light" style={{ flexBasis: `${whitePct}%` }} />
                {evalText && <span className={`eval-label ${evalLabelClass}`}>{evalText}</span>}
              </div>
            )}

            <div className={`board-overlay-host ${mode === 'play' && !gameStarted ? 'pre-game' : ''}`}>
              <Board
                ref={boardRef}
                fen={displayFen}
                orientation={orientation}
                playerColor={mode === 'analyze' ? displayTurnColor : playerColor}
                turnColor={displayTurnColor}
                dests={dests}
                lastMove={displayLastMove}
                hintArrow={mode === 'analyze' ? hoveredArrow ?? topAnalysisLine?.bestArrow ?? null : hintArrow}
                inCheck={displayInCheck}
                interactive={interactive}
                allowPremove={allowPremove}
                viewOnly={mode === 'play' && !gameStarted}
                coordinates={showCoords}
                boardTheme={boardTheme}
                pieceTheme={pieceTheme}
                onMove={handleBoardMove}
                onPremoveSet={(orig, dest) => {
                  premoveRef.current = { from: orig as Square, to: dest as Square };
                }}
                onPremoveUnset={() => {
                  premoveRef.current = null;
                }}
                onWheelStep={(delta) => {
                  if (snapshots.length === 0) return;
                  clearHint();
                  setViewPly((p) => Math.max(0, Math.min(snapshots.length, p + delta)));
                }}
              />
              {mode === 'play' && !gameStarted && (
                <div className="start-overlay">
                  <span className="start-summary">
                    {sidePref[0].toUpperCase() + sidePref.slice(1)} · {getTimeControlDef(timeControl, customMin, customInc).label} · {preset[0].toUpperCase() + preset.slice(1)}
                  </span>
                  <button
                    type="button"
                    className="play-btn"
                    onClick={() => startNewGame()}
                    autoFocus
                  >
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                      <polygon points="6 4 20 12 6 20 6 4" />
                    </svg>
                    Play
                  </button>
                </div>
              )}
            </div>
          </div>

          <div className="player-bar">
            <div className="player-identity">
              <span
                className={`turn-dot ${displayTurnColor === bottomColor && (mode === 'analyze' || !gameOverDisplay) ? 'active' : ''} ${mode === 'play' && thinking && bottomIsEngine ? 'thinking' : ''}`}
              />
              <span className="player-name">
                {mode === 'analyze'
                  ? bottomColor === 'white' ? 'White' : 'Black'
                  : bottomIsEngine ? 'Scylla' : 'You'}
              </span>
              {renderCaptured(bottomColor)}
            </div>
            <div className="player-meta">
              {mode === 'play' && thinking && bottomIsEngine && <span className="thinking-label">thinking…</span>}
              {renderClock(bottomColor)}
            </div>
          </div>

          {mode === 'analyze' && (
            <section className="analysis-panel" aria-label="Engine analysis">
              <div className="analysis-header">
                <div className="analysis-header-left">
                  <span className="rail-title">Analysis</span>
                  <span className="analysis-score-inline">
                    {!analyzeEngineOn
                      ? 'Off'
                      : evalText || (analyzeLoading ? '…' : '0.00')}
                  </span>
                  {analyzeEngineOn && (
                    <span className="analysis-meta">
                      {analyzeLoading
                        ? 'Evaluating…'
                        : topAnalysisLine && topAnalysisLine.depth > 0
                          ? `d${topAnalysisLine.depth} · ${analysisInfo?.lines.length ?? 0} lines · ${((analysisInfo?.timeMs ?? 0) / 1000).toFixed(2)}s`
                          : displayChess.isGameOver()
                            ? 'Game over'
                            : ''}
                    </span>
                  )}
                </div>
                <div className="analysis-header-actions">
                  <label className="analysis-toggle">
                    <input
                      type="checkbox"
                      checked={analyzeEngineOn}
                      onChange={(e) => setAnalyzeEngineOn(e.target.checked)}
                    />
                    <span>Engine</span>
                  </label>
                  {snapshots.length > 0 && (
                    <button
                      type="button"
                      className="action-btn analysis-mini-btn"
                      onClick={() => void handleReviewGame()}
                      title="Evaluate all moves and compute accuracy"
                    >
                      {reviewProgress
                        ? `Stop (${reviewProgress.done}/${reviewProgress.total})`
                        : 'Review'}
                    </button>
                  )}
                  <button
                    type="button"
                    className="action-btn primary analysis-mini-btn"
                    onClick={handlePlayFromHere}
                    disabled={displayChess.isGameOver()}
                    title="Continue playing against Scylla from this position"
                  >
                    Play here
                  </button>
                  <button
                    type="button"
                    className="action-btn analysis-mini-btn"
                    onClick={() => {
                      stopAnalysis();
                      const fresh = new Chess();
                      chessRef.current = fresh;
                      setBaseFen(START_FEN);
                      setSnapshots([]);
                      setViewPly(0);
                      setEvalHistory([null]);
                      setAnalysisInfo(null);
                    }}
                  >
                    Startpos
                  </button>
                  <button
                    type="button"
                    className="action-btn analysis-mini-btn"
                    onClick={() => {
                      setImportError(null);
                      setImportOpen(true);
                    }}
                  >
                    Load FEN
                  </button>
                </div>
              </div>

              <div className="analysis-controls-grid">
                <div className="slider-control">
                  <div className="slider-head">
                    <label htmlFor="analyze-depth-slider" className="control-label">
                      Max depth
                    </label>
                    <span className="slider-value">
                      d{Math.min(analysisDepth, engineInfo?.max_depth ?? 14)}
                    </span>
                  </div>
                  <input
                    id="analyze-depth-slider"
                    type="range"
                    className="scylla-slider"
                    min={1}
                    max={engineInfo?.max_depth ?? 14}
                    step={1}
                    value={Math.min(analysisDepth, engineInfo?.max_depth ?? 14)}
                    aria-valuetext={`Depth ${Math.min(analysisDepth, engineInfo?.max_depth ?? 14)}`}
                    style={{
                      '--slider-progress': `${((Math.min(analysisDepth, engineInfo?.max_depth ?? 14) - 1) / Math.max(1, (engineInfo?.max_depth ?? 14) - 1)) * 100}%`,
                    } as React.CSSProperties}
                    onChange={(e) => setAnalysisDepth(Number(e.target.value))}
                  />
                </div>

                <div className="slider-control">
                  <div className="slider-head">
                    <label htmlFor="analyze-time-slider" className="control-label">
                      Search time
                    </label>
                    <span className="slider-value">
                      {(Math.min(analysisTimeMs, engineInfo?.max_movetime_ms ?? 2000) / 1000).toFixed(1)}s
                    </span>
                  </div>
                  <input
                    id="analyze-time-slider"
                    type="range"
                    className="scylla-slider"
                    min={200}
                    max={engineInfo?.max_movetime_ms ?? 2000}
                    step={100}
                    value={Math.min(analysisTimeMs, engineInfo?.max_movetime_ms ?? 2000)}
                    aria-valuetext={`${(Math.min(analysisTimeMs, engineInfo?.max_movetime_ms ?? 2000) / 1000).toFixed(1)} seconds`}
                    style={{
                      '--slider-progress': `${((Math.min(analysisTimeMs, engineInfo?.max_movetime_ms ?? 2000) - 200) / Math.max(1, (engineInfo?.max_movetime_ms ?? 2000) - 200)) * 100}%`,
                    } as React.CSSProperties}
                    onChange={(e) => setAnalysisTimeMs(Number(e.target.value))}
                  />
                </div>

                <div className="control-group">
                  <span className="control-label">Lines</span>
                  <div className="segmented cols-5" role="group" aria-label="Number of analysis lines">
                    {[1, 2, 3, 4, 5].map((n) => (
                      <button
                        key={n}
                        type="button"
                        className="seg-btn"
                        aria-pressed={multiPV === n}
                        onClick={() => setMultiPV(n)}
                      >
                        {n}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="control-group">
                  <span className="control-label">Evaluator</span>
                  <div className="segmented cols-2" role="group" aria-label="Evaluation function">
                    <button
                      type="button"
                      className="seg-btn"
                      aria-pressed={analysisUseNNUE && Boolean(engineInfo?.nnue_enabled)}
                      disabled={!engineInfo?.nnue_enabled}
                      onClick={() => setAnalysisUseNNUE(true)}
                      title={engineInfo?.nnue_enabled ? 'Neural network evaluation' : 'NNUE not loaded'}
                    >
                      NNUE
                    </button>
                    <button
                      type="button"
                      className="seg-btn"
                      aria-pressed={!analysisUseNNUE || !engineInfo?.nnue_enabled}
                      onClick={() => setAnalysisUseNNUE(false)}
                      title="Hand-crafted classical evaluation"
                    >
                      HCE
                    </button>
                  </div>
                </div>
              </div>

              {bookMoves.length > 0 && (
                <div className="book-explorer">
                  <span className="book-label" title={bookName ? `Opening book: ${bookName}` : 'Opening book'}>
                    Book{bookName ? ` (${bookName.replace('.bin', '')})` : ''}
                  </span>
                  <div className="book-pills">
                    {bookMoves.map((bm) => (
                      <button
                        key={bm.uci}
                        type="button"
                        className="book-pill"
                        onMouseEnter={() => bm.arrow && setHoveredArrow(bm.arrow)}
                        onMouseLeave={() => setHoveredArrow(null)}
                        onClick={() => {
                          if (bm.uci.length >= 4) {
                            commitAnalyzeMove(
                              bm.uci.slice(0, 2) as Square,
                              bm.uci.slice(2, 4) as Square,
                              bm.uci.length >= 5
                                ? (bm.uci[4] as 'q' | 'r' | 'b' | 'n')
                                : undefined,
                            );
                          }
                        }}
                      >
                        <span className="book-san">{bm.san}</span>
                        <span className="book-pct">{Math.round(bm.pct)}%</span>
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {(whiteAccuracy !== null || blackAccuracy !== null) && snapshots.length > 0 && (
                <div className="accuracy-bar">
                  <span className="accuracy-item">
                    White accuracy: <strong>{whiteAccuracy !== null ? `${whiteAccuracy}%` : '—'}</strong>
                  </span>
                  <span className="accuracy-item">
                    Black accuracy: <strong>{blackAccuracy !== null ? `${blackAccuracy}%` : '—'}</strong>
                  </span>
                </div>
              )}

              {analyzeEngineOn && analysisInfo && analysisInfo.lines.length > 0 && (
                <div className="multipv-list" role="list" aria-label="Top engine lines">
                  {analysisInfo.lines.map((ln, idx) => (
                    <button
                      key={ln.bestmove}
                      type="button"
                      className={`multipv-row ${idx === 0 ? 'primary' : ''}`}
                      onMouseEnter={() => ln.bestArrow && setHoveredArrow(ln.bestArrow)}
                      onMouseLeave={() => setHoveredArrow(null)}
                      onClick={() => {
                        if (ln.bestmove.length >= 4) {
                          commitAnalyzeMove(
                            ln.bestmove.slice(0, 2) as Square,
                            ln.bestmove.slice(2, 4) as Square,
                            ln.bestmove.length >= 5
                              ? (ln.bestmove[4] as 'q' | 'r' | 'b' | 'n')
                              : undefined,
                          );
                        }
                      }}
                      title={`Click to play ${ln.bestMoveSan}: ${ln.pvSan}`}
                    >
                      <span className="multipv-score">{formatEval(ln.evalState) || '0.00'}</span>
                      <span className="multipv-pv">{ln.pvSan}</span>
                      <span className="multipv-depth">d{ln.depth} · {formatNodes(ln.nodes)}</span>
                    </button>
                  ))}
                </div>
              )}
            </section>
          )}
        </section>

        {/* Right Rail: Moves, Replay, Eval Graph & Actions */}
        <aside className="right-rail" aria-label="Moves and actions">
          <div className="status-block" aria-live="polite">
            <div className="status-row">
              <div className="status-title">{statusTitle}</div>
              {isReviewing && <span className="review-badge">Reviewing</span>}
            </div>
            <div className={`status-detail ${serverError ? 'status-error' : ''}`}>
              {serverError ? (
                <>
                  {serverError}
                  <button type="button" className="retry-link" onClick={() => loadEngineInfo()}>
                    Retry
                  </button>
                </>
              ) : (
                statusDetail
              )}
            </div>
          </div>

          {opening && (
            <div className="opening-bar" title={`${opening.eco} ${opening.name}`}>
              <span className="opening-eco">{opening.eco}</span>
              <span className="opening-name">{opening.name}</span>
            </div>
          )}

          {mode === 'play' && gameOverDisplay && (
            <div className="result-banner">
              <div className="result-text">
                <span className="result-score">{gameOverDisplay.result}</span>
                <span className="result-reason">
                  {gameOverDisplay.title}
                  {gameOverDisplay.reason ? ` — ${gameOverDisplay.reason}` : ''}
                </span>
              </div>
              <div className="result-actions">
                <button
                  type="button"
                  className="swing-btn"
                  title="Analyze this game"
                  onClick={() => switchMode('analyze')}
                >
                  Analyze
                </button>
                {biggestSwingPly !== null && (
                  <button
                    type="button"
                    className="swing-btn"
                    title="Jump to biggest eval swing"
                    onClick={() => setViewPly(biggestSwingPly)}
                  >
                    Key
                  </button>
                )}
                <button type="button" className="rematch-btn" onClick={() => startNewGame('swap')}>
                  Rematch
                </button>
              </div>
            </div>
          )}

          <div className="moves-container" aria-label="Move list">
            {moveRows.length === 0 ? (
              <div className="moves-empty">
                {mode === 'analyze'
                  ? 'Move any piece to analyze'
                  : !gameStarted
                    ? 'Press Play to begin'
                    : 'Make a move to begin'}
              </div>
            ) : (
              <table className="moves-table">
                <tbody>
                  {moveRows.map((row) => {
                    const wQual = classifyPlyQuality(
                      evalHistory[row.wPly - 1] ?? null,
                      evalHistory[row.wPly] ?? null,
                      'white',
                    );
                    const bQual =
                      row.bPly !== undefined
                        ? classifyPlyQuality(
                            evalHistory[row.bPly - 1] ?? null,
                            evalHistory[row.bPly] ?? null,
                            'black',
                          )
                        : null;
                    const qualGlyph = (q: typeof wQual) =>
                      q === 'blunder' ? '??' : q === 'mistake' ? '?' : q === 'inaccuracy' ? '?!' : '';

                    return (
                      <tr key={row.num}>
                        <td className="move-num">{row.num}.</td>
                        <td className="move-cell">
                          <button
                            type="button"
                            ref={viewPly === row.wPly ? activeMoveRef : undefined}
                            className={`move-btn ${viewPly === row.wPly ? 'active' : ''}`}
                            onClick={() => {
                              clearHint();
                              setViewPly(row.wPly);
                            }}
                          >
                            <span>{row.white}</span>
                            {wQual && <span className={`move-qual qual-${wQual}`}>{qualGlyph(wQual)}</span>}
                          </button>
                        </td>
                        <td className="move-cell">
                          {row.black && row.bPly !== undefined && (
                            <button
                              type="button"
                              ref={viewPly === row.bPly ? activeMoveRef : undefined}
                              className={`move-btn ${viewPly === row.bPly ? 'active' : ''}`}
                              onClick={() => {
                                clearHint();
                                setViewPly(row.bPly!);
                              }}
                            >
                              <span>{row.black}</span>
                              {bQual && <span className={`move-qual qual-${bQual}`}>{qualGlyph(bQual)}</span>}
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>

          <div className="replay-bar" role="group" aria-label="Move navigation">
            <button
              type="button"
              className="replay-btn"
              onClick={() => { clearHint(); setViewPly(0); }}
              disabled={viewPly === 0}
              aria-label="First position"
              title="First position (Home)"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="11 17 6 12 11 7" />
                <line x1="6" y1="6" x2="6" y2="18" />
              </svg>
            </button>
            <button
              type="button"
              className="replay-btn"
              onClick={() => { clearHint(); setViewPly((p) => Math.max(0, p - 1)); }}
              disabled={viewPly === 0}
              aria-label="Previous move"
              title="Previous move (←)"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="15 18 9 12 15 6" />
              </svg>
            </button>
            <button
              type="button"
              className="replay-btn"
              onClick={() => { clearHint(); setViewPly((p) => Math.min(snapshots.length, p + 1)); }}
              disabled={viewPly >= snapshots.length}
              aria-label="Next move"
              title="Next move (→)"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="9 18 15 12 9 6" />
              </svg>
            </button>
            <button
              type="button"
              className="replay-btn"
              onClick={() => { clearHint(); setViewPly(snapshots.length); }}
              disabled={viewPly >= snapshots.length}
              aria-label="Latest position"
              title="Latest position (End)"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <polyline points="13 17 18 12 13 7" />
                <line x1="18" y1="6" x2="18" y2="18" />
              </svg>
            </button>
          </div>

          <EvalGraph
            evalHistory={evalHistory}
            viewPly={viewPly}
            onSelectPly={(ply) => {
              clearHint();
              setViewPly(Math.max(0, Math.min(snapshots.length, ply)));
            }}
          />

          {mode === 'analyze' ? (
            topAnalysisLine?.pvSan && (
              <div className="pv-line" title={topAnalysisLine.pvSan}>
                Line: {topAnalysisLine.pvSan}
              </div>
            )
          ) : (
            lastMeta?.source === 'search' && lastMeta.pvSan && (
              <div className="pv-line" title={lastMeta.pvSan}>
                Line: {lastMeta.pvSan}
              </div>
            )
          )}

          <div className="actions-row">
            <button
              type="button"
              className="action-btn primary"
              onClick={() => {
                if (mode === 'analyze') {
                  stopAnalysis();
                  chessRef.current = new Chess();
                  setBaseFen(START_FEN);
                  setSnapshots([]);
                  setViewPly(0);
                  setEvalHistory([null]);
                  setAnalysisInfo(null);
                } else {
                  prepareNewGame();
                }
              }}
            >
              {mode === 'analyze' ? 'Reset' : 'New'}
            </button>
            <button
              type="button"
              className="action-btn"
              onClick={() => {
                if (mode === 'analyze') {
                  if (viewPly > 0) setViewPly(viewPly - 1);
                } else {
                  handleUndo();
                }
              }}
              disabled={mode === 'analyze' ? viewPly === 0 : !gameStarted || snapshots.length === 0}
              title="Undo move (U)"
            >
              Undo
            </button>
            <button
              type="button"
              className="action-btn"
              onClick={() => void handleHint()}
              disabled={mode === 'analyze' || !gameStarted || hintLoading || thinking || Boolean(displayChess.isGameOver())}
              title="Hint arrow (H)"
            >
              {hintLoading ? '…' : 'Hint'}
            </button>
            <button
              type="button"
              className="action-btn"
              onClick={() => setOrientation((o) => (o === 'white' ? 'black' : 'white'))}
              title="Flip board (F)"
            >
              Flip
            </button>
            <button
              type="button"
              className={`action-btn ${confirmResign ? 'confirm-danger' : 'danger'}`}
              onClick={handleResignClick}
              disabled={mode === 'analyze' || snapshots.length === 0 || Boolean(gameOverDisplay)}
              title={confirmResign ? 'Click again to confirm resignation' : 'Resign game'}
            >
              {confirmResign ? 'Sure?' : 'Resign'}
            </button>
          </div>

          <div className="export-row">
            <button
              type="button"
              className="export-btn"
              onClick={handleCopyPgn}
              disabled={sanMoves.length === 0}
            >
              {copyFeedback === 'pgn' ? 'Copied' : 'PGN'}
            </button>
            <button
              type="button"
              className="export-btn"
              onClick={handleDownloadPgn}
              disabled={sanMoves.length === 0}
            >
              .pgn
            </button>
            <button type="button" className="export-btn" onClick={handleCopyFen}>
              {copyFeedback === 'fen' ? 'Copied' : 'FEN'}
            </button>
            <button
              type="button"
              className="export-btn"
              onClick={() => {
                setImportError(null);
                setImportOpen(true);
              }}
            >
              Import
            </button>
            <button type="button" className="export-btn" onClick={handleShareLink}>
              {copyFeedback === 'share' ? 'Copied' : 'Share'}
            </button>
          </div>
        </aside>
      </main>

      <dialog
        ref={promoDialogRef}
        className="promo-dialog"
        aria-labelledby="promo-title"
        onCancel={() => {
          setPendingPromo(null);
          syncFromChess(true);
        }}
      >
        <h2 id="promo-title" className="promo-title">
          Choose promotion piece
        </h2>
        <div className="promo-grid">
          {PROMO_OPTIONS.map((opt) => (
            <button
              key={opt.piece}
              type="button"
              className="promo-btn"
              autoFocus={opt.piece === 'q'}
              onClick={() => {
                if (!pendingPromo) return;
                const { from, to } = pendingPromo;
                setPendingPromo(null);
                if (mode === 'analyze') {
                  commitAnalyzeMove(from, to, opt.piece);
                } else {
                  commitPlayerMove(from, to, opt.piece);
                }
              }}
            >
              {playerColor === 'white' ? opt.whiteGlyph : opt.blackGlyph}
              <span>{opt.label}</span>
            </button>
          ))}
        </div>
        <button
          type="button"
          className="promo-cancel"
          onClick={() => {
            setPendingPromo(null);
            syncFromChess(true);
          }}
        >
          Cancel
        </button>
      </dialog>

      <dialog
        ref={importDialogRef}
        className="import-dialog"
        aria-labelledby="import-title"
        onCancel={() => {
          setImportOpen(false);
          setImportError(null);
        }}
      >
        <h2 id="import-title" className="promo-title">
          Load FEN or Import PGN
        </h2>
        <textarea
          className="import-textarea"
          value={importText}
          onChange={(e) => {
            setImportText(e.target.value);
            if (importError) setImportError(null);
          }}
          placeholder="Paste a FEN string or PGN movetext..."
          autoFocus
        />
        {importError && <div className="import-error">{importError}</div>}
        <div className="import-actions">
          <button
            type="button"
            className="promo-cancel"
            onClick={() => {
              setImportOpen(false);
              setImportError(null);
            }}
          >
            Cancel
          </button>
          <button type="button" className="rematch-btn" onClick={handleImportSubmit}>
            Load
          </button>
        </div>
      </dialog>
    </div>
  );
}
