import { expect, it } from "@jest/globals";
import { mergePages } from "./merge-pages.js";

type Key = Readonly<{ kind: "movie" | "series"; provider_id: string }>;

it("keeps the first of each repeated title and tells kinds apart", () => {
  const movie: Key = { kind: "movie", provider_id: "1" };
  const series: Key = { kind: "series", provider_id: "1" };
  const other: Key = { kind: "movie", provider_id: "2" };
  const merged = mergePages([
    { items: [movie, other] },
    { items: [{ ...movie }, series] },
  ]);
  expect(merged).toEqual([movie, other, series]);
  expect(merged[0]).toBe(movie);
});
