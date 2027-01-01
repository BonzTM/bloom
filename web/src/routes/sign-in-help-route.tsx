import type { ReactNode } from "react";
import { AsyncStatus } from "../components/async-status.js";
import { PageHead } from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { HelpText } from "../features/media-servers/components/help-text.js";
import { ServerSignInHelp } from "../features/media-servers/components/server-sign-in-help.js";
import { useOwnSignupHelp } from "../features/media-servers/hooks/signup-help-queries.js";
import { ReportFailed } from "../features/playback/components/stats-panels.js";
import { accessDenial } from "../lib/api/errors.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

// What a guest read after signup, for the servers this account is linked to.
export default function SignInHelpRoute(): ReactNode {
  usePageTitle(pageTitle("Sign-in help"));
  const accountId = useSession().data?.account.id;
  return accountId === undefined ? null : (
    <>
      <PageHead
        title="Sign-in help"
        intro="How to use the media servers that are linked to you."
      />
      <OwnHelp key={accountId} accountId={accountId} />
    </>
  );
}

function OwnHelp({ accountId }: Readonly<{ accountId: string }>): ReactNode {
  const help = useOwnSignupHelp(accountId);
  const denial = accessDenial(help.error);
  useSessionRecheck(denial !== undefined, help.errorUpdatedAt);
  if (help.status === "pending") {
    return <AsyncStatus>Loading the help…</AsyncStatus>;
  }
  if (help.data === undefined && denial !== "forbidden") {
    return <ReportFailed what="The help" onRetry={help.refetch} />;
  }
  const items = help.data ?? [];
  if (items.length === 0) {
    return <p>There is no help for you here.</p>;
  }
  return items.map((item) => (
    <section
      key={item.media_server_id}
      aria-labelledby={`help-${item.media_server_id}`}
      className="card"
    >
      <h2 id={`help-${item.media_server_id}`}>{item.media_server_name}</h2>
      <ServerSignInHelp
        name={item.media_server_name}
        username={item.username}
        url={item.media_server_url}
      />
      <HelpText text={item.text} />
    </section>
  ));
}
