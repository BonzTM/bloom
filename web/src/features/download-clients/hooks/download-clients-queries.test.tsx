import { afterEach, beforeEach, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { ApiClient } from "../../../lib/api/http-client.js";
import { mockDownloadClient } from "../../../mocks/download-client-handlers.js";
import { DownloadClientsApi } from "../api/download-clients-api.js";
import { DownloadClientsApiContext } from "../download-clients-context.js";
import { useDownloadClients } from "./download-clients-queries.js";

beforeEach(() => {
  jest.useFakeTimers();
});

afterEach(() => {
  jest.useRealTimers();
});

function Logins(): ReactNode {
  const clients = useDownloadClients("one", true).data?.pages[0]?.items ?? [];
  return clients.map((client) => (
    <p key={client.id}>{client.login_refused ? "Refused" : "Accepted"}</p>
  ));
}

// Somebody changes the password at the client, and the next check of Bloom finds it.
it("shows a refused login on a page that stays open", async () => {
  const api = new DownloadClientsApi(
    new ApiClient(new URL("http://localhost/")),
  );
  const list = jest
    .spyOn(api, "list")
    .mockResolvedValue({ items: [mockDownloadClient], next_cursor: "" });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <DownloadClientsApiContext value={api}>
        <Logins />
      </DownloadClientsApiContext>
    </QueryClientProvider>,
  );
  await act(() => jest.advanceTimersByTimeAsync(10));
  expect(screen.getByText("Accepted")).toBeVisible();
  list.mockResolvedValue({
    items: [{ ...mockDownloadClient, login_refused: true }],
    next_cursor: "",
  });
  await act(() => jest.advanceTimersByTimeAsync(15_000));
  expect(screen.getByText("Refused")).toBeVisible();
});
