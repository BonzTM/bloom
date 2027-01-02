import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  downloadSchema,
  downloadsPageSchema,
  removalPlanSchema,
  targetsPageSchema,
  type Download,
  type DownloadsPage,
  type DownloadTarget,
  type DownloadView,
  type RemovalPlan,
  type RemovalWay,
} from "./download-schemas.js";

const PATH = "api/v1/downloaders/downloads";

// Above the 75 seconds after which the server ends such an answer: it asks the download client,
// and NZBGet can take a while to pause a job.
const CLIENT_TIMEOUT_MS = 80_000;

export class DownloadsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    view: DownloadView,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<DownloadsPage> {
    const query = new URLSearchParams({
      view,
      ...(cursor === undefined ? {} : { cursor }),
    });
    return this.#client.requestJson(
      `${PATH}?${query.toString()}`,
      downloadsPageSchema,
      { signal },
    );
  }

  // Nobody has more clients than one page.
  async targets(signal: AbortSignal): Promise<readonly DownloadTarget[]> {
    const { items } = await this.#client.requestJson(
      "api/v1/downloaders/targets?page_size=100",
      targetsPageSchema,
      { signal },
    );
    return items;
  }

  // While the same release is open at this client, the answer is that download.
  async send(
    releaseId: string,
    clientId: string,
  ): Promise<Readonly<{ download: Download; isNew: boolean }>> {
    const { status, body } = await this.#client.requestAnswer(
      PATH,
      downloadSchema,
      {
        method: "POST",
        body: { release_id: releaseId, client_id: clientId },
      },
    );
    return { download: body, isNew: status === 201 };
  }

  giveUp(id: string): Promise<Download> {
    return this.#client.requestJson(`${PATH}/${id}/give-up`, downloadSchema, {
      method: "POST",
    });
  }

  handled(id: string): Promise<Download> {
    return this.#client.requestJson(`${PATH}/${id}/handled`, downloadSchema, {
      method: "POST",
    });
  }

  // The client answers now, so this can take some seconds.
  removalPlan(id: string, signal: AbortSignal): Promise<RemovalPlan> {
    return this.#client.requestJson(
      `${PATH}/${id}/removal`,
      removalPlanSchema,
      { signal, timeoutMs: CLIENT_TIMEOUT_MS },
    );
  }

  remove(id: string, way: RemovalWay): Promise<Download> {
    return this.#client.requestJson(`${PATH}/${id}/removal`, downloadSchema, {
      method: "POST",
      body: { way },
      timeoutMs: CLIENT_TIMEOUT_MS,
    });
  }

  retry(id: string): Promise<Download> {
    return this.#client.requestJson(`${PATH}/${id}/retry`, downloadSchema, {
      method: "POST",
    });
  }

  sendAgain(id: string): Promise<Download> {
    return this.#client.requestJson(
      `${PATH}/${id}/send-again`,
      downloadSchema,
      { method: "POST" },
    );
  }
}
