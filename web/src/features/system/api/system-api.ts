import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  alertsSchema,
  connectionsSchema,
  versionInfoSchema,
  type Alerts,
  type Connections,
  type VersionInfo,
} from "./system-schemas.js";

export class SystemApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  version(signal: AbortSignal): Promise<VersionInfo> {
    return this.#client.requestJson("api/v1/version", versionInfoSchema, {
      signal,
    });
  }

  alerts(signal: AbortSignal): Promise<Alerts> {
    return this.#client.requestJson("api/v1/alerts", alertsSchema, { signal });
  }

  connections(signal: AbortSignal): Promise<Connections> {
    return this.#client.requestJson("api/v1/connections", connectionsSchema, {
      signal,
    });
  }
}
