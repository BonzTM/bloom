import type { ApiClient } from "../../../lib/api/http-client.js";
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

  delete(serverId: string, personId: string): Promise<void> {
    return this.#client.requestEmpty(personPath(serverId, personId), {
      method: "DELETE",
    });
  }
}

function personPath(serverId: string, personId: string): string {
  return `${serverPath(serverId)}/users/${encodeURIComponent(personIdSchema.parse(personId))}`;
}

function serverPath(serverId: string): string {
  return `${SERVERS_PATH}/${encodeURIComponent(peopleServerIdSchema.parse(serverId))}`;
}
