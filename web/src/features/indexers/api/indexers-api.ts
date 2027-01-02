import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  indexerSiteSchema,
  indexerSitesPageSchema,
  type IndexerSite,
  type IndexerSiteInput,
  type IndexerSitesPage,
} from "./indexer-schemas.js";

const PATH = "api/v1/indexers/sites";

export class IndexersApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<IndexerSitesPage> {
    const query =
      cursor === undefined
        ? ""
        : `?${new URLSearchParams({ cursor }).toString()}`;
    return this.#client.requestJson(`${PATH}${query}`, indexerSitesPageSchema, {
      signal,
    });
  }

  // Bloom calls the site before it answers, so this can take up to 30 seconds.
  create(input: IndexerSiteInput): Promise<IndexerSite> {
    return this.#client.requestJson(PATH, indexerSiteSchema, {
      method: "POST",
      body: input,
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  update(
    { id, revision }: Pick<IndexerSite, "id" | "revision">,
    input: IndexerSiteInput,
  ): Promise<IndexerSite> {
    return this.#client.requestJson(`${PATH}/${id}`, indexerSiteSchema, {
      method: "PUT",
      body: { ...input, revision },
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  test(id: string): Promise<IndexerSite> {
    return this.#client.requestJson(`${PATH}/${id}/test`, indexerSiteSchema, {
      method: "POST",
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  switch(id: string, enabled: boolean): Promise<IndexerSite> {
    return this.#client.requestJson(
      `${PATH}/${id}/enabled`,
      indexerSiteSchema,
      { method: "PUT", body: { enabled } },
    );
  }

  remove(id: string): Promise<void> {
    return this.#client.requestEmpty(`${PATH}/${id}`, { method: "DELETE" });
  }
}
