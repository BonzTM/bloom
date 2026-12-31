import type { ImportSource, ImportState } from "../api/imports-schemas.js";

const SOURCE_LABELS: Readonly<Record<ImportSource, string>> = {
  playback_reporting: "Playback Reporting",
  statistics_backup: "Statistics backup",
  bloom_export: "Bloom export",
  jellyfin_userdata: "Media server watched marks",
};

const STATE_LABELS: Readonly<Record<ImportState, string>> = {
  pending: "Waiting",
  running: "Running",
  completed: "Completed",
  failed: "Failed",
  cancelled: "Cancelled",
};

const STATE_BADGES: Readonly<Record<ImportState, string>> = {
  pending: "badge-neutral",
  running: "badge-warning",
  completed: "badge-success",
  failed: "badge-danger",
  cancelled: "badge-neutral",
};

export function sourceLabel(source: ImportSource): string {
  return SOURCE_LABELS[source];
}

export function stateLabel(state: ImportState): string {
  return STATE_LABELS[state];
}

export function stateBadgeClass(state: ImportState): string {
  return `badge ${STATE_BADGES[state]}`;
}
