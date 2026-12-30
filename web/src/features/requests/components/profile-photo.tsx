import { useState, type ReactNode } from "react";
import { tmdbImageUrl } from "./detail-format.js";

// A person's photo, or a silhouette when TMDB has none or it fails to load.
// The name beside it says who it is, so the image is decorative.
export function ProfilePhoto({
  path,
  size = "w185",
}: Readonly<{ path: string; size?: "w185" | "h632" }>): ReactNode {
  const [failed, setFailed] = useState(false);
  if (path === "" || failed) {
    return (
      <span className="cast-photo cast-photo-placeholder" aria-hidden="true">
        <svg viewBox="0 0 24 24" focusable="false">
          <path d="M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8Zm-7 8a7 7 0 0 1 14 0" />
        </svg>
      </span>
    );
  }
  return (
    <img
      className="cast-photo"
      src={tmdbImageUrl(path, size)}
      alt=""
      loading="lazy"
      decoding="async"
      onError={() => {
        setFailed(true);
      }}
    />
  );
}
