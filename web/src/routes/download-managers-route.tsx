import type { ReactNode } from "react";
import { Link } from "react-router-dom";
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
import { DownloadManagersTable } from "../features/requests/components/download-managers-table.js";
import { SignInNotConfirmed } from "../features/requests/components/list-states.js";
import { RegisterDownloadManagerForm } from "../features/requests/components/register-download-manager-form.js";
import {
  useDownloadManagers,
  useRegisterDownloadManager,
  useRemoveDownloadManager,
} from "../features/requests/hooks/requests-queries.js";
import {
  ConnectionsNotice,
  ConnectionStatus,
} from "../features/system/components/connection-status.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function DownloadManagersRoute(): ReactNode {
  usePageTitle(pageTitle("Download managers"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes.
  if (accountId === undefined) {
    return null;
  }
  return <DownloadManagersPage key={accountId} accountId={accountId} />;
}

function DownloadManagersPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const managers = useDownloadManagers(accountId);
  const register = useRegisterDownloadManager(accountId);
  const remove = useRemoveDownloadManager(accountId);
  const flow = useCreateFlow(register);
  const denial =
    accessDenial(managers.error) ??
    accessDenial(register.error) ??
    accessDenial(remove.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(managers.errorUpdatedAt, register.submittedAt, remove.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const isEmpty = managers.data?.pages[0]?.items.length === 0;
  const button = <CreateButton flow={flow}>Add download manager</CreateButton>;
  return (
    <>
      <PageHead
        title="Download managers"
        intro={
          <>
            Radarr and Sonarr instances that approved requests are sent to,
            chosen by the{" "}
            <Link to="/admin/request-profiles">request profile</Link>.
          </>
        }
        action={isEmpty ? undefined : button}
      />
      {flow.draft === undefined ? null : (
        <CreatePanel key={flow.draft.key} heading="Register an instance">
          <RegisterDownloadManagerForm
            pending={register.isPending}
            serverError={register.error}
            onSubmit={(input) => {
              register.register(input, {
                onSuccess: ({ manager, info }) => {
                  flow.finish(
                    `Registered ${manager.name}: ${info.name} version ${info.version}.`,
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
      <section aria-label="Registered instances" className="card">
        {denial === "unauthenticated" ? (
          <SignInNotConfirmed
            noun="download managers"
            onRetry={managers.refetch}
          />
        ) : (
          <DownloadManagersTable
            query={managers}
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
