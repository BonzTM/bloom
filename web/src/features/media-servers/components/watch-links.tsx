import type { ReactNode } from "react";
import type { WatchLink } from "../api/watch-links.js";

// One action per media server that holds the title. Each opens the server's
// own client in a new tab. The first is the page's main action.
export function WatchLinks({
  links,
}: Readonly<{ links: readonly WatchLink[] }>): ReactNode {
  return links.map((link, index) => (
    <a
      key={link.url}
      className={index === 0 ? "btn btn-primary" : "btn"}
      href={link.url}
      target="_blank"
      rel="noopener noreferrer"
    >
      Watch on {link.server_name}
    </a>
  ));
}
