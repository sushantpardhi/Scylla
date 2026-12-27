import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react';
import { Chessground } from 'chessground';
import type { Api } from 'chessground/api';
import type { DrawShape } from 'chessground/draw';
import type { Key } from 'chessground/types';

export interface BoardHandle {
  cancelPremove: () => void;
}

export type BoardTheme = 'brown' | 'green' | 'blue' | 'slate';
export type PieceTheme = 'classic' | 'ivory' | 'contrast';

export interface BoardProps {
  fen: string;
  orientation: 'white' | 'black';
  playerColor: 'white' | 'black';
  turnColor: 'white' | 'black';
  dests: Map<Key, Key[]>;
  lastMove?: [Key, Key];
  hintArrow?: [Key, Key] | null;
  inCheck: boolean;
  interactive: boolean;
  allowPremove: boolean;
  viewOnly?: boolean;
  coordinates?: boolean;
  boardTheme: BoardTheme;
  pieceTheme?: PieceTheme;
  onMove: (from: Key, to: Key) => void;
  onPremoveSet?: (from: Key, to: Key) => void;
  onPremoveUnset?: () => void;
  onWheelStep?: (delta: -1 | 1) => void;
}

export const Board = forwardRef<BoardHandle, BoardProps>(function Board(
  {
    fen,
    orientation,
    playerColor,
    turnColor,
    dests,
    lastMove,
    hintArrow,
    inCheck,
    interactive,
    allowPremove,
    viewOnly = false,
    coordinates = true,
    boardTheme,
    pieceTheme = 'classic',
    onMove,
    onPremoveSet,
    onPremoveUnset,
    onWheelStep,
  },
  ref,
) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const apiRef = useRef<Api | null>(null);
  const onMoveRef = useRef(onMove);
  const onPremoveSetRef = useRef(onPremoveSet);
  const onPremoveUnsetRef = useRef(onPremoveUnset);
  const onWheelStepRef = useRef(onWheelStep);
  onMoveRef.current = onMove;
  onPremoveSetRef.current = onPremoveSet;
  onPremoveUnsetRef.current = onPremoveUnset;
  onWheelStepRef.current = onWheelStep;

  useImperativeHandle(ref, () => ({
    cancelPremove: () => {
      apiRef.current?.cancelPremove();
    },
  }));

  useEffect(() => {
    if (!hostRef.current) return;
    const api = Chessground(hostRef.current, {
      fen,
      orientation,
      coordinates: true,
      viewOnly: false,
      animation: {
        enabled: true,
        duration: 160,
      },
      highlight: {
        lastMove: true,
        check: true,
      },
      movable: {
        free: false,
        color: interactive && !viewOnly ? playerColor : undefined,
        dests: interactive && !viewOnly ? dests : new Map(),
        showDests: true,
        events: {
          after: (orig, dest) => {
            onMoveRef.current(orig, dest);
          },
        },
      },
      premovable: {
        enabled: allowPremove && !viewOnly,
        showDests: true,
        castle: true,
        events: {
          set: (orig, dest) => {
            onPremoveSetRef.current?.(orig, dest);
          },
          unset: () => {
            onPremoveUnsetRef.current?.();
          },
        },
      },
      drawable: {
        enabled: true,
        visible: true,
        eraseOnClick: true,
        autoShapes: [],
      },
      draggable: {
        enabled: (interactive || allowPremove) && !viewOnly,
        showGhost: true,
      },
      selectable: {
        enabled: (interactive || allowPremove) && !viewOnly,
      },
    });
    apiRef.current = api;
    return () => {
      api.destroy();
      apiRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const api = apiRef.current;
    if (!api) return;
    const autoShapes: DrawShape[] = hintArrow
      ? [{ orig: hintArrow[0], dest: hintArrow[1], brush: 'blue' }]
      : [];

    api.set({
      fen,
      orientation,
      turnColor,
      lastMove,
      check: inCheck,
      viewOnly: false,
      animation: {
        enabled: !(viewOnly && !lastMove),
        duration: 160,
      },
      movable: {
        free: false,
        color: (interactive || allowPremove) && !viewOnly ? playerColor : undefined,
        dests: interactive && !viewOnly ? dests : new Map(),
        showDests: true,
      },
      premovable: {
        enabled: allowPremove && !viewOnly,
      },
      drawable: {
        autoShapes,
      },
      draggable: {
        enabled: (interactive || allowPremove) && !viewOnly,
        showGhost: true,
      },
      selectable: {
        enabled: (interactive || allowPremove) && !viewOnly,
      },
    });
  }, [
    fen,
    orientation,
    playerColor,
    turnColor,
    dests,
    lastMove,
    hintArrow,
    inCheck,
    interactive,
    allowPremove,
    viewOnly,
    coordinates,
  ]);

  useEffect(() => {
    const el = hostRef.current;
    if (!el) return;
    const handleWheel = (e: WheelEvent) => {
      if (!onWheelStepRef.current || Math.abs(e.deltaY) < 8) return;
      e.preventDefault();
      onWheelStepRef.current(e.deltaY > 0 ? 1 : -1);
    };
    el.addEventListener('wheel', handleWheel, { passive: false });
    return () => el.removeEventListener('wheel', handleWheel);
  }, []);

  return (
    <div className={`board-wrap theme-${boardTheme} piece-${pieceTheme} ${coordinates ? '' : 'hide-coords'}`}>
      <div ref={hostRef} className="cg-wrap" aria-label="Chessboard" />
    </div>
  );
});
