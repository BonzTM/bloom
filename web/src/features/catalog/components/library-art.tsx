import { useState, type ReactNode } from "react";
import { itemImageUrl } from "../../playback/api/item-image.js";

const ART_WIDTH = 640;

// One shape per kind of library; anything else gets the stack of shelves.
const ICON_PATHS: Readonly<Record<string, string>> = {
  movies: "M4 5h16v14H4zM8 5v14M16 5v14M4 9.5h4M4 14.5h4M16 9.5h4M16 14.5h4",
  tvshows: "M4 7h16v11H4zM9 21h6M8 3l4 4 4-4",
  music:
    "M9 18V6l10-2v12M9 18a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0Zm10-2a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0Z",
  books:
    "M12 6c-2-1.5-5-2-8-2v14c3 0 6 .5 8 2 2-1.5 5-2 8-2V4c-3 0-6 .5-8 2Zm0 0v14",
};
const SHELVES = "M5 4v16M9 4v16M13 5l4 15M3 20h18";

// The library's own artwork from the media server, or an icon for its kind
// when there is none. The card names the library, so this is decorative.
export function LibraryArt({
  serverId,
  libraryId,
  type,
}: Readonly<{ serverId: string; libraryId: string; type: string }>): ReactNode {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <span
        className="item-image item-image-wide item-image-placeholder"
        aria-hidden="true"
      >
        <svg viewBox="0 0 24 24" className="library-icon">
          <path d={ICON_PATHS[type] ?? SHELVES} />
        </svg>
      </span>
    );
  }
  return (
    <img
      className="item-image item-image-wide"
      src={itemImageUrl(serverId, libraryId, "Primary", ART_WIDTH)}
      alt=""
      loading="lazy"
      decoding="async"
      onError={() => {
        setFailed(true);
      }}
    />
  );
}
