import { describe, expect, it } from "@jest/globals";
import { defaultProfileId } from "./default-profile.js";

const ordinary = { id: "ordinary", anime: false, separate_copy: false };
const second = { id: "second", anime: false, separate_copy: false };
const anime = { id: "anime", anime: true, separate_copy: false };
const anime4k = { id: "anime-4k", anime: true, separate_copy: true };

// Spec 0003 AC-1.
describe("defaultProfileId", () => {
  it.each([
    ["anime takes the anime profile", [ordinary, anime], true, "anime"],
    [
      "anime prefers the ordinary copy over a separate one",
      [anime4k, ordinary, anime],
      true,
      "anime",
    ],
    [
      "anime takes a separate copy when it is the only anime profile",
      [ordinary, anime4k],
      true,
      "anime-4k",
    ],
    ["anime without an anime profile", [ordinary, second], true, ""],
    ["anime with one ordinary profile", [ordinary], true, "ordinary"],
    [
      "an ordinary title skips the anime profile",
      [anime, ordinary],
      false,
      "ordinary",
    ],
    [
      "an ordinary title with several profiles is a choice",
      [ordinary, second, anime],
      false,
      "",
    ],
    ["the only profile there is", [anime], false, "anime"],
    ["no profile", [], false, ""],
  ])("%s", (_name, profiles, isAnime, want) => {
    expect(defaultProfileId(profiles, isAnime)).toBe(want);
  });
});
