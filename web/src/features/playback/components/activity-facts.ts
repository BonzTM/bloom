import type { ActivityFilter } from "../api/playback-schemas.js";
import type { FilterOptions } from "./activity-filter-options.js";
import { instantToDay } from "./activity-filter-url.js";
import { transcodeReasonText } from "./transcode-reasons.js";
import { playMethodLabel } from "./watch-format.js";

const SOURCE_LABELS: Readonly<Record<string, string>> = {
  poll: "Polled",
  websocket: "Live",
  webhook: "Webhook",
  import: "Imported",
};

export function sourceLabel(source: string): string {
  return SOURCE_LABELS[source] ?? source;
}

const IMPORT_SOURCE_LABELS: Readonly<Record<string, string>> = {
  playback_reporting: "Playback Reporting",
  statistics_backup: "Statistics backup",
  bloom_export: "Bloom export",
  jellyfin_userdata: "Media server watched marks",
};

export function importSourceLabel(source: string): string {
  return IMPORT_SOURCE_LABELS[source] ?? source;
}

export type ActivityFact = Readonly<{
  key: keyof ActivityFilter;
  label: string;
  value: string;
}>;

// Each filter in force, named the way a person would say it.
export function activityFacts(
  filter: ActivityFilter,
  options: FilterOptions,
): readonly ActivityFact[] {
  const named = (
    choices: readonly { id: string; name: string }[],
    id: string,
  ): string => choices.find((choice) => choice.id === id)?.name ?? id;
  const inScope = (choices: FilterOptions["people"]): FilterOptions["people"] =>
    choices.filter(
      (choice) =>
        filter.mediaServerId === undefined ||
        choice.serverId === filter.mediaServerId,
    );
  const describe: Readonly<
    Record<keyof ActivityFilter, readonly [string, (value: string) => string]>
  > = {
    mediaUserId: ["Person", (v) => named(inScope(options.people), v)],
    libraryId: ["Library", (v) => named(inScope(options.libraries), v)],
    mediaServerId: ["Server", (v) => named(options.servers, v)],
    q: ["Title", (v) => v],
    client: ["Client", (v) => v],
    deviceId: ["Device", (v) => named(options.devices, v)],
    itemType: ["Type", (v) => v],
    playMethod: [
      "Delivery",
      () => playMethodLabel(filter.playMethod ?? "unknown"),
    ],
    transcodeReason: ["Because", transcodeReasonText],
    source: ["Source", sourceLabel],
    importSource: ["Imported from", importSourceLabel],
    startedAfter: ["From", (v) => instantToDay(v, false)],
    startedBefore: ["To", (v) => instantToDay(v, true)],
  };
  const facts: ActivityFact[] = [];
  for (const [key, [label, format]] of Object.entries(describe) as [
    keyof ActivityFilter,
    readonly [string, (value: string) => string],
  ][]) {
    const value = filter[key];
    if (value !== undefined) {
      facts.push({ key, label, value: format(value) });
    }
  }
  return facts;
}
