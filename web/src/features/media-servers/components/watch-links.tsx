import type { ReactNode } from "react";
import type { WatchLink } from "../api/watch-links.js";

// One action per media server that holds the title. Each opens the server's
// own client in a new tab.
export function WatchLinks({
  links,
}: Readonly<{ links: readonly WatchLink[] }>): ReactNode {
  return links.map((link) => (
    <a
      key={link.url}
      className="btn btn-primary"
      href={link.url}
      target="_blank"
      rel="noopener noreferrer"
    >
      Watch on {link.server_name}
    </a>
  ));
}
