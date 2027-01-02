import type { ReactNode } from "react";
import { When } from "../../../components/when.js";
import type { DefinitionUpdate, IndexerSite } from "../api/indexer-schemas.js";

// What went wrong with the newer definition. The login can be right: it works with the copy.
const REASONS: Readonly<Record<string, string>> = {
  unauthorized: "the site refuses the stored login with it",
  needs_cookie: "the site does not know the stored cookie with it",
  empty: "it finds nothing at the site",
  signed_out: "the site does not know Bloom any more",
  login_not_found: "it does not find the login that the copy finds",
  gap_too_long: "it wants longer pauses than Bloom can test",
  malformed: "Bloom cannot read the answer of the site with it",
  rejected: "the site refuses the search with it",
  too_large: "the answer of the site is too large with it",
  timeout: "the site took too long to answer",
  unavailable: "the site does not answer",
  limited: "the site wants no more calls for now",
};

function reasonText({ reason, host }: DefinitionUpdate): string {
  return reason === "host_not_allowed"
    ? `it leads to ${host ?? "another host"}, which you have not allowed`
    : (REASONS[reason ?? ""] ?? "the try failed");
}

// An operator has to look at these themselves.
export function needsReview({ definition }: IndexerSite): boolean {
  const state = definition?.update?.state;
  return (
    state === "moved" ||
    state === "settings" ||
    asksToSignIn(definition?.update)
  );
}

// Only the review of an operator may sign in with a newer definition.
function asksToSignIn(update: DefinitionUpdate | undefined): boolean {
  return (
    (update?.state === "waiting" && update.reason === "signed_out") ||
    (update?.state === "broken" && update.reason === "login_not_found")
  );
}

export function canTryAgain({ definition }: IndexerSite): boolean {
  return definition?.update?.state === "broken";
}

// Why a site is not on the newest definition. It is no failure, so it stands below the others.
export function SiteUpdate({
  update,
}: Readonly<{ update: DefinitionUpdate }>): ReactNode {
  const from = update.source ?? "an uploaded file";
  return (
    <span className="row-detail">
      <UpdateText update={update} /> The site goes on with its own copy. The
      newer one is version {update.version} from {from}.
    </span>
  );
}

function UpdateText({
  update,
}: Readonly<{ update: DefinitionUpdate }>): ReactNode {
  if (asksToSignIn(update)) {
    return update.state === "waiting"
      ? "The site does not know Bloom any more, and a newer definition is there. When Bloom cannot sign in with its copy, review the newer one, and Bloom signs in with it once."
      : "A newer definition does not find the login that the copy finds. Review it, and Bloom signs in with it once.";
  }
  switch (update.state) {
    case "waiting":
      return update.reason === undefined ? (
        "Bloom tries a newer definition soon."
      ) : (
        <>
          Bloom could not try a newer definition: {reasonText(update)}.
          {update.next_at === undefined ? null : (
            <>
              {" "}
              Next try: <When at={update.next_at} />.
            </>
          )}
        </>
      );
    case "broken":
      return `A newer definition does not work: ${reasonText(update)}.`;
    case "moved":
      return `The site has another address in a newer definition${update.address === undefined ? "" : `: ${update.address}`}. Bloom sends nothing there before you have reviewed it.`;
    case "settings":
      return "A newer definition asks for other settings.";
    case "gone":
      return "The definitions in use do not have this site any more.";
    case "unusable":
      return "This version of Bloom cannot use a newer definition.";
    default:
      return "A newer definition is not in use yet.";
  }
}
