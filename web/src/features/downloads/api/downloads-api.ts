import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  downloadSchema,
  downloadsPageSchema,
  targetsPageSchema,
  type Download,
  type DownloadsPage,
  type DownloadTarget,
  type DownloadView,
} from "./download-schemas.js";

const PATH = "api/v1/downloaders/downloads";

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

  sendAgain(id: string): Promise<Download> {
    return this.#client.requestJson(
      `${PATH}/${id}/send-again`,
      downloadSchema,
      { method: "POST" },
    );
  }
}
