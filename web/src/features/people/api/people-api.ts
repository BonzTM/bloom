import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  newPasswordSchema,
  passwordResetLinkSchema,
  passwordResetPreviewSchema,
  resetCodeSchema,
  type PasswordResetLink,
  type PasswordResetPreview,
} from "./password-reset-schemas.js";
import {
  libraryChoicesSchema,
  peopleSchema,
  peopleServerIdSchema,
  peopleServersPageSchema,
  personChangeSchema,
  personExpiryRequestSchema,
  personIdSchema,
  type LibraryChoice,
  type People,
  type PeopleServersPage,
  type PersonChange,
  type PersonExpiryRequest,
} from "./people-schemas.js";

const SERVERS_PATH = "api/v1/people/servers";

// The users of every registered media server. Each server is asked on its
// own, so one that is down fails alone.
export class PeopleApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  servers(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<PeopleServersPage> {
    const query =
      cursor === undefined
        ? ""
        : `?${new URLSearchParams({ cursor }).toString()}`;
    return this.#client.requestJson(
      `${SERVERS_PATH}${query}`,
      peopleServersPageSchema,
      { signal },
    );
  }

  async libraries(
    serverId: string,
    signal: AbortSignal,
  ): Promise<readonly LibraryChoice[]> {
    const page = await this.#client.requestJson(
      `${serverPath(serverId)}/libraries`,
      libraryChoicesSchema,
      { signal },
    );
    return page.items;
  }

  list(serverId: string, signal: AbortSignal): Promise<People> {
    return this.#client.requestJson(
      `${serverPath(serverId)}/users`,
      peopleSchema,
      { signal },
    );
  }

  update(
    serverId: string,
    personId: string,
    change: PersonChange,
  ): Promise<void> {
    return this.#client.requestEmpty(personPath(serverId, personId), {
      method: "PATCH",
      body: personChangeSchema.parse(change),
    });
  }

  setExpiry(
    serverId: string,
    personId: string,
    request: PersonExpiryRequest,
  ): Promise<void> {
    return this.#client.requestEmpty(
      `${personPath(serverId, personId)}/expiry`,
      { method: "PUT", body: personExpiryRequestSchema.parse(request) },
    );
  }

  clearExpiry(serverId: string, personId: string): Promise<void> {
    return this.#client.requestEmpty(
      `${personPath(serverId, personId)}/expiry`,
      { method: "DELETE" },
    );
  }

  // Makes a one-time link that sets a new password; its code comes back once.
  createPasswordReset(
    serverId: string,
    personId: string,
  ): Promise<PasswordResetLink> {
    return this.#client.requestJson(
      `${personPath(serverId, personId)}/password-reset`,
      passwordResetLinkSchema,
      { method: "POST" },
    );
  }

  previewPasswordReset(
    code: string,
    signal: AbortSignal,
  ): Promise<PasswordResetPreview> {
    return this.#client.requestJson(
      resetPath(code),
      passwordResetPreviewSchema,
      { signal },
    );
  }

  // The password travels once, in this body, straight to the media server.
  redeemPasswordReset(code: string, password: string): Promise<void> {
    return this.#client.requestEmpty(resetPath(code), {
      method: "POST",
      body: { password: newPasswordSchema.parse(password) },
    });
  }

  delete(serverId: string, personId: string): Promise<void> {
    return this.#client.requestEmpty(personPath(serverId, personId), {
      method: "DELETE",
    });
  }
}

function resetPath(code: string): string {
  return `api/v1/password-reset/${resetCodeSchema.parse(code)}`;
}

function personPath(serverId: string, personId: string): string {
  return `${serverPath(serverId)}/users/${encodeURIComponent(personIdSchema.parse(personId))}`;
}

function serverPath(serverId: string): string {
  return `${SERVERS_PATH}/${encodeURIComponent(peopleServerIdSchema.parse(serverId))}`;
}
