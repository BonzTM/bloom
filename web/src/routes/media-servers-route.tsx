import type { ReactNode } from "react";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { MediaServersTable } from "../features/media-servers/components/media-servers-table.js";
import { RegisterMediaServerForm } from "../features/media-servers/components/register-media-server-form.js";
import {
  useMediaServers,
  useRegisterMediaServer,
  useRemoveMediaServer,
} from "../features/media-servers/hooks/media-servers-queries.js";
import {
  ConnectionsNotice,
  ConnectionStatus,
} from "../features/system/components/connection-status.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function MediaServersRoute(): ReactNode {
  usePageTitle(pageTitle("Media servers"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes, so a
  // late answer to one account's action can never show under another's.
  if (accountId === undefined) {
    return null;
  }
  return <MediaServersPage key={accountId} accountId={accountId} />;
}

function MediaServersPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const servers = useMediaServers(accountId);
  const register = useRegisterMediaServer(accountId);
  const remove = useRemoveMediaServer(accountId);
  const flow = useCreateFlow(register);
  const denial =
    accessDenial(servers.error) ??
    accessDenial(register.error) ??
    accessDenial(remove.error);
  // The server denied something the cached session says is allowed: the
  // session is gone, or a permission was taken away. Re-reading the session
  // lets the route guard send the person to sign in or off this page; if the
  // server then still reports the same session, the retry below stands.
  useSessionRecheck(
    denial !== undefined,
    Math.max(servers.errorUpdatedAt, register.submittedAt, remove.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const isEmpty = servers.data?.pages[0]?.items.length === 0;
  const button = <CreateButton flow={flow}>Add media server</CreateButton>;
  return (
    <>
      <PageHead
        title="Media servers"
        intro="The servers whose users, statistics, and requests Bloom manages."
        action={isEmpty ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel key={flow.draft.key} heading="Register a server">
          <RegisterMediaServerForm
            pending={register.isPending}
            serverError={register.error}
            onSubmit={(input) => {
              register.register(input, {
                onSuccess: ({ server, info }) => {
                  flow.finish(
                    `Registered ${server.name}: ${info.name} version ${info.version}.`,
                  );
                },
              });
            }}
            onCancel={flow.cancel}
          />
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      <ConnectionsNotice accountId={accountId} />
      <section aria-label="Registered servers" className="card">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed onRetry={servers.refetch} />
        ) : (
          <MediaServersTable
            accountId={accountId}
            query={servers}
            emptyAction={button}
            removing={remove.isPending ? remove.variables : undefined}
            removeError={remove.error}
            onRemove={(id) => {
              remove.mutate(id);
            }}
            status={(id) => <ConnectionStatus accountId={accountId} id={id} />}
          />
        )}
      </section>
    </>
  );
}

function SignInNotConfirmed({
  onRetry,
}: Readonly<{ onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">
        The media servers could not be loaded because your sign-in could not be
        confirmed.
      </AsyncStatus>
      <button
        type="button"
        onClick={() => {
          void onRetry();
        }}
      >
        Retry
      </button>
    </>
  );
}
