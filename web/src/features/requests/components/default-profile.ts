import type { RequestProfile } from "../api/requests-schemas.js";

type Choice = Pick<RequestProfile, "id" | "anime" | "separate_copy">;

// The profile a new request starts with, or "" when the person must choose.
// Anime takes a profile for anime, before one that keeps a separate copy. Any
// other title takes the one profile left without those for anime.
export function defaultProfileId(
  profiles: readonly Choice[],
  isAnime: boolean,
): string {
  if (isAnime) {
    const anime = profiles.filter((profile) => profile.anime);
    const first = anime.find((profile) => !profile.separate_copy) ?? anime[0];
    if (first !== undefined) {
      return first.id;
    }
  }
  return only(profiles) ?? only(profiles.filter((p) => !p.anime)) ?? "";
}

function only(profiles: readonly Choice[]): string | undefined {
  return profiles.length === 1 ? profiles[0]?.id : undefined;
}
