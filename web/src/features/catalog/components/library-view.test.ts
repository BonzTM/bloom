import { describe, expect, it } from "@jest/globals";
import {
  catalogItemsParams,
  cleanName,
  libraryViewParams,
  MAX_NAME_SEARCH,
  readLibraryView,
} from "./library-view.js";

const read = (query: string) => readLibraryView(new URLSearchParams(query));

describe("the library view in the address", () => {
  it("shows titles by name with no parameters, and writes none back", () => {
    const view = read("");
    expect(view).toEqual({
      type: "",
      name: "",
      removed: false,
      sort: "name",
      order: "asc",
      stale: 90,
    });
    expect(libraryViewParams(view)).toEqual({});
    expect(catalogItemsParams(view)).toMatchObject({
      titlesOnly: true,
      itemType: "",
    });
  });

  it("round-trips a full view", () => {
    const query =
      "type=Episode&q=pilot&removed=1&sort=plays&order=asc&stale=365";
    expect(new URLSearchParams(libraryViewParams(read(query))).toString()).toBe(
      query,
    );
  });

  it("falls back to defaults for values the page does not offer", () => {
    expect(read("sort=size&order=up&stale=7&removed=yes")).toEqual(read(""));
    expect(read("sort=plays").order).toBe("desc");
  });

  it("asks for every item without a type or scope", () => {
    expect(catalogItemsParams(read("type=all"))).toMatchObject({
      titlesOnly: false,
      itemType: "",
    });
  });

  it("keeps a search inside the server's limit", () => {
    expect(cleanName("  a\u0000b  ")).toBe("a b");
    expect(cleanName("x".repeat(500))).toHaveLength(MAX_NAME_SEARCH);
    const cut = cleanName("x".repeat(MAX_NAME_SEARCH - 1) + "😀");
    expect(cut).toBe("x".repeat(MAX_NAME_SEARCH - 1));
    expect(
      new TextEncoder().encode(cleanName("漢".repeat(500))).length,
    ).toBeLessThanOrEqual(200);
  });
});
