import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useMediaServers } from "../features/media-servers/hooks/media-servers-queries.js";
import { useMetadataKeyPresence } from "../features/requests/hooks/requests-queries.js";

type Step = Readonly<{
  done: boolean;
  to: string;
  action: string;
  why: string;
}>;

// What a new Bloom still needs, for the administrator who can add it. It
// says nothing until both answers are in, so a finished setup never sees it
// flash by, and it is gone once every step is done.
export function SetupChecklist({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const servers = useMediaServers(accountId);
  const token = useMetadataKeyPresence(accountId, "tmdb");
  if (servers.data === undefined || token.data === undefined) {
    return null;
  }
  const steps: readonly Step[] = [
    {
      done: servers.data.pages.some((page) => page.items.length > 0),
      to: "/admin/media-servers",
      action: "Add a media server",
      why: "Bloom reads who watches what from it.",
    },
    {
      done: token.data.configured,
      to: "/admin/request-profiles",
      action: "Add a TMDB token",
      why: "Searching for titles and requesting them needs it.",
    },
  ];
  if (steps.every((step) => step.done)) {
    return null;
  }
  return (
    <section aria-labelledby="setup-heading" className="card panel">
      <h2 id="setup-heading">Finish setting up</h2>
      <ul className="setup-steps">
        {steps.map((step) => (
          <li key={step.to} className={step.done ? "setup-done" : undefined}>
            <span className="setup-mark" aria-hidden="true">
              {step.done ? "✓" : ""}
            </span>
            <span>
              {step.done ? (
                <>
                  {step.action}
                  <span className="visually-hidden">, done</span>
                </>
              ) : (
                <Link to={step.to}>{step.action}</Link>
              )}
              <span className="row-detail">{step.why}</span>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
