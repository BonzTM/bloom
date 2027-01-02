import type { ReactNode } from "react";
import { ConfirmControls } from "../../requests/components/confirm-controls.js";
import { ConnectionStatus } from "../../system/components/connection-status.js";
import type { DownloadClient } from "../api/download-client-schemas.js";
import { kindOf } from "./download-client-kinds.js";

type DownloadClientsTableProps = Readonly<{
  accountId: string;
  clients: readonly DownloadClient[];
  // The client whose test or removal is under way, if any.
  testing: string | undefined;
  removing: string | undefined;
  onEdit: (client: DownloadClient) => void;
  onTest: (client: DownloadClient) => void;
  onRemove: (client: DownloadClient) => void;
}>;

export function DownloadClientsTable({
  accountId,
  clients,
  testing,
  removing,
  onEdit,
  onTest,
  onRemove,
}: DownloadClientsTableProps): ReactNode {
  return (
    <div
      className="table-scroll"
      role="region"
      aria-label="Download clients table"
      tabIndex={0}
    >
      <table>
        <caption>Download clients, ordered by name</caption>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Kind</th>
            <th scope="col">Category</th>
            <th scope="col">State</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {clients.map((client) => (
            <tr key={client.id}>
              <th scope="row">
                {client.name}
                <span className="row-detail">{client.address}</span>
                {client.has_credential ? null : (
                  <span className="row-detail">Without a password or key</span>
                )}
              </th>
              <td>{kindOf(client.kind).label}</td>
              <td>{client.category === "" ? "None" : client.category}</td>
              <td>
                {client.login_refused ? (
                  <LoginRefused />
                ) : (
                  <ConnectionStatus accountId={accountId} id={client.id} />
                )}
              </td>
              <td>
                <span className="row-actions">
                  <button
                    type="button"
                    onClick={() => {
                      onEdit(client);
                    }}
                  >
                    Edit <span className="visually-hidden">{client.name}</span>
                  </button>
                  <button
                    type="button"
                    aria-disabled={testing !== undefined}
                    onClick={() => {
                      if (testing === undefined) {
                        onTest(client);
                      }
                    }}
                  >
                    {testing === client.id ? "Testing…" : "Test"}{" "}
                    <span className="visually-hidden">{client.name}</span>
                  </button>
                  <ConfirmControls
                    action="Remove"
                    confirming="removing"
                    subject={client.name}
                    busy={removing === client.id}
                    busyLabel="Removing…"
                    onConfirm={() => {
                      onRemove(client);
                    }}
                  />
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// This one does not repair itself, so it says what to do.
function LoginRefused(): ReactNode {
  return (
    <div className="connection-failure">
      <span className="badge badge-danger">Login refused</span>
      <span className="row-detail">
        Bloom does not try again by itself, so that qBittorrent does not block
        it. Edit the password, or repair it there and choose Test.
      </span>
    </div>
  );
}
