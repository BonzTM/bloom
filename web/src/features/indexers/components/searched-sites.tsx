import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import type { SearchedSite } from "../api/release-schemas.js";
import {
  countText,
  failureText,
  needsOperator,
  skippedText,
} from "./release-format.js";

// What came of the search at each site. What Bloom decided itself says so.
export function SearchedSites({
  sites,
  mayChangeSites,
}: Readonly<{
  sites: readonly SearchedSite[];
  mayChangeSites: boolean;
}>): ReactNode {
  return (
    <ul className="searched-sites" aria-label="Sites">
      {sites.map((site) => (
        <li key={site.id}>
          <span className="searched-site-name">{site.name}</span>{" "}
          <SiteState site={site} />
          {needsOperator(site) ? (
            <span className="row-detail">
              {mayChangeSites ? (
                <Link to="/admin/indexers">Change the site</Link>
              ) : (
                "Somebody who may change the settings of Bloom can repair this."
              )}
            </span>
          ) : null}
        </li>
      ))}
    </ul>
  );
}

function SiteState({ site }: Readonly<{ site: SearchedSite }>): ReactNode {
  switch (site.state) {
    case "searching":
      return <span className="badge badge-info">Searching…</span>;
    case "done":
      return (
        <>
          <span
            className={
              site.found === 0 ? "badge badge-neutral" : "badge badge-success"
            }
          >
            {site.found === 0
              ? "Nothing found"
              : countText(site.found, "result", "results")}
          </span>
          <Detail>{skippedText(site.skipped)}</Detail>
        </>
      );
    case "failed":
      return (
        <>
          <span className="badge badge-danger">Failed</span>
          <Detail>{failureText(site)}</Detail>
        </>
      );
    case "stopped":
      return (
        <>
          <span className="badge badge-warning">Stopped</span>
          <Detail>
            Indexers or this site was turned off or changed, or Bloom stopped.
          </Detail>
        </>
      );
    default:
      return (
        <>
          <span className="badge badge-warning">Not asked</span>
          <span className="row-detail">
            <NotAsked site={site} />
          </span>
        </>
      );
  }
}

// Why Bloom made no call.
function NotAsked({ site }: Readonly<{ site: SearchedSite }>): ReactNode {
  const until =
    site.until === undefined ? null : (
      <>
        {" "}
        The next search can start <When at={site.until} />.
      </>
    );
  switch (site.state) {
    case "waits":
      return (
        <>
          Bloom waits after a failure. {failureText(site)}
          {until}
        </>
      );
    case "daily_limit":
      return <>The daily limit of searches is reached.{until}</>;
    case "no_search":
      return "The site offers no search for this.";
    case "busy":
      if (site.reason === "signed_in_again") {
        return "Bloom had to sign in at the site first. Search once more.";
      }
      if (site.reason === "bot_check_running") {
        return "The helper is still at the bot check of the site. Search once more.";
      }
      return "Other calls to the site took the whole time.";
    default:
      return "Bloom could not ask the site.";
  }
}

function Detail({ children }: Readonly<{ children: string }>): ReactNode {
  return children === "" ? null : (
    <span className="row-detail">{children}</span>
  );
}
