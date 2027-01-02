import { useCallback, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  EmptyState,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import type { DownloadClient } from "../features/download-clients/api/download-client-schemas.js";
import { describeClientError } from "../features/download-clients/components/download-client-errors.js";
import { DownloadClientForm } from "../features/download-clients/components/download-client-form.js";
import { refusalText } from "../features/download-clients/components/download-client-kinds.js";
import { DownloadClientsTable } from "../features/download-clients/components/download-clients-table.js";
import {
  useDownloadClients,
  useRemoveDownloadClient,
  useSaveDownloadClient,
  useTestDownloadClient,
} from "../features/download-clients/hooks/download-clients-queries.js";
import {
  isModuleOff,
  useModuleOn,
} from "../features/modules/hooks/modules-queries.js";
import {
  ActionFailed,
  LoadFailed,
  Pager,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { ConnectionsNotice } from "../features/system/components/connection-status.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function DownloadClientsRoute(): ReactNode {
  usePageTitle(pageTitle("Download clients"));
  const accountId = useSession().data?.account.id;
  return accountId === undefined ? null : (
    <DownloadClientsPage key={accountId} accountId={accountId} />
  );
}

function DownloadClientsPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const moduleOn = useModuleOn(accountId, "downloaders");
  const clients = useDownloadClients(accountId, moduleOn);
  const test = useTestDownloadClient(accountId);
  const remove = useRemoveDownloadClient(accountId);
  const flow = useCreateFlow<DownloadClient>(NOTHING_SENT);
  const denial = [clients, test, remove]
    .map(({ error }) => accessDenial(error))
    .find((found) => found !== undefined);
  useSessionRecheck(
    denial !== undefined,
    Math.max(clients.errorUpdatedAt, test.submittedAt, remove.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (!moduleOn || isModuleOff(clients.error)) {
    return <DownloadersAreOff />;
  }
  const items = clients.data?.pages.flatMap((page) => page.items) ?? [];
  const isEmpty = clients.data !== undefined && items.length === 0;
  const button = <CreateButton flow={flow}>Add download client</CreateButton>;
  const subject = flow.draft?.subject;
  // A test says nothing about a client that was changed or removed after it.
  const tested = test.variables;
  const isCurrent = items.some(
    ({ id, revision }) => id === tested?.id && revision === tested.revision,
  );
  return (
    <>
      <PageHead
        title="Download clients"
        intro="The programs that will download what you choose. Bloom sends them releases from a search, and follows the downloads."
        action={items.length === 0 ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel
          key={flow.draft.key}
          heading={
            subject === undefined
              ? "Add a download client"
              : `Change ${subject.name}`
          }
        >
          <DownloadClientEditor
            accountId={accountId}
            client={subject}
            onSaved={flow.finish}
            onCancel={flow.cancel}
          />
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      {/* The form is the one thing to do while there is no client. */}
      <section
        aria-label="Clients"
        className="card"
        hidden={isEmpty && flow.draft !== undefined}
      >
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed noun="clients" onRetry={clients.refetch} />
        ) : clients.data === undefined ? (
          clients.isError ? (
            <LoadFailed noun="clients" onRetry={clients.refetch} />
          ) : (
            <AsyncStatus>Loading clients…</AsyncStatus>
          )
        ) : (
          <>
            {clients.isError && !clients.isFetchNextPageError ? (
              <RefreshFailed
                noun="clients"
                retrying={clients.isRefetching}
                onRetry={clients.refetch}
              />
            ) : null}
            <ConnectionsNotice accountId={accountId} />
            <TestResult test={test} isCurrent={isCurrent} />
            <ActionFailed summary={describeClientError(remove.error)} />
            {isEmpty ? (
              <EmptyState action={button}>
                No download client yet. Add SABnzbd, NZBGet, or qBittorrent, and
                Bloom checks that it works.
              </EmptyState>
            ) : (
              <DownloadClientsTable
                accountId={accountId}
                clients={items}
                testing={test.isPending ? test.variables.id : undefined}
                removing={remove.isPending ? remove.variables.id : undefined}
                onEdit={flow.open}
                onTest={(client) => {
                  test.mutate(client);
                }}
                onRemove={(client) => {
                  remove.mutate(client);
                }}
              />
            )}
            <Pager
              noun="clients"
              hasMore={clients.hasNextPage}
              loading={clients.isFetchingNextPage}
              failed={clients.isFetchNextPageError}
              onMore={clients.fetchNextPage}
            />
          </>
        )}
      </section>
    </>
  );
}

// What the page itself sends: nothing. Each form sends for itself.
const NOTHING_SENT = { isPending: false, reset: () => undefined };

// A form with what it sent. Closing it drops its error and its waiting, so that the
// answer to one form never shows in the next one.
function DownloadClientEditor({
  accountId,
  client,
  onSaved,
  onCancel,
}: Readonly<{
  accountId: string;
  client: DownloadClient | undefined;
  onSaved: (note: string) => void;
  onCancel: () => void;
}>): ReactNode {
  const saved = useCallback(
    ({ name }: DownloadClient) => {
      onSaved(`Saved ${name}.`);
    },
    [onSaved],
  );
  const save = useSaveDownloadClient(accountId, client, saved);
  useSessionRecheck(accessDenial(save.error) !== undefined, save.submittedAt);
  return (
    <DownloadClientForm
      accountId={accountId}
      client={client}
      pending={save.isPending}
      serverError={save.error}
      onSubmit={save.save}
      onCancel={onCancel}
    />
  );
}

function DownloadersAreOff(): ReactNode {
  return (
    <>
      <PageHead title="Download clients" />
      <EmptyState
        action={
          <Link to="/admin/modules" className="btn btn-primary">
            Open Modules
          </Link>
        }
      >
        Downloaders is off. Bloom calls no client, and keeps what you set up.
      </EmptyState>
    </>
  );
}

// What the last test said about its client. It stays until the next one, or
// until the client is changed or removed.
function TestResult({
  test,
  isCurrent,
}: Readonly<{
  test: ReturnType<typeof useTestDownloadClient>;
  isCurrent: boolean;
}>): ReactNode {
  const name = test.variables?.name ?? "";
  return (
    <>
      <p role="status" className="create-note">
        {!isCurrent
          ? ""
          : test.isPending
            ? `Testing ${name}. This can take 30 seconds.`
            : test.isSuccess
              ? [
                  `${name} works, with version ${test.data.version}.`,
                  refusalText(test.data),
                ]
                  .filter((part) => part !== undefined)
                  .join(" ")
              : ""}
      </p>
      {isCurrent && test.isError ? (
        <p role="alert">
          {name}: {describeClientError(test.error)}
        </p>
      ) : null}
    </>
  );
}
