// Subtle synthesized chess piece sounds using Web Audio API (zero external audio files).
export type SoundKind = 'move' | 'capture' | 'castle' | 'check' | 'gameOver' | 'lowTime';

let audioCtx: AudioContext | null = null;

function getContext(): AudioContext | null {
  if (typeof window === 'undefined') return null;
  const Ctx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!Ctx) return null;
  if (!audioCtx) {
    audioCtx = new Ctx();
  }
  if (audioCtx.state === 'suspended') {
    void audioCtx.resume().catch(() => {});
  }
  return audioCtx;
}

function playWoodClick(ctx: AudioContext, time: number, freq: number, gainPeak: number, duration: number) {
  const osc = ctx.createOscillator();
  const gain = ctx.createGain();
  osc.type = 'triangle';
  osc.frequency.setValueAtTime(freq, time);
  osc.frequency.exponentialRampToValueAtTime(Math.max(55, freq * 0.42), time + duration);

  gain.gain.setValueAtTime(0.0001, time);
  gain.gain.linearRampToValueAtTime(gainPeak, time + 0.004);
  gain.gain.exponentialRampToValueAtTime(0.0001, time + duration);

  osc.connect(gain);
  gain.connect(ctx.destination);
  osc.start(time);
  osc.stop(time + duration + 0.01);
}

function playNoiseBurst(ctx: AudioContext, time: number, filterFreq: number, gainPeak: number, duration: number) {
  const len = Math.max(1, Math.floor(ctx.sampleRate * duration));
  const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
  const data = buffer.getChannelData(0);
  for (let i = 0; i < len; i++) {
    data[i] = (Math.random() * 2 - 1) * Math.exp(-i / (len * 0.28));
  }
  const src = ctx.createBufferSource();
  src.buffer = buffer;

  const filter = ctx.createBiquadFilter();
  filter.type = 'bandpass';
  filter.frequency.setValueAtTime(filterFreq, time);
  filter.Q.setValueAtTime(1.2, time);

  const gain = ctx.createGain();
  gain.gain.setValueAtTime(gainPeak, time);
  gain.gain.exponentialRampToValueAtTime(0.0001, time + duration);

  src.connect(filter);
  filter.connect(gain);
  gain.connect(ctx.destination);
  src.start(time);
}

export function playSound(kind: SoundKind, enabled: boolean) {
  if (!enabled) return;
  const ctx = getContext();
  if (!ctx) return;
  const now = ctx.currentTime;

  try {
    switch (kind) {
      case 'move':
        playWoodClick(ctx, now, 210, 0.11, 0.055);
        playNoiseBurst(ctx, now, 1100, 0.05, 0.032);
        break;
      case 'capture':
        playWoodClick(ctx, now, 165, 0.15, 0.075);
        playNoiseBurst(ctx, now, 850, 0.11, 0.055);
        break;
      case 'castle':
        playWoodClick(ctx, now, 220, 0.1, 0.05);
        playWoodClick(ctx, now + 0.095, 195, 0.1, 0.055);
        break;
      case 'check':
        playWoodClick(ctx, now, 280, 0.12, 0.06);
        playWoodClick(ctx, now + 0.06, 440, 0.06, 0.09);
        break;
      case 'gameOver':
        playWoodClick(ctx, now, 260, 0.11, 0.14);
        playWoodClick(ctx, now + 0.12, 196, 0.11, 0.22);
        break;
      case 'lowTime':
        playWoodClick(ctx, now, 520, 0.06, 0.035);
        playWoodClick(ctx, now + 0.14, 520, 0.05, 0.035);
        break;
    }
  } catch {
    // Audio playback may be blocked by browser policies before user gesture.
  }
}
