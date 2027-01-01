import { afterEach, beforeEach, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { ApiClient } from "../../../lib/api/http-client.js";
import { ApiError } from "../../../lib/api/errors.js";
import { formatExact } from "../../../lib/when.js";
import { SystemApi } from "../api/system-api.js";
import type { Connection, Connections } from "../api/system-schemas.js";
import { SystemApiContext } from "../system-context.js";
import {
  ConnectionsNotice,
  ConnectionStatus,
  FailedConnections,
} from "./connection-status.js";

// The clock moves only when a test moves it, so these tests show after how
// long a page that stays open tells something new.
const START = Date.parse("2026-12-31T12:00:00Z");
const ID = "7d8e9f0a-0000-4000-8000-000000000001";

beforeEach(() => {
  jest.useFakeTimers({ now: START });
});

afterEach(() => {
  jest.useRealTimers();
});

const works: Connection = {
  kind: "download_manager",
  id: ID,
  name: "Films",
  status: "ok",
  checked_at: "2026-12-31T12:00:00Z",
};
const fails: Connection = {
  ...works,
  status: "failed",
  failed_since: "2026-12-31T11:59:30Z",
  failure: "unreachable",
};

// The 10 milliseconds are for the answer to arrive and to be drawn.
async function seconds(count: number): Promise<void> {
  await act(() => jest.advanceTimersByTimeAsync(count * 1000 + 10));
}

async function openPage(first: Connection) {
  const api = new SystemApi(new ApiClient(new URL("http://localhost/")));
  let answer: () => Promise<Connections> = () =>
    Promise.resolve({ items: [first] });
  jest.spyOn(api, "connections").mockImplementation(() => answer());
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <SystemApiContext value={api}>
        <MemoryRouter>
          <ConnectionsNotice accountId="one" />
          <ConnectionStatus accountId="one" id={ID} />
          <FailedConnections accountId="one" />
        </MemoryRouter>
      </SystemApiContext>
    </QueryClientProvider>,
  );
  await seconds(0);
  return {
    answers(next: Connection) {
      answer = () => Promise.resolve({ items: [next] });
    },
    breaks() {
      answer = () => Promise.reject(new Error("Bloom is away"));
    },
    refuses(status: 401 | 403) {
      answer = () =>
        Promise.reject(
          new ApiError("http", "refused", { status, code: "refused" }),
        );
    },
  };
}

it("shows a new state within 15 seconds", async () => {
  const bloom = await openPage(works);
  expect(screen.getByText("Works")).toBeVisible();
  bloom.answers(fails);
  await seconds(15);
  expect(screen.getByText("Does not work")).toBeVisible();
  expect(
    screen.getByRole("region", { name: "Connections that do not work" }),
  ).toBeVisible();
  bloom.answers(works);
  await seconds(15);
  expect(screen.getByText("Works")).toBeVisible();
  expect(screen.queryByRole("region")).not.toBeInTheDocument();
});

it("says from when a state is that cannot be refreshed", async () => {
  const bloom = await openPage(fails);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  bloom.breaks();
  await seconds(60);
  // The old state stays, because it is the last one that is known.
  expect(screen.getByText("Does not work")).toBeVisible();
  const alert = screen.getByRole("alert");
  expect(alert).toHaveTextContent("could not be refreshed");
  expect(alert).toHaveTextContent(formatExact(new Date(START)));
  bloom.answers(works);
  await seconds(15);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.getByText("Works")).toBeVisible();
});

it("says it also when nothing was known to fail", async () => {
  const bloom = await openPage(works);
  bloom.breaks();
  await seconds(15);
  expect(screen.getByRole("alert")).toHaveTextContent("could not be refreshed");
});

it.each([401, 403] as const)(
  "shows no old state after the answer %i",
  async (status) => {
    const bloom = await openPage(works);
    bloom.refuses(status);
    await seconds(15);
    expect(screen.queryByText("Works")).not.toBeInTheDocument();
    expect(screen.getByText("State could not be loaded")).toBeVisible();
    bloom.answers(fails);
    await seconds(15);
    expect(screen.getByText("Does not work")).toBeVisible();
    bloom.refuses(status);
    await seconds(15);
    expect(screen.queryByText("Does not work")).not.toBeInTheDocument();
    expect(screen.queryByRole("region")).not.toBeInTheDocument();
  },
);

it.each([401, 403] as const)(
  "keeps nothing of an old state when a later refresh fails after %i",
  async (status) => {
    const bloom = await openPage(works);
    bloom.answers(fails);
    await seconds(15);
    expect(screen.getByRole("status")).toHaveTextContent("Films");
    bloom.refuses(status);
    await seconds(15);
    bloom.breaks();
    await seconds(15);
    expect(screen.queryByText("Does not work")).not.toBeInTheDocument();
    expect(screen.queryByText(/Films/)).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText("State could not be loaded")).toBeVisible();
    bloom.answers(works);
    await seconds(15);
    expect(screen.getByText("Works")).toBeVisible();
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  },
);

it("does not announce a failure that is too old as an answer", async () => {
  const bloom = await openPage(works);
  bloom.answers(fails);
  await seconds(15);
  expect(screen.getByRole("status")).toHaveTextContent("Films does not work.");
  bloom.answers({ ...works, status: "unchecked" });
  await seconds(15);
  expect(screen.getByText("Not checked")).toBeVisible();
  expect(screen.getByRole("status")).not.toHaveTextContent("works again");
});

it("announces a change once, and no refresh without one", async () => {
  const bloom = await openPage(works);
  const status = screen.getByRole("status");
  expect(status).toBeEmptyDOMElement();
  const spoken: string[] = [];
  const observer = new MutationObserver(() => {
    spoken.push(status.textContent);
  });
  observer.observe(status, {
    childList: true,
    characterData: true,
    subtree: true,
  });
  await seconds(30);
  bloom.answers(fails);
  await seconds(15);
  bloom.answers({ ...fails, checked_at: "2026-12-31T12:00:50Z" });
  await seconds(45);
  bloom.answers(works);
  await seconds(30);
  observer.disconnect();
  expect(spoken).toEqual(["Films does not work.", "Films works again."]);
});
