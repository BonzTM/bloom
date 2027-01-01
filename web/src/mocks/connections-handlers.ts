import { http, HttpResponse, type HttpResponseResolver } from "msw";
import type { Connection } from "../features/system/api/system-schemas.js";

type ConnectionsMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
  // The registered download managers and media servers.
  registered: () => readonly Pick<Connection, "kind" | "id" | "name">[];
}>;

type State = Pick<
  Connection,
  "status" | "checked_at" | "failed_since" | "failure"
>;

const WORKS: State = { status: "ok", checked_at: "2026-09-23T12:00:00Z" };

const states = new Map<string, State>();

// Every connection works until a test says otherwise.
export function setMockConnectionState(id: string, state: State): void {
  states.set(id, state);
}

export function resetMockConnections(): void {
  states.clear();
}

export function createConnectionsHandlers(mock: ConnectionsMock) {
  return [
    http.get(
      "*/api/v1/connections",
      mock.jsonApi(
        () =>
          mock.denial() ??
          HttpResponse.json({
            items: mock.registered().map((connection) => ({
              ...connection,
              ...(states.get(connection.id) ?? WORKS),
            })),
          }),
      ),
    ),
  ];
}
