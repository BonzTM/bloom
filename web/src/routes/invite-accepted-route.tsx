import type { ReactNode } from "react";
import { Link, useLocation } from "react-router-dom";
import { acceptedInviteSchema } from "../features/invites/api/invites-schemas.js";
import { HelpText } from "../features/media-servers/components/help-text.js";
import { ServerSignInHelp } from "../features/media-servers/components/server-sign-in-help.js";
import { mediaSignInPath } from "./media-sign-in-path.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export const INVITE_ACCEPTED_PATH = "/invite/accepted";

// The confirmation after an invite was accepted, at an address that carries
// no invite code. The details travel in router state; arriving here without
// them (a reload, a bookmark) still gets a truthful, if plainer, answer.
export default function InviteAcceptedRoute(): ReactNode {
  usePageTitle(pageTitle("Account ready"));
  const location = useLocation();
  const accepted = acceptedFromState(location.state);
  return (
    <div className="narrow">
      <h1>Your account is ready</h1>
      {accepted === undefined ? (
        <p role="status">
          Sign in to your media server with the username and password you chose.
        </p>
      ) : (
        <ServerSignInHelp
          name={accepted.media_server_name}
          username={accepted.username}
          url={accepted.media_server_url}
          announce
        />
      )}
      {accepted?.sign_in_media_server_id === undefined ? (
        <p>
          <Link to="/">Back to Bloom</Link>
        </p>
      ) : (
        <p>
          The same username and password work here:{" "}
          <Link to={mediaSignInPath(accepted.sign_in_media_server_id)}>
            Sign in to Bloom
          </Link>
          .
        </p>
      )}
      {accepted?.signup_help === undefined ? null : (
        <HelpText text={accepted.signup_help} />
      )}
    </div>
  );
}

function acceptedFromState(state: unknown) {
  if (typeof state !== "object" || state === null || !("accepted" in state)) {
    return undefined;
  }
  const parsed = acceptedInviteSchema.safeParse(state.accepted);
  return parsed.success ? parsed.data : undefined;
}
