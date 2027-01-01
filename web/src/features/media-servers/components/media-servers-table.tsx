import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import { EmptyState } from "../../../components/create-flow.js";
import { When } from "../../../components/when.js";
import { ConfirmControls } from "../../requests/components/confirm-controls.js";
import type {
  Capabilities,
  MediaServer,
  MediaServerKind,
} from "../api/media-servers-schemas.js";
import type { useMediaServers } from "../hooks/media-servers-queries.js";
import { describeRemoveError } from "./media-server-errors.js";
import { PublicAddress } from "./public-address.js";
import { ServerPanel } from "./server-panel.js";
import { SignInSettings } from "./sign-in-settings.js";
import { SignupHelpSettings } from "./signup-help-settings.js";

type MediaServersQuery = ReturnType<typeof useMediaServers>;

type MediaServersTableProps = Readonly<{
  accountId: string;
  query: MediaServersQuery;
  // What an empty list offers, usually the button that adds the first.
  emptyAction?: ReactNode;
  // The id of the server whose removal is in flight, if any.
  removing: string | undefined;
  removeError: unknown;
  onRemove: (id: string) => void;
}>;

// The route owns the query and decides what a 401 or 403 means; this renders
// every other state: loading, empty, rows, a failed refresh that keeps the
// rows, a failed later page that keeps the rows, and a failed first load.
export function MediaServersTable({
  accountId,
  query,
  emptyAction,
  removing,
  removeError,
  onRemove,
}: MediaServersTableProps): ReactNode {
  if (query.status === "pending") {
    return <AsyncStatus>Loading media servers…</AsyncStatus>;
  }
  if (query.status === "error" && query.data === undefined) {
    return <LoadFailed onRetry={query.refetch} />;
  }
  const items = query.data.pages.flatMap((page) => page.items);
  const refreshFailed = query.isError && !query.isFetchNextPageError;
  const removeSummary = describeRemoveError(removeError);
  return (
    <>
      {refreshFailed ? (
        <RefreshFailed retrying={query.isRefetching} onRetry={query.refetch} />
      ) : null}
      {removeSummary === undefined ? null : (
        <AsyncStatus kind="alert">{removeSummary}</AsyncStatus>
      )}
      {items.length === 0 ? (
        <EmptyState action={emptyAction}>
          No media server is registered yet. Bloom needs one for its users and
          statistics.
        </EmptyState>
      ) : (
        <Table
          accountId={accountId}
          servers={items}
          removing={removing}
          onRemove={onRemove}
        />
      )}
      <Pager
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        onMore={query.fetchNextPage}
      />
    </>
  );
}

type PanelKind = "sign-in" | "signup-help";
type OpenPanel = Readonly<{ serverId: string; kind: PanelKind }>;

const PANEL_TITLES: Readonly<Record<PanelKind, string>> = {
  "sign-in": "Sign-in with",
  "signup-help": "Signup help of",
};

type TableProps = Readonly<{
  accountId: string;
  servers: readonly MediaServer[];
  removing: string | undefined;
  onRemove: (id: string) => void;
}>;

function Table({
  accountId,
  servers,
  removing,
  onRemove,
}: TableProps): ReactNode {
  // The settings open below the table: a row is too narrow for a form.
  const [panel, setPanel] = useState<OpenPanel | null>(null);
  const open = servers.find((server) => server.id === panel?.serverId);
  const close = (): void => {
    setPanel(null);
  };
  return (
    <>
      <div
        className="table-scroll"
        role="region"
        aria-label="Media servers table"
        tabIndex={0}
      >
        <table className="media-servers-table">
          <caption>Media servers, ordered by name</caption>
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Kind</th>
              <th scope="col">Address</th>
              <th scope="col">Capabilities</th>
              <th scope="col">Added</th>
              <th scope="col">Actions</th>
            </tr>
          </thead>
          <tbody>
            {servers.map((server) => (
              <ServerRow
                key={server.id}
                openPanel={
                  panel?.serverId === server.id ? panel.kind : undefined
                }
                onPanel={(kind) => {
                  const same =
                    panel?.serverId === server.id && panel.kind === kind;
                  setPanel(same ? null : { serverId: server.id, kind });
                }}
                server={server}
                accountId={accountId}
                removing={removing === server.id}
                onRemove={onRemove}
              />
            ))}
          </tbody>
        </table>
      </div>
      {open === undefined || panel === null ? null : (
        <ServerPanel
          key={`${panel.kind}-${open.id}`}
          title={`${PANEL_TITLES[panel.kind]} ${open.name}`}
          onClose={close}
        >
          {panel.kind === "sign-in" ? (
            <SignInSettings accountId={accountId} server={open} />
          ) : (
            <SignupHelpSettings accountId={accountId} server={open} />
          )}
        </ServerPanel>
      )}
    </>
  );
}

type ServerRowProps = Readonly<{
  openPanel: PanelKind | undefined;
  onPanel: (kind: PanelKind) => void;
  server: MediaServer;
  accountId: string;
  removing: boolean;
  onRemove: (id: string) => void;
}>;

function ServerRow({
  openPanel,
  onPanel,
  server,
  accountId,
  removing,
  onRemove,
}: ServerRowProps): ReactNode {
  return (
    <tr>
      <th scope="row">{server.name}</th>
      <td>{KIND_LABELS[server.kind]}</td>
      <td>
        <code>{server.base_url}</code>
        {server.allow_insecure ? (
          <p className="transport-warning">
            <span className="badge badge-warning">Plaintext HTTP allowed</span>
          </p>
        ) : null}
        <PublicAddress server={server} accountId={accountId} />
      </td>
      <td>
        <CapabilityList
          serverName={server.name}
          capabilities={server.capabilities}
        />
      </td>
      <td>
        <When at={server.created_at} />
      </td>
      <td>
        <div className="row-actions">
          <Link
            to={`/admin/media-servers/${encodeURIComponent(server.id)}/exclusions`}
          >
            Exclusions
            <span className="visually-hidden"> of {server.name}</span>
          </Link>
          <button
            type="button"
            aria-expanded={openPanel === "sign-in"}
            onClick={() => {
              onPanel("sign-in");
            }}
          >
            Sign-in
            <span className="visually-hidden"> with {server.name}</span>
          </button>
          <button
            type="button"
            aria-expanded={openPanel === "signup-help"}
            onClick={() => {
              onPanel("signup-help");
            }}
          >
            Signup help
            <span className="visually-hidden"> of {server.name}</span>
          </button>
          <ConfirmControls
            action="Remove"
            confirming="removing"
            subject={server.name}
            busy={removing}
            busyLabel="Removing…"
            onConfirm={() => {
              onRemove(server.id);
            }}
          />
        </div>
      </td>
    </tr>
  );
}

const KIND_LABELS: Readonly<Record<MediaServerKind, string>> = {
  jellyfin: "Jellyfin",
};

const CAPABILITY_LABELS: readonly (readonly [keyof Capabilities, string])[] = [
  ["create_user_with_password", "Create users"],
  ["set_password", "Set passwords"],
  ["quick_connect_approval", "Quick Connect"],
  ["provider_id_lookup", "Provider id lookup"],
  ["control_sessions", "Stop and message streams"],
  ["manage_users", "Manage users"],
];

function CapabilityList({
  serverName,
  capabilities,
}: Readonly<{ serverName: string; capabilities: Capabilities }>): ReactNode {
  const enabled = CAPABILITY_LABELS.filter(([key]) => capabilities[key]);
  if (enabled.length === 0) {
    return <span>None</span>;
  }
  return (
    <ul
      className="capability-list"
      aria-label={`Capabilities of ${serverName}`}
    >
      {enabled.map(([key, label]) => (
        <li key={key}>{label}</li>
      ))}
    </ul>
  );
}

type PagerProps = Readonly<{
  hasMore: boolean;
  loading: boolean;
  failed: boolean;
  onMore: () => Promise<unknown>;
}>;

function Pager({ hasMore, loading, failed, onMore }: PagerProps): ReactNode {
  if (!hasMore) {
    return null;
  }
  return (
    <div className="pager">
      {failed ? (
        <p role="alert">More media servers could not be loaded.</p>
      ) : null}
      <button
        type="button"
        disabled={loading}
        onClick={() => {
          void onMore();
        }}
      >
        {loading ? "Loading more…" : "Load more media servers"}
      </button>
      <span role="status">{loading ? "Loading more media servers." : ""}</span>
    </div>
  );
}

type RetryProps = Readonly<{ onRetry: () => Promise<unknown> }>;

function LoadFailed({ onRetry }: RetryProps): ReactNode {
  return (
    <>
      <AsyncStatus kind="alert">
        The media servers could not be loaded.
      </AsyncStatus>
      <RetryButton retrying={false} onRetry={onRetry} />
    </>
  );
}

function RefreshFailed({
  retrying,
  onRetry,
}: RetryProps & Readonly<{ retrying: boolean }>): ReactNode {
  return (
    <div className="stale-warning">
      <AsyncStatus kind="alert">
        The media servers could not be refreshed. What is shown may be out of
        date.
      </AsyncStatus>
      <RetryButton retrying={retrying} onRetry={onRetry} />
    </div>
  );
}

function RetryButton({
  retrying,
  onRetry,
}: RetryProps & Readonly<{ retrying: boolean }>): ReactNode {
  return (
    <button
      type="button"
      disabled={retrying}
      onClick={() => {
        void onRetry();
      }}
    >
      {retrying ? "Retrying…" : "Retry"}
    </button>
  );
}
