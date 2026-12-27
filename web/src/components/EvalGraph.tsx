import { evalToWhitePercent, formatEval, type EvalState } from '../chessUtils';

export interface EvalGraphProps {
  evalHistory: (EvalState | null)[];
  viewPly: number;
  onSelectPly: (ply: number) => void;
}

const WIDTH = 308;
const HEIGHT = 48;
const MID = HEIGHT / 2;

export function EvalGraph({ evalHistory, viewPly, onSelectPly }: EvalGraphProps) {
  const points: { ply: number; x: number; y: number; label: string }[] = [];
  const total = Math.max(1, evalHistory.length - 1);

  for (let i = 0; i < evalHistory.length; i++) {
    const ev = evalHistory[i];
    if (i === 0 && !ev) {
      points.push({ ply: 0, x: 0, y: MID, label: '0.00' });
      continue;
    }
    if (!ev) continue;
    const whitePct = evalToWhitePercent(ev);
    const x = (i / total) * WIDTH;
    const y = HEIGHT - (whitePct / 100) * HEIGHT;
    points.push({ ply: i, x, y, label: formatEval(ev) });
  }

  if (points.length < 2) return null;

  const lineD = points.map((p, idx) => `${idx === 0 ? 'M' : 'L'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
  const first = points[0];
  const last = points[points.length - 1];
  const areaD = `${lineD} L${last.x.toFixed(1)},${MID} L${first.x.toFixed(1)},${MID} Z`;

  const cursorX = Math.max(0, Math.min(WIDTH, (viewPly / total) * WIDTH));
  const activePoint = points.reduce((best, p) =>
    Math.abs(p.ply - viewPly) < Math.abs(best.ply - viewPly) ? p : best,
  );

  const handleClick = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const targetPly = Math.round(ratio * total);
    onSelectPly(targetPly);
  };

  return (
    <div className="eval-graph-wrap">
      <svg
        className="eval-graph"
        viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
        preserveAspectRatio="none"
        role="img"
        aria-label="Evaluation graph across moves"
        onClick={handleClick}
      >
        <line x1="0" y1={MID} x2={WIDTH} y2={MID} className="eval-graph-mid" />
        <path d={areaD} className="eval-graph-area" />
        <path d={lineD} className="eval-graph-line" />
        <line x1={cursorX} y1="0" x2={cursorX} y2={HEIGHT} className="eval-graph-cursor" />
        <circle cx={activePoint.x} cy={activePoint.y} r="2.8" className="eval-graph-dot" />
      </svg>
    </div>
  );
}
