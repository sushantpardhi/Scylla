import { Chess, type PieceSymbol, type Square } from 'chess.js';
import type { Key } from 'chessground/types';

export interface EvalState {
  cp: number | null; // White perspective
  mate: number | null; // White perspective (>0 White mates, <0 Black mates)
}

export interface CapturedState {
  whiteCaptured: PieceSymbol[]; // Black pieces captured by White
  blackCaptured: PieceSymbol[]; // White pieces captured by Black
  whiteAdv: number;
  blackAdv: number;
}

export interface GameOverInfo {
  title: string;
  result: '1-0' | '0-1' | '1/2-1/2';
  reason: string;
}

const PIECE_VALUES: Record<PieceSymbol, number> = {
  p: 1,
  n: 3,
  b: 3,
  r: 5,
  q: 9,
  k: 0,
};

const START_COUNTS: Record<Exclude<PieceSymbol, 'k'>, number> = {
  q: 1,
  r: 2,
  b: 2,
  n: 2,
  p: 8,
};

const CAPTURE_ORDER: Exclude<PieceSymbol, 'k'>[] = ['q', 'r', 'b', 'n', 'p'];

export const PIECE_GLYPHS_OUTLINE: Record<PieceSymbol, string> = {
  q: '♕',
  r: '♖',
  b: '♗',
  n: '♘',
  p: '♙',
  k: '♔',
};

export const PIECE_GLYPHS_SOLID: Record<PieceSymbol, string> = {
  q: '♛',
  r: '♜',
  b: '♝',
  n: '♞',
  p: '♟',
  k: '♚',
};

export function computeDests(chess: Chess): Map<Key, Key[]> {
  const dests = new Map<Key, Key[]>();
  const moves = chess.moves({ verbose: true });
  for (const m of moves) {
    const list = dests.get(m.from as Key);
    if (list) {
      if (!list.includes(m.to as Key)) list.push(m.to as Key);
    } else {
      dests.set(m.from as Key, [m.to as Key]);
    }
  }
  return dests;
}

export function computeCaptured(chess: Chess): CapturedState {
  const counts = {
    w: { q: 0, r: 0, b: 0, n: 0, p: 0 },
    b: { q: 0, r: 0, b: 0, n: 0, p: 0 },
  };
  let wMat = 0;
  let bMat = 0;

  for (const row of chess.board()) {
    for (const cell of row) {
      if (!cell) continue;
      if (cell.color === 'w') wMat += PIECE_VALUES[cell.type];
      else bMat += PIECE_VALUES[cell.type];
      if (cell.type !== 'k') {
        counts[cell.color][cell.type]++;
      }
    }
  }

  const whiteCaptured: PieceSymbol[] = [];
  const blackCaptured: PieceSymbol[] = [];
  for (const pt of CAPTURE_ORDER) {
    const missingBlack = Math.max(0, START_COUNTS[pt] - counts.b[pt]);
    for (let i = 0; i < missingBlack; i++) whiteCaptured.push(pt);
    const missingWhite = Math.max(0, START_COUNTS[pt] - counts.w[pt]);
    for (let i = 0; i < missingWhite; i++) blackCaptured.push(pt);
  }

  return {
    whiteCaptured,
    blackCaptured,
    whiteAdv: Math.max(0, wMat - bMat),
    blackAdv: Math.max(0, bMat - wMat),
  };
}

export function evalToWhitePercent(ev: EvalState | null): number {
  if (!ev) return 50;
  if (ev.mate !== null) return ev.mate > 0 ? 100 : 0;
  if (ev.cp === null) return 50;
  const win = 50 + 50 * (2 / (1 + Math.exp(-0.00368208 * ev.cp)) - 1);
  return Math.max(4, Math.min(96, win));
}

export function formatEval(ev: EvalState | null): string {
  if (!ev) return '';
  if (ev.mate !== null) {
    return ev.mate > 0 ? `M${ev.mate}` : `-M${Math.abs(ev.mate)}`;
  }
  if (ev.cp === null) return '';
  const pawns = ev.cp / 100;
  return `${pawns >= 0 ? '+' : ''}${pawns.toFixed(2)}`;
}

export function formatNodes(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${Math.round(n / 1_000)}k`;
  return String(n);
}

export function formatPVAsSAN(fenBeforeEngineMove: string, uciPV: string[], maxPlies = 6): string {
  if (!uciPV.length) return '';
  try {
    const tmp = new Chess(fenBeforeEngineMove);
    const out: string[] = [];
    for (let i = 0; i < Math.min(uciPV.length, maxPlies); i++) {
      const uci = uciPV[i];
      if (uci.length < 4) break;
      const from = uci.slice(0, 2) as Square;
      const to = uci.slice(2, 4) as Square;
      const promotion = uci.length >= 5 ? (uci[4] as PieceSymbol) : undefined;
      const mv = tmp.move({ from, to, promotion });
      if (!mv) break;
      out.push(mv.san);
    }
    return out.join(' ');
  } catch {
    return uciPV.slice(0, maxPlies).join(' ');
  }
}

export function getGameOverInfo(
  chess: Chess,
  resignedBy: 'white' | 'black' | null,
): GameOverInfo | null {
  if (resignedBy) {
    const winner = resignedBy === 'white' ? 'Black' : 'White';
    return {
      title: `${winner} wins`,
      result: resignedBy === 'white' ? '0-1' : '1-0',
      reason: `${resignedBy === 'white' ? 'White' : 'Black'} resigned`,
    };
  }
  if (!chess.isGameOver()) return null;
  if (chess.isCheckmate()) {
    const winner = chess.turn() === 'w' ? 'Black' : 'White';
    return {
      title: `${winner} wins`,
      result: chess.turn() === 'w' ? '0-1' : '1-0',
      reason: 'Checkmate',
    };
  }
  if (chess.isStalemate()) {
    return { title: 'Draw', result: '1/2-1/2', reason: 'Stalemate' };
  }
  if (chess.isThreefoldRepetition()) {
    return { title: 'Draw', result: '1/2-1/2', reason: 'Threefold repetition' };
  }
  if (chess.isInsufficientMaterial()) {
    return { title: 'Draw', result: '1/2-1/2', reason: 'Insufficient material' };
  }
  if (chess.isDraw()) {
    return { title: 'Draw', result: '1/2-1/2', reason: '50-move rule' };
  }
  return { title: 'Game over', result: '1/2-1/2', reason: '' };
}

export type MoveQuality = 'inaccuracy' | 'mistake' | 'blunder';

export function evalToWinPercent(ev: EvalState | null): number | null {
  if (!ev) return null;
  if (ev.mate !== null) return ev.mate > 0 ? 100 : 0;
  if (ev.cp === null) return null;
  return 50 + 50 * (2 / (1 + Math.exp(-0.00368208 * ev.cp)) - 1);
}

export function evalToCpScalar(ev: EvalState | null): number | null {
  if (!ev) return null;
  if (ev.mate !== null) return ev.mate > 0 ? 1500 : -1500;
  return ev.cp;
}

export function classifyPlyQuality(
  prevEval: EvalState | null,
  currEval: EvalState | null,
  mover: 'white' | 'black',
): MoveQuality | null {
  const prevWin = evalToWinPercent(prevEval);
  const currWin = evalToWinPercent(currEval);
  if (prevWin === null || currWin === null) return null;
  const moverBefore = mover === 'white' ? prevWin : 100 - prevWin;
  const moverAfter = mover === 'white' ? currWin : 100 - currWin;
  const winLoss = Math.max(0, moverBefore - moverAfter);
  if (winLoss >= 20) return 'blunder';
  if (winLoss >= 10) return 'mistake';
  if (winLoss >= 5) return 'inaccuracy';
  return null;
}

export function computeSideAccuracy(
  evalHistory: (EvalState | null)[],
  color: 'white' | 'black',
): number | null {
  const startPly = color === 'white' ? 1 : 2;
  let sum = 0;
  let count = 0;
  for (let ply = startPly; ply < evalHistory.length; ply += 2) {
    const prevWin = evalToWinPercent(evalHistory[ply - 1]);
    const currWin = evalToWinPercent(evalHistory[ply]);
    if (prevWin === null || currWin === null) continue;
    const before = color === 'white' ? prevWin : 100 - prevWin;
    const after = color === 'white' ? currWin : 100 - currWin;
    const winLoss = Math.max(0, before - after);
    const acc = Math.max(0, Math.min(100, 103.1668 * Math.exp(-0.04354 * winLoss) - 3.1669));
    sum += acc;
    count++;
  }
  if (count === 0) return null;
  return Math.round((sum / count) * 10) / 10;
}

export function buildGamePGN(
  sanMoves: string[],
  playerColor: 'white' | 'black',
  result: '1-0' | '0-1' | '1/2-1/2' | '*',
  startFen?: string,
): string {
  const today = new Date().toISOString().slice(0, 10).replaceAll('-', '.');
  const whiteName = playerColor === 'white' ? 'Human' : 'Scylla';
  const blackName = playerColor === 'black' ? 'Human' : 'Scylla';
  const headers = [
    '[Event "Casual Game"]',
    '[Site "Scylla Web"]',
    `[Date "${today}"]`,
    `[White "${whiteName}"]`,
    `[Black "${blackName}"]`,
    `[Result "${result}"]`,
  ];
  if (startFen && startFen !== 'rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1') {
    headers.push('[SetUp "1"]', `[FEN "${startFen}"]`);
  }
  const pairs: string[] = [];
  for (let i = 0; i < sanMoves.length; i += 2) {
    const num = i / 2 + 1;
    const black = sanMoves[i + 1] ? ` ${sanMoves[i + 1]}` : '';
    pairs.push(`${num}. ${sanMoves[i]}${black}`);
  }
  const movetext = pairs.length > 0 ? `${pairs.join(' ')} ${result}` : result;
  return `${headers.join('\n')}\n\n${movetext}`;
}
