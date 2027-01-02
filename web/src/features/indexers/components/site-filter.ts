import type { AvailableSite } from "../api/indexer-schemas.js";

export type SiteFilter = Readonly<{
  name: string;
  type: string;
  language: string;
  // Also the sites that Bloom cannot use yet.
  withProblems: boolean;
}>;

export const NO_FILTER: SiteFilter = {
  name: "",
  type: "",
  language: "",
  withProblems: false,
};

export function filterSites(
  sites: readonly AvailableSite[],
  { name, type, language, withProblems }: SiteFilter,
): readonly AvailableSite[] {
  const words = fold(name).split(/\s+/).filter(Boolean);
  return sites.filter(
    (site) =>
      (withProblems || site.problem === undefined) &&
      (type === "" || site.type === type) &&
      (language === "" || site.language === language) &&
      words.every((word) => fold(`${site.name} ${site.id}`).includes(word)),
  );
}

// Each value once, in order, for a choice.
export function valuesOf(
  sites: readonly AvailableSite[],
  key: "type" | "language",
): readonly string[] {
  return [...new Set(sites.flatMap((site) => site[key] ?? []))].sort();
}

function fold(text: string): string {
  return text.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase();
}
