import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import type { CreatedInvite, Invite } from "../api/invites-schemas.js";
import type { useCreateInvite } from "../hooks/invites-queries.js";
import { useInviteLibraries } from "../hooks/invites-queries.js";
import { CreateInviteForm, type ServerChoice } from "./create-invite-form.js";

export type ServerListState = "loading" | "failed" | "empty" | "ready";

type CreateInviteSectionProps = Readonly<{
  accountId: string;
  create: ReturnType<typeof useCreateInvite>;
  servers: readonly ServerChoice[];
  serversState: ServerListState;
  template: Invite | undefined;
  onRetryServers: () => Promise<unknown>;
  onCreated: (created: CreatedInvite) => void;
  onClose: () => void;
}>;

// The form for one new invite, open only while someone is making one.
export function CreateInviteSection(
  props: CreateInviteSectionProps,
): ReactNode {
  const headingRef = useRef<HTMLHeadingElement>(null);
  // The form may open far above the row that asked for it: focus brings the
  // reader and the view to it.
  useEffect(() => {
    headingRef.current?.focus();
  }, []);
  return (
    <section aria-labelledby="create-invite-heading" className="card panel">
      <h2 id="create-invite-heading" tabIndex={-1} ref={headingRef}>
        {props.template === undefined
          ? "Create an invite"
          : `Create an invite like ${props.template.label}`}
      </h2>
      <CreateInviteBody {...props} />
    </section>
  );
}

function CreateInviteBody({
  serversState,
  onRetryServers,
  ...ready
}: CreateInviteSectionProps): ReactNode {
  switch (serversState) {
    case "loading":
      return <AsyncStatus>Loading media servers…</AsyncStatus>;
    case "failed":
      return (
        <>
          <AsyncStatus kind="alert">
            The media servers could not be loaded, so no server can be chosen
            yet.
          </AsyncStatus>
          <button
            type="button"
            onClick={() => {
              void onRetryServers();
            }}
          >
            Retry
          </button>
        </>
      );
    case "empty":
      return (
        <p>
          No media server is registered yet.{" "}
          <Link to="/admin/media-servers">Register one first.</Link>
        </p>
      );
    case "ready":
      return <ReadyForm {...ready} />;
  }
}

function ReadyForm({
  accountId,
  create,
  servers,
  template,
  onCreated,
  onClose,
}: Omit<
  CreateInviteSectionProps,
  "serversState" | "onRetryServers"
>): ReactNode {
  const [serverId, setServerId] = useState(() =>
    initialServer(servers, template),
  );
  const libraries = useInviteLibraries(accountId, serverId);
  return (
    <CreateInviteForm
      servers={servers}
      serverId={serverId}
      onServer={setServerId}
      libraries={{
        choices: libraries.data,
        failed: libraries.isError && !libraries.isFetching,
        onRetry: () => {
          void libraries.refetch();
        },
      }}
      template={template}
      pending={create.isPending}
      serverError={create.error}
      now={() => new Date()}
      onSubmit={(input) => {
        create.create(input, { onCreated });
      }}
      onCancel={onClose}
    />
  );
}

function initialServer(
  servers: readonly ServerChoice[],
  template: Invite | undefined,
): string {
  const wanted = servers.find(
    (server) => server.id === template?.media_server_id,
  );
  if (wanted !== undefined) {
    return wanted.id;
  }
  return servers.length === 1 ? (servers[0]?.id ?? "") : "";
}
