export type UiSound =
  | "nav"
  | "segment"
  | "tap"
  | "tap-soft"
  | "select"
  | "switch-on"
  | "switch-off"
  | "open"
  | "close"
  | "refresh"
  | "copy"
  | "delete"
  | "undo"
  | "power-on"
  | "power-off"
  | "theme-light"
  | "theme-dark"
  | "success"
  | "error";

let audioContext: AudioContext | null = null;
let noiseBufferCache: WeakMap<AudioContext, AudioBuffer> = new WeakMap();

function getAudioContext(): AudioContext | null {
  if (typeof window === "undefined") {
    return null;
  }
  const Ctor = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!Ctor) {
    return null;
  }
  if (!audioContext) {
    audioContext = new Ctor();
  }
  return audioContext;
}

/**
 * Generates a warm pink-tilted noise buffer (Paul Kellet 3-pole filter)
 * cached once per AudioContext so woody clicks and airy panel breaths
 * sound organic rather than harsh white static.
 */
function getNoiseBuffer(ctx: AudioContext): AudioBuffer {
  const cached = noiseBufferCache.get(ctx);
  if (cached) {
    return cached;
  }
  const length = Math.ceil(ctx.sampleRate * 0.25);
  const buffer = ctx.createBuffer(1, length, ctx.sampleRate);
  const channel = buffer.getChannelData(0);
  let b0 = 0;
  let b1 = 0;
  let b2 = 0;
  for (let i = 0; i < length; i++) {
    const white = Math.random() * 2 - 1;
    b0 = 0.99765 * b0 + white * 0.099046;
    b1 = 0.963 * b1 + white * 0.2965164;
    b2 = 0.57 * b2 + white * 1.0526913;
    channel[i] = (b0 + b1 + b2 + white * 0.1848) * 0.24;
  }
  noiseBufferCache.set(ctx, buffer);
  return buffer;
}

type ToneSpec = {
  type?: OscillatorType;
  freq: number;
  freqEnd?: number;
  start?: number;
  attack?: number;
  decay: number;
  gain: number;
  jitter?: number;
};

function scheduleTone(ctx: AudioContext, dest: AudioNode, now: number, spec: ToneSpec) {
  const t0 = now + (spec.start ?? 0);
  const attack = spec.attack ?? 0.002;
  const tPeak = t0 + attack;
  const tEnd = tPeak + spec.decay;
  const scale = spec.jitter ?? 1;

  const osc = ctx.createOscillator();
  const gain = ctx.createGain();
  osc.type = spec.type ?? "sine";
  osc.frequency.setValueAtTime(spec.freq * scale, t0);
  if (spec.freqEnd !== undefined) {
    osc.frequency.exponentialRampToValueAtTime(Math.max(20, spec.freqEnd * scale), tEnd);
  }

  gain.gain.setValueAtTime(0.0001, t0);
  gain.gain.linearRampToValueAtTime(spec.gain, tPeak);
  gain.gain.exponentialRampToValueAtTime(0.0001, tEnd);

  osc.connect(gain);
  gain.connect(dest);
  osc.start(t0);
  osc.stop(tEnd + 0.01);
}

type NoiseSpec = {
  start?: number;
  attack?: number;
  decay: number;
  gain: number;
  filterType: BiquadFilterType;
  freq: number;
  freqEnd?: number;
  q?: number;
};

function scheduleNoise(ctx: AudioContext, dest: AudioNode, now: number, spec: NoiseSpec) {
  const t0 = now + (spec.start ?? 0);
  const attack = spec.attack ?? 0.0015;
  const tPeak = t0 + attack;
  const tEnd = tPeak + spec.decay;

  const source = ctx.createBufferSource();
  source.buffer = getNoiseBuffer(ctx);

  const filter = ctx.createBiquadFilter();
  filter.type = spec.filterType;
  filter.frequency.setValueAtTime(spec.freq, t0);
  if (spec.freqEnd !== undefined) {
    filter.frequency.exponentialRampToValueAtTime(Math.max(40, spec.freqEnd), tEnd);
  }
  if (spec.q !== undefined) {
    filter.Q.setValueAtTime(spec.q, t0);
  }

  const gain = ctx.createGain();
  gain.gain.setValueAtTime(0.0001, t0);
  gain.gain.linearRampToValueAtTime(spec.gain, tPeak);
  gain.gain.exponentialRampToValueAtTime(0.0001, tEnd);

  source.connect(filter);
  filter.connect(gain);
  gain.connect(dest);
  source.start(t0, Math.random() * 0.05);
  source.stop(tEnd + 0.01);
}

type Recipe = (ctx: AudioContext, dest: AudioNode, now: number, jitter: number) => void;

const recipes: Record<UiSound, Recipe> = {
  // Soft matte low-mid tick for top navigation & page-level tabs
  nav(ctx, dest, now, jitter) {
    scheduleTone(ctx, dest, now, { freq: 380, freqEnd: 255, attack: 0.003, decay: 0.028, gain: 0.075, jitter });
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 1100, q: 1.2, attack: 0.002, decay: 0.012, gain: 0.022 });
  },

  // Warm woody snick for segmented controls & compact tabs
  segment(ctx, dest, now, jitter) {
    scheduleTone(ctx, dest, now, { type: "triangle", freq: 215, freqEnd: 122, attack: 0.0015, decay: 0.034, gain: 0.13, jitter });
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 1650, q: 3.0, attack: 0.001, decay: 0.016, gain: 0.065 });
  },

  // Weighty tactile press for primary action buttons
  tap(ctx, dest, now, jitter) {
    scheduleTone(ctx, dest, now, { freq: 152, freqEnd: 76, attack: 0.002, decay: 0.05, gain: 0.18, jitter });
    scheduleTone(ctx, dest, now, { freq: 1180, freqEnd: 640, attack: 0.001, decay: 0.02, gain: 0.06, jitter });
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 2200, q: 2.4, attack: 0.001, decay: 0.014, gain: 0.042 });
  },

  // Featherlight micro-tap for outline/ghost buttons & links
  "tap-soft"(ctx, dest, now, jitter) {
    scheduleTone(ctx, dest, now, { freq: 920, freqEnd: 660, attack: 0.0015, decay: 0.024, gain: 0.065, jitter });
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 2600, q: 2.2, attack: 0.001, decay: 0.012, gain: 0.032 });
  },

  // Crisp glassy confirm for menu & select options
  select(ctx, dest, now, jitter) {
    scheduleTone(ctx, dest, now, { freq: 240, freqEnd: 160, attack: 0.0015, decay: 0.022, gain: 0.06, jitter });
    scheduleTone(ctx, dest, now, { freq: 1175, freqEnd: 1480, attack: 0.002, decay: 0.04, gain: 0.075, jitter });
  },

  // Rising mechanical switch throw (D5 -> A5)
  "switch-on"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 105, freqEnd: 155, attack: 0.002, decay: 0.032, gain: 0.11 });
    scheduleTone(ctx, dest, now, { freq: 587.33, attack: 0.002, decay: 0.048, gain: 0.085 });
    scheduleTone(ctx, dest, now, { freq: 880, start: 0.026, attack: 0.002, decay: 0.072, gain: 0.095 });
  },

  // Falling mechanical switch throw (F#5 -> B4)
  "switch-off"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 135, freqEnd: 82, attack: 0.002, decay: 0.032, gain: 0.10 });
    scheduleTone(ctx, dest, now, { freq: 739.99, attack: 0.002, decay: 0.042, gain: 0.07 });
    scheduleTone(ctx, dest, now, { freq: 493.88, start: 0.024, attack: 0.002, decay: 0.064, gain: 0.078 });
  },

  // Silky brief upward breath for opening dialogs, popovers, menus, selects
  open(ctx, dest, now) {
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 920, freqEnd: 2300, q: 1.5, attack: 0.014, decay: 0.082, gain: 0.042 });
    scheduleTone(ctx, dest, now, { freq: 440, freqEnd: 659.25, attack: 0.012, decay: 0.074, gain: 0.045 });
  },

  // Gentle settling shut for closing overlays
  close(ctx, dest, now) {
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 1480, freqEnd: 560, q: 1.4, attack: 0.008, decay: 0.066, gain: 0.038 });
    scheduleTone(ctx, dest, now, { freq: 420, freqEnd: 261.63, attack: 0.006, decay: 0.062, gain: 0.048 });
  },

  // Light upward micro-arpeggio for refresh / update checks (D5 -> F#5 -> A5)
  refresh(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 587.33, attack: 0.002, decay: 0.048, gain: 0.062 });
    scheduleTone(ctx, dest, now, { freq: 739.99, start: 0.032, attack: 0.002, decay: 0.052, gain: 0.068 });
    scheduleTone(ctx, dest, now, { freq: 880, start: 0.064, attack: 0.002, decay: 0.068, gain: 0.074 });
  },

  // Featherlight tactile paper-lift + crisp D5->A5 micro-snap for clipboard copy
  copy(ctx, dest, now, jitter) {
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 1450, q: 2.0, attack: 0.001, decay: 0.012, gain: 0.026 });
    scheduleTone(ctx, dest, now, { freq: 587.33, attack: 0.0015, decay: 0.022, gain: 0.052, jitter });
    scheduleTone(ctx, dest, now, { freq: 880, start: 0.028, attack: 0.0015, decay: 0.04, gain: 0.06, jitter });
  },

  // Muted low thud + soft paper rustle for deletion
  delete(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 155, freqEnd: 58, attack: 0.002, decay: 0.088, gain: 0.19 });
    scheduleNoise(ctx, dest, now, { filterType: "bandpass", freq: 820, freqEnd: 410, q: 1.4, attack: 0.003, decay: 0.064, gain: 0.078 });
  },

  // Elastic spring-back for undo actions
  undo(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 440, freqEnd: 659.25, attack: 0.002, decay: 0.048, gain: 0.078 });
    scheduleTone(ctx, dest, now, { freq: 587.33, start: 0.042, attack: 0.002, decay: 0.074, gain: 0.085 });
  },

  // Warm harmonic bloom for local proxy starting / restarting (D4 -> A4 -> D5)
  "power-on"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 293.66, attack: 0.006, decay: 0.145, gain: 0.092 });
    scheduleTone(ctx, dest, now, { freq: 440, start: 0.022, attack: 0.006, decay: 0.155, gain: 0.082 });
    scheduleTone(ctx, dest, now, { freq: 587.33, start: 0.048, attack: 0.006, decay: 0.185, gain: 0.078 });
  },

  // Calm power-down settle for local proxy stopping (A4 -> D4)
  "power-off"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 440, freqEnd: 392, attack: 0.005, decay: 0.095, gain: 0.082 });
    scheduleTone(ctx, dest, now, { freq: 293.66, freqEnd: 246.94, start: 0.036, attack: 0.006, decay: 0.14, gain: 0.09 });
  },

  // Bright airy dawn sparkle for switching to light theme
  "theme-light"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 880, attack: 0.004, decay: 0.095, gain: 0.068 });
    scheduleTone(ctx, dest, now, { freq: 1174.66, start: 0.032, attack: 0.004, decay: 0.125, gain: 0.072 });
  },

  // Warm velvet dusk hum for switching to dark theme
  "theme-dark"(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 369.99, attack: 0.005, decay: 0.095, gain: 0.082 });
    scheduleTone(ctx, dest, now, { freq: 293.66, start: 0.034, attack: 0.006, decay: 0.135, gain: 0.088 });
  },

  // Calm major chime for success toasts (D5 -> A5 + faint D6 shimmer)
  success(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { freq: 587.33, attack: 0.003, decay: 0.11, gain: 0.082 });
    scheduleTone(ctx, dest, now, { freq: 880, start: 0.052, attack: 0.003, decay: 0.165, gain: 0.09 });
    scheduleTone(ctx, dest, now, { freq: 1174.66, start: 0.052, attack: 0.005, decay: 0.12, gain: 0.032 });
  },

  // Calm muted minor double wood-tap for error toasts (zero harsh buzz)
  error(ctx, dest, now) {
    scheduleTone(ctx, dest, now, { type: "triangle", freq: 329.63, freqEnd: 311.13, attack: 0.003, decay: 0.072, gain: 0.115 });
    scheduleTone(ctx, dest, now, { type: "triangle", freq: 261.63, freqEnd: 246.94, start: 0.068, attack: 0.003, decay: 0.112, gain: 0.125 });
  },
};

const jitteredSounds = new Set<UiSound>(["nav", "segment", "tap", "tap-soft", "select", "copy"]);

export function synthesizeUiSound(name: UiSound): void {
  const ctx = getAudioContext();
  if (!ctx) {
    return;
  }
  const run = () => {
    const master = ctx.createGain();
    master.gain.value = 0.85;
    master.connect(ctx.destination);
    const jitter = jitteredSounds.has(name) ? 0.985 + Math.random() * 0.03 : 1;
    recipes[name](ctx, master, ctx.currentTime, jitter);
  };
  if (ctx.state === "suspended") {
    void ctx.resume().then(run).catch(() => {
      // Autoplay can reject before the first user gesture.
    });
    return;
  }
  run();
}
