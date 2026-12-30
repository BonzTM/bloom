import { expect, it } from "@jest/globals";
import {
  browseParams,
  browseTitlesPath,
  readBrowseFilter,
} from "./browse-schemas.js";

it("keeps every filter through the address", () => {
  const address =
    "genres=12%2C28&year_from=1990&year_to=1999&language=fr&rating=7&runtime_min=90&runtime_max=120&providers=8%2C9&region=FR&studio=420&keyword=818&sort=rating";
  const filter = readBrowseFilter("movie", new URLSearchParams(address));
  expect(browseParams(filter).toString()).toBe(address);
});

it("sorts and deduplicates identifiers", () => {
  const params = new URLSearchParams("genres=28,12,28&genres=16");
  expect(readBrowseFilter("movie", params).genres).toEqual([12, 16, 28]);
});

it.each([
  "genres=abc",
  "year_from=1500",
  "year_to=99999",
  "language=EN",
  "rating=11",
  "rating=7.5",
  "runtime_min=0",
  "region=US",
  "studio=-1",
  "sort=revenue",
  "network=213",
])("drops %s, which the server would refuse", (address) => {
  const filter = readBrowseFilter("movie", new URLSearchParams(address));
  expect(browseParams(filter).toString()).toBe("");
});

it("drops the end of a crossed range", () => {
  const params = new URLSearchParams("year_from=2000&year_to=1990");
  expect(browseParams(readBrowseFilter("series", params)).toString()).toBe(
    "year_from=2000",
  );
});

it("links to a narrowed page", () => {
  expect(browseTitlesPath("movie")).toBe("/movies");
  expect(browseTitlesPath("series", { network: 49 })).toBe(
    "/series?network=49",
  );
});
