import { useSyncExternalStore } from "react";

const TICK_MS = 60_000;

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

function snapshot(): number {
  // Nobody was listening while the clock stood still, or it was changed.
  const actual = Date.now();
  if (Math.abs(actual - now) >= TICK_MS) {
    now = actual;
  }
  return now;
}

export function useNow(): number {
  return useSyncExternalStore(subscribe, snapshot);
}
