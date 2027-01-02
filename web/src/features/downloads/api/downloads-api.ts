import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  downloadSchema,
  downloadsPageSchema,
  type Download,
  type DownloadsPage,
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

  giveUp(id: string): Promise<Download> {
    return this.#client.requestJson(`${PATH}/${id}/give-up`, downloadSchema, {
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
