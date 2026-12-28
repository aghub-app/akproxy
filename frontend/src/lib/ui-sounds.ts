import { synthesizeUiSound, type UiSound } from "./sound-engine.ts";

export type { UiSound };

const validSounds = new Set<UiSound>([
  "nav",
  "segment",
  "tap",
  "tap-soft",
  "select",
  "switch-on",
  "switch-off",
  "open",
  "close",
  "refresh",
  "copy",
  "delete",
  "undo",
  "power-on",
  "power-off",
  "theme-light",
  "theme-dark",
  "success",
  "error",
]);

const foregroundSounds = new Set<UiSound>([
  "select",
  "delete",
  "refresh",
  "copy",
  "undo",
  "success",
  "error",
  "power-on",
  "power-off",
  "theme-light",
  "theme-dark",
  "switch-on",
  "switch-off",
]);

const SAME_SOUND_DEBOUNCE_MS = 35;
const FOREGROUND_SUPPRESS_MS = 100;

let soundsEnabled = false;
const lastSoundAt = new Map<UiSound, number>();
let lastForegroundAt = 0;

export function setUiSoundsEnabled(enabled: boolean) {
  soundsEnabled = enabled;
}

export function isUiSound(value: string | null | undefined): value is UiSound {
  return Boolean(value && validSounds.has(value as UiSound));
}

export function playUiSound(name: UiSound) {
  if (!soundsEnabled) {
    return;
  }
  const now = performance.now();
  const prev = lastSoundAt.get(name) ?? 0;
  if (now - prev < SAME_SOUND_DEBOUNCE_MS) {
    return;
  }
  if ((name === "close" || name === "tap" || name === "tap-soft") && now - lastForegroundAt < FOREGROUND_SUPPRESS_MS) {
    return;
  }
  lastSoundAt.set(name, now);
  if (foregroundSounds.has(name)) {
    lastForegroundAt = now;
  }
  synthesizeUiSound(name);
}

const interactiveSelector = [
  "button",
  "a[href]",
  "[role='tab']",
  "[role='switch']",
  "[role='radio']",
  "[role='option']",
  "[role='menuitem']",
].join(",");

const overlayLifecycleSelector = [
  "[data-slot='dialog-trigger']",
  "[data-slot='dialog-close']",
  "[data-slot='alert-dialog-trigger']",
  "[data-slot='alert-dialog-close']",
  "[data-slot='popover-trigger']",
  "[data-slot='popover-close']",
  "[data-slot='menu-trigger']",
  "[data-slot='select-trigger']",
].join(",");

export type SoundTargetLike = {
  closest(selector: string): SoundTargetLike | null;
  matches(selector: string): boolean;
  getAttribute(name: string): string | null;
};

/**
 * Classifies a DOM click target into a semantic UI sound (or `null` when silent
 * or delegated to an overlay open/close lifecycle).
 */
export function resolveInteractionSound(target: SoundTargetLike): UiSound | null {
  if (target.closest("[data-sound='none']")) {
    return null;
  }
  const control = target.closest(interactiveSelector);
  if (!control) {
    return null;
  }
  if (control.matches(":disabled") || control.getAttribute("aria-disabled") === "true") {
    return null;
  }
  const explicit = control.getAttribute("data-sound");
  if (explicit === "none") {
    return null;
  }
  if (isUiSound(explicit)) {
    return explicit;
  }

  const toggle = control.closest("[role='switch']");
  if (toggle) {
    return toggle.getAttribute("aria-checked") === "true" ? "switch-on" : "switch-off";
  }

  if (control.matches(overlayLifecycleSelector)) {
    return null;
  }

  if (control.matches("[data-slot='segmented-control-item']")) {
    return "segment";
  }

  if (control.matches("[role='tab']")) {
    if (control.getAttribute("aria-selected") === "true") {
      return null;
    }
    return control.closest("[data-slot='tabs-list'][data-size='sm']") ? "segment" : "nav";
  }

  if (control.matches(".nav-item")) {
    if (control.getAttribute("aria-current") === "page") {
      return null;
    }
    return "nav";
  }

  if (control.matches("[role='menuitem'], [role='option']")) {
    return "select";
  }

  if (control.matches(".action-primary")) {
    return "tap";
  }

  return "tap-soft";
}

export function playInteractionSound(target: Element) {
  const sound = resolveInteractionSound(target);
  if (sound) {
    playUiSound(sound);
  }
}
