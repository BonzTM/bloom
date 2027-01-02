import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  downloadClientCheckSchema,
  downloadClientSchema,
  downloadClientsPageSchema,
  type DownloadClient,
  type DownloadClientCheck,
  type DownloadClientInput,
  type DownloadClientsPage,
} from "./download-client-schemas.js";

const PATH = "api/v1/downloaders/clients";

export class DownloadClientsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<DownloadClientsPage> {
    const query =
      cursor === undefined
        ? ""
        : `?${new URLSearchParams({ cursor }).toString()}`;
    return this.#client.requestJson(
      `${PATH}${query}`,
      downloadClientsPageSchema,
      { signal },
    );
  }

  // Bloom calls the client before it answers, so this can take up to 30 seconds.
  create(input: DownloadClientInput): Promise<DownloadClient> {
    return this.#client.requestJson(PATH, downloadClientSchema, {
      method: "POST",
      body: input,
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  update(
    { id, revision }: Pick<DownloadClient, "id" | "revision">,
    input: DownloadClientInput,
  ): Promise<DownloadClient> {
    return this.#client.requestJson(`${PATH}/${id}`, downloadClientSchema, {
      method: "PUT",
      body: { ...input, revision },
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  // Stores nothing.
  // With the ID of a stored client, a missing credential means the stored one.
  check(
    id: string | undefined,
    input: DownloadClientInput,
  ): Promise<DownloadClientCheck> {
    return this.#client.requestJson(
      `${PATH}/check`,
      downloadClientCheckSchema,
      {
        method: "POST",
        body: id === undefined ? input : { ...input, id },
        timeoutMs: PROBE_TIMEOUT_MS,
      },
    );
  }

  test(id: string): Promise<DownloadClientCheck> {
    return this.#client.requestJson(
      `${PATH}/${id}/test`,
      downloadClientCheckSchema,
      { method: "POST", timeoutMs: PROBE_TIMEOUT_MS },
    );
  }

  remove(id: string): Promise<void> {
    return this.#client.requestEmpty(`${PATH}/${id}`, { method: "DELETE" });
  }
}
