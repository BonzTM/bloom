import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  alertsSchema,
  backupScheduleSchema,
  connectionsSchema,
  versionInfoSchema,
  type Alerts,
  type BackupConfirmation,
  type BackupSchedule,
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

  backupSchedule(signal: AbortSignal): Promise<BackupSchedule> {
    return this.#client.requestJson(
      "api/v1/backup/schedule",
      backupScheduleSchema,
      { signal },
    );
  }

  confirmBackupDirectory(seen: BackupConfirmation): Promise<BackupSchedule> {
    return this.#client.requestJson(
      "api/v1/backup/schedule/confirm-directory",
      backupScheduleSchema,
      { method: "POST", body: seen },
    );
  }

  connections(signal: AbortSignal): Promise<Connections> {
    return this.#client.requestJson("api/v1/connections", connectionsSchema, {
      signal,
    });
  }
}
