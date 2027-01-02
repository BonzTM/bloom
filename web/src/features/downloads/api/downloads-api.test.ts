import { expect, it } from "@jest/globals";
import { delay, http, HttpResponse } from "msw";
import { ApiClient } from "../../../lib/api/http-client.js";
import { mockDownload } from "../../../mocks/download-handlers.js";
import { server } from "../../../test/server.js";
import { DownloadsApi } from "./downloads-api.js";

// The server asks the download client first, and that can take longer than the usual time. A page
// that gives up would say that it failed, while the removal goes on.
it("waits longer for what the download client has to answer", async () => {
  const api = new DownloadsApi(new ApiClient(new URL("http://localhost/"), 20));
  const { id } = mockDownload(1);
  const path = "*/api/v1/downloaders/downloads";
  const late = (body: object) => async () => {
    await delay(200);
    return HttpResponse.json(body);
  };
  server.use(
    http.get(`${path}/:id/removal`, late({ way: "keep_files" })),
    http.post(`${path}/:id/removal`, late(mockDownload(1))),
    http.post(`${path}/:id/handled`, late(mockDownload(1))),
  );
  const { signal } = new AbortController();
  expect(await api.removalPlan(id, signal)).toEqual({ way: "keep_files" });
  expect(await api.remove(id, { way: "keep_files" })).toHaveProperty("id", id);
  await expect(api.handled(id)).rejects.toThrow();
});
