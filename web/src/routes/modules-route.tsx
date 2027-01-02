import type { ReactNode } from "react";
import { AsyncStatus } from "../components/async-status.js";
import { PageHead } from "../components/create-flow.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { ModuleCard } from "../features/modules/components/module-card.js";
import {
  useModules,
  useSwitchModule,
} from "../features/modules/hooks/modules-queries.js";
import {
  LoadFailed,
  RefreshFailed,
  SignInNotConfirmed,
} from "../features/requests/components/list-states.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function ModulesRoute(): ReactNode {
  usePageTitle(pageTitle("Modules"));
  const accountId = useSession().data?.account.id;
  return accountId === undefined ? null : (
    <ModulesPage key={accountId} accountId={accountId} />
  );
}

function ModulesPage({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const modules = useModules(accountId, { watched: true });
  const change = useSwitchModule(accountId);
  const denial = accessDenial(modules.error) ?? accessDenial(change.error);
  useSessionRecheck(
    denial !== undefined,
    Math.max(modules.errorUpdatedAt, change.submittedAt),
  );
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <PageHead
        title="Modules"
        intro="Parts of Bloom that start off. Turn on what you want to use, without a restart."
      />
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed noun="modules" onRetry={modules.refetch} />
      ) : modules.data === undefined ? (
        modules.isError ? (
          <LoadFailed noun="modules" onRetry={modules.refetch} />
        ) : (
          <AsyncStatus>Loading modules…</AsyncStatus>
        )
      ) : (
        <>
          {modules.isError ? (
            <RefreshFailed
              noun="modules"
              retrying={modules.isRefetching}
              onRetry={modules.refetch}
            />
          ) : null}
          {modules.data.map((module) => (
            <ModuleCard
              key={module.name}
              module={module}
              change={change}
              known={!modules.isError}
            />
          ))}
        </>
      )}
    </>
  );
}
