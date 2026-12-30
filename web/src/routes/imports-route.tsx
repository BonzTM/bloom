import { useMemo, type ReactNode } from "react";
import { AsyncStatus } from "../components/async-status.js";
import {
  CreateButton,
  CreateNote,
  CreatePanel,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../features/auth/permissions.js";
import { exportWatchesPath } from "../features/imports/api/imports-api.js";
import { ImportsTable } from "../features/imports/components/imports-table.js";
import { StartImportForm } from "../features/imports/components/start-import-form.js";
import {
  useCancelImport,
  useImports,
  useStartImport,
} from "../features/imports/hooks/imports-queries.js";
import { useMediaServers } from "../features/media-servers/hooks/media-servers-queries.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function ImportsRoute(): ReactNode {
  usePageTitle(pageTitle("Imports"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes.
  if (accountId === undefined) {
    return null;
  }
  return (
    <ImportsPage
      key={accountId}
      accountId={accountId}
      canExport={hasPermission(
        session.data?.permissions ?? [],
        permissions.statsReadAll,
      )}
    />
  );
}

function ImportsPage({
  accountId,
  canExport,
}: Readonly<{ accountId: string; canExport: boolean }>): ReactNode {
  const imports = useImports(accountId);
  const servers = useMediaServers(accountId);
  const start = useStartImport(accountId);
  const cancel = useCancelImport(accountId);
  const flow = useCreateFlow(start);
  const denial =
    accessDenial(imports.error) ??
    accessDenial(servers.error) ??
    accessDenial(start.error) ??
    accessDenial(cancel.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(
      imports.errorUpdatedAt,
      servers.errorUpdatedAt,
      start.submittedAt,
      cancel.submittedAt,
    ),
  );
  const serverOptions = useMemo(
    () =>
      (servers.data?.pages ?? []).flatMap((page) =>
        page.items.map((server) => ({ id: server.id, name: server.name })),
      ),
    [servers.data],
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  if (denial === "unauthenticated") {
    return (
      <>
        <h1>Imports</h1>
        <SignInNotConfirmed
          noun="imports"
          onRetry={() => Promise.all([imports.refetch(), servers.refetch()])}
        />
      </>
    );
  }
  const serverName = (id: string): string =>
    serverOptions.find((server) => server.id === id)?.name ?? id;
  const isEmpty = imports.data?.pages[0]?.items.length === 0;
  const button = <CreateButton flow={flow}>New import</CreateButton>;
  return (
    <>
      <PageHead
        title="Imports"
        intro="Bring in watch history from before Bloom; the same record is never counted twice."
        action={isEmpty ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel key={flow.draft.key} heading="Start an import">
          {servers.status === "pending" ? (
            <AsyncStatus>Loading servers…</AsyncStatus>
          ) : (
            <StartImportForm
              key={start.submittedAt}
              servers={serverOptions}
              pending={start.isPending}
              serverError={start.error}
              submittedSource={start.variables?.source}
              onSubmit={(input) => {
                start.mutate(input, {
                  onSuccess: () => {
                    flow.finish("Import started. It runs in the background.");
                  },
                });
              }}
              onCancel={flow.cancel}
            />
          )}
        </CreatePanel>
      )}
      <CreateNote flow={flow} />
      <section aria-label="Import jobs" className="card">
        <ImportsTable
          query={imports}
          emptyAction={button}
          serverName={serverName}
          cancelling={cancel.isPending ? cancel.variables : undefined}
          actionError={cancel.error}
          onCancel={(id) => {
            cancel.mutate(id);
          }}
        />
      </section>
      <section aria-labelledby="export-heading" className="card">
        <h2 id="export-heading">Export</h2>
        <p>
          Every watch and import job as one zip, to keep as a copy or to move to
          another Bloom.
        </p>
        {canExport ? (
          <a href={exportWatchesPath(undefined)} download>
            Download export
          </a>
        ) : (
          <p>
            The export holds everyone's watch history, so it also needs the
            permission to see everyone's statistics.
          </p>
        )}
      </section>
    </>
  );
}
