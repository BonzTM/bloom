import { useSyncExternalStore } from "react";

const TICK_MS = 60_000;
// How far the clock of the server may be ahead.
const AHEAD_MS = 5_000;

// One clock for the whole page, a minute at a time, so every "3 min ago" on
// it moves together and nothing re-renders in between.
let now = Date.now();
let timer: ReturnType<typeof setInterval> | undefined;
const listeners = new Set<() => void>();

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  timer ??= setInterval(() => {
    now = Date.now();
    listeners.forEach((notify) => {
      notify();
    });
  }, TICK_MS);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

function snapshot(moment: number): number {
  // Nobody was listening while the clock stood still, or it was changed.
  const actual = Date.now();
  if (Math.abs(actual - now) >= TICK_MS) {
    now = actual;
  }
  // The moment came after the last tick, so for it the clock is already there.
  return moment > now && moment <= actual + AHEAD_MS ? moment : now;
}

// The clock of the page, in milliseconds. Who shows a moment names it, so that a fresh one
// is not in the future.
export function useNow(moment = 0): number {
  return useSyncExternalStore(subscribe, () => snapshot(moment));
}
