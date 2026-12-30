import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import type {
  CreatedInvite,
  Invite,
} from "../features/invites/api/invites-schemas.js";
import type { ServerChoice } from "../features/invites/components/create-invite-form.js";
import {
  CreateInviteSection,
  type ServerListState,
} from "../features/invites/components/create-invite-section.js";
import { ProvisioningFailures } from "../features/invites/components/provisioning-failures.js";
import { InviteLink } from "../features/invites/components/invite-link.js";
import { InvitesTable } from "../features/invites/components/invites-table.js";
import {
  useCreateInvite,
  useDismissFailure,
  useProvisioningFailures,
  useInvites,
  useInviteServers,
  useRevokeInvite,
} from "../features/invites/hooks/invites-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function InvitesRoute(): ReactNode {
  usePageTitle(pageTitle("Invites"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes, so a
  // late answer to one account's action can never show under another's.
  if (accountId === undefined) {
    return null;
  }
  return (
    <InvitesPage
      key={accountId}
      accountId={accountId}
      mayManageServers={hasPermission(
        session.data?.permissions ?? [],
        permissions.adminSettings,
      )}
    />
  );
}

function InvitesPage({
  accountId,
  mayManageServers,
}: Readonly<{ accountId: string; mayManageServers: boolean }>): ReactNode {
  const invites = useInvites(accountId);
  const servers = useInviteServers(accountId);
  const create = useCreateInvite(accountId);
  const revoke = useRevokeInvite(accountId);
  const failures = useProvisioningFailures(accountId, mayManageServers);
  const dismiss = useDismissFailure(accountId);
  const [created, setCreated] = useState<CreatedInvite | null>(null);
  const { reset: resetCreate } = create;
  const flow = useCreateFlow<Invite>({
    isPending: create.isPending,
    reset: useCallback(() => {
      setCreated(null);
      resetCreate();
    }, [resetCreate]),
  });
  const denial =
    accessDenial(invites.error) ??
    accessDenial(servers.error) ??
    accessDenial(create.error) ??
    accessDenial(revoke.error);
  // The server denied something the cached session says is allowed: the
  // session is gone, or a permission was taken away. Re-reading the session
  // lets the route guard send the person to sign in or off this page.
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      invites.errorUpdatedAt,
      servers.errorUpdatedAt,
      create.submittedAt,
      revoke.submittedAt,
    ),
  );
  // Every registered server is a valid choice, so every page is fetched,
  // one at a time, stopping at a failure (the retry below resumes) and at a
  // page bound no real installation reaches.
  const {
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = servers;
  const pageCount = servers.data?.pages.length ?? 0;
  useEffect(() => {
    if (
      hasNextPage &&
      !isFetchingNextPage &&
      !isFetchNextPageError &&
      pageCount < MAX_SERVER_PAGES
    ) {
      void fetchNextPage();
    }
  }, [
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    pageCount,
    fetchNextPage,
  ]);
  const serverChoices = useMemo(() => serverList(servers.data), [servers.data]);
  const serverNames = useMemo(
    () => new Map(serverChoices.map((server) => [server.id, server.name])),
    [serverChoices],
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }

  const isEmpty = invites.data?.pages[0]?.items.length === 0;
  const button = <CreateButton flow={flow}>New invite</CreateButton>;
  return (
    <>
      <PageHead
        title="Invites"
        intro="Links that let someone make their own account on one of your media servers."
        action={isEmpty ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreateInviteSection
          key={flow.draft.key}
          accountId={accountId}
          create={create}
          servers={serverChoices}
          serversState={serverListState(servers)}
          template={flow.draft.subject}
          onRetryServers={
            servers.isFetchNextPageError
              ? servers.fetchNextPage
              : servers.refetch
          }
          onCreated={(result) => {
            setCreated(result);
            flow.finish("");
          }}
          onClose={flow.cancel}
        />
      )}
      {created === null ? null : (
        <InviteLink
          created={created}
          origin={window.location.origin}
          onDismiss={() => {
            setCreated(null);
          }}
        />
      )}
      {mayManageServers ? (
        <ProvisioningFailures
          query={failures}
          dismissing={dismiss.isPending ? dismiss.variables : undefined}
          dismissError={dismiss.error}
          onDismiss={(id) => {
            dismiss.mutate(id);
          }}
        />
      ) : null}
      <section aria-label="Invites" className="card">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed onRetry={invites.refetch} />
        ) : (
          <InvitesTable
            query={invites}
            serverNames={serverNames}
            revoking={revoke.isPending ? revoke.variables : undefined}
            revokeError={revoke.error}
            onRevoke={(id) => {
              revoke.mutate(id);
            }}
            onDuplicate={flow.open}
            emptyAction={button}
          />
        )}
      </section>
    </>
  );
}

function serverList(
  data: ReturnType<typeof useInviteServers>["data"],
): readonly ServerChoice[] {
  if (data === undefined) {
    return [];
  }
  return data.pages.flatMap((page) =>
    page.items.map((server) => ({ id: server.id, name: server.name })),
  );
}

const MAX_SERVER_PAGES = 20;

// The servers a new invite may name come from the inviter's own server
// list; each state it can be in is shown as itself rather than as an
// empty list. A refusal is handled by the page's session recheck.
function serverListState(
  servers: ReturnType<typeof useInviteServers>,
): ServerListState {
  if (
    (servers.status === "error" && servers.data === undefined) ||
    servers.isFetchNextPageError
  ) {
    return "failed";
  }
  if (servers.status === "pending" || servers.hasNextPage) {
    return "loading";
  }
  return serverList(servers.data).length === 0 ? "empty" : "ready";
}

function SignInNotConfirmed({
  onRetry,
}: Readonly<{ onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">
        The invites could not be loaded because your sign-in could not be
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
