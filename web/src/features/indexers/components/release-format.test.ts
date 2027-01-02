import { expect, it } from "@jest/globals";
import { sizeText, textBytes, titleQuery } from "./release-format.js";

it.each([
  [undefined, ""],
  [0, "0 B"],
  [999, "999 B"],
  [1_500, "1.5 KB"],
  [734_003_200, "734 MB"],
  [25_000_000_000, "25 GB"],
  [3_200_000_000_000, "3.2 TB"],
])("writes %s bytes as %j", (bytes, text) => {
  expect(sizeText(bytes)).toBe(text);
});

it("sends only what the server takes of a title", () => {
  const title = {
    kind: "series" as const,
    provider_id: "1",
    title: "ö".repeat(150),
    year: 0,
    details: { imdb_id: "", tvdb_id: "81189" },
  };
  const query = titleQuery(title);
  expect(textBytes(query.text ?? "")).toBe(200);
  expect(query).toEqual({
    kind: "series",
    text: query.text,
    tmdb_id: "1",
    tvdb_id: "81189",
  });
  expect(titleQuery({ ...title, kind: "movie" })).not.toHaveProperty("tvdb_id");
});
