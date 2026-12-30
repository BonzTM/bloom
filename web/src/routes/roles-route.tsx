import type { ReactNode } from "react";
import {
  CreateButton,
  CreateNote,
  PageHead,
  useCreateFlow,
} from "../components/create-flow.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import {
  RoleTaskPanel,
  type RoleTask,
} from "../features/roles/components/role-tasks.js";
import { RolesTable } from "../features/roles/components/roles-table.js";
import {
  useDeleteRole,
  useRoles,
  useSaveRole,
} from "../features/roles/hooks/roles-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

export default function RolesRoute(): ReactNode {
  usePageTitle(pageTitle("Roles"));
  const session = useSession();
  const accountId = session.data?.account.id;
  const roles = useRoles(accountId);
  const save = useSaveRole();
  const remove = useDeleteRole();
  const flow = useCreateFlow<RoleTask>({
    isPending: save.isPending || remove.isPending,
    reset: () => {
      save.reset();
      remove.reset();
    },
  });
  const denial = accessDenial(roles.error);
  // The server says the session is gone although the cache says signed in.
  // Re-checking the session lets the route guard send the person to sign in;
  // if the server then still reports a live session, the retry below stands.
  useSessionRecheck(denial === "unauthenticated", roles.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <PageHead
        title="Roles"
        intro="Named sets of permissions, each with an optional request quota."
        action={<CreateButton flow={flow}>Create role</CreateButton>}
      />
      {flow.draft === undefined ? null : (
        <RoleTaskPanel
          key={flow.draft.key}
          task={flow.draft.subject}
          granted={session.data?.permissions ?? []}
          save={save}
          remove={remove}
          onDone={flow.finish}
          onCancel={flow.cancel}
        />
      )}
      <CreateNote flow={flow} />
      {denial === "unauthenticated" ? (
        <SignInNotConfirmed onRetry={roles.refetch} />
      ) : (
        <RolesTable
          query={roles}
          accountId={accountId ?? ""}
          onTask={flow.open}
        />
      )}
    </>
  );
}

function SignInNotConfirmed({
  onRetry,
}: Readonly<{ onRetry: () => Promise<unknown> }>): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">
        The roles could not be loaded because your sign-in could not be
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
