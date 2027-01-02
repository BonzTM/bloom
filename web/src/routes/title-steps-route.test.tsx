import { beforeEach, describe, expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import type {
  TitleTrail,
  TrailItem,
  TrailStep,
} from "../features/requests/api/trail-schemas.js";
import { formatExact } from "../lib/when.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const MANAGER = {
  kind: "download_manager",
  id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  name: "Films",
} as const;
const AT = "2027-01-01T12:00:00Z";

function item(steps: TrailStep[], change: Partial<TrailItem> = {}): TrailItem {
  return {
    request_id: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
    title: "Heat",
    year: 1995,
    status: "failed",
    seasons: [],
    steps,
    ...change,
  };
}

function serve(trail: Partial<TitleTrail>): void {
  server.use(
    http.get("*/api/v1/titles/:kind/tmdb/:id/trail", () =>
      HttpResponse.json({ items: [], truncated: false, ...trail }),
    ),
  );
}

async function steps(): Promise<string[]> {
  const list = await screen.findByRole("list", { name: "Steps" });
  return within(list)
    .getAllByRole("listitem")
    .map((entry) => entry.textContent);
}

beforeEach(() => {
  signInMockSession();
});

describe("OP-1 steps of a request", () => {
  it("names the step and the connection that failed, each with its time", async () => {
    serve({
      items: [
        item(
          [
            { step: "requested", at: AT },
            { step: "approved", at: AT },
            {
              step: "send_failed",
              at: AT,
              failure: "unreachable",
              connection: MANAGER,
            },
          ],
          { requester_username: "ada" },
        ),
      ],
    });
    renderApp("/requests/movies/949/steps");
    expect(
      await screen.findByRole("heading", { name: "Steps of Heat (1995)" }),
    ).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "Request for ada Failed" }),
    ).toBeVisible();
    const time = formatExact(AT);
    expect(await steps()).toEqual([
      `Requested${time}`,
      `Approved${time}`,
      `Could not be sent to Films${time}It did not answer.`,
    ]);
  });

  it("says since when a title has no download", async () => {
    const last = "2027-01-03T09:30:00Z";
    serve({
      items: [
        item([
          { step: "no_download", at: AT, last_at: last, connection: MANAGER },
        ]),
      ],
    });
    renderApp("/requests/movies/949/steps");
    expect(await steps()).toEqual([
      `No download at Films${formatExact(AT)}, last seen ${formatExact(last)}` +
        "It has the title, but nothing is downloading and there is no file.",
    ]);
  });

  it("says what was not recorded for an older request", async () => {
    serve({ items: [item([{ step: "sent" }, { step: "failed", at: AT }])] });
    renderApp("/requests/movies/949/steps");
    expect(await steps()).toEqual([
      "Sent to the download managerTime not recorded",
      `Failed${formatExact(AT)}The reason was not recorded.`,
    ]);
  });

  it("offers a retry when the steps cannot be loaded", async () => {
    server.use(
      http.get("*/api/v1/titles/:kind/tmdb/:id/trail", () =>
        HttpResponse.json(
          { code: "internal_error", message: "internal error" },
          { status: 500 },
        ),
      ),
    );
    renderApp("/requests/movies/949/steps");
    expect(
      await screen.findByText("The steps could not be loaded."),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible();
  });
});

describe("OP-2 steps of a request", () => {
  it("shows a member no names, and no link to a page that they may not open", async () => {
    setMockPermissions(["requests.read.own"]);
    serve({
      items: [item([{ step: "send_failed", at: AT, failure: "refused" }])],
    });
    renderApp("/requests/movies/949/steps");
    expect(await steps()).toEqual([
      `Could not be sent to the download manager${formatExact(AT)}It refused the title.`,
    ]);
    expect(
      screen.getByRole("heading", { name: "Request Failed" }),
    ).toBeVisible();
    expect(screen.queryByRole("link", { name: /Heat/ })).toBeNull();
  });

  it("says nothing about the request of somebody else", async () => {
    server.use(
      http.get("*/api/v1/titles/:kind/tmdb/:id/trail", () =>
        HttpResponse.json(
          { code: "not_found", message: "resource not found" },
          { status: 404 },
        ),
      ),
    );
    renderApp("/requests/series/949/steps");
    expect(
      await screen.findByText(
        "There is no request for this title that you can see.",
      ),
    ).toBeVisible();
  });

  it("is closed to a person without requests", async () => {
    setMockPermissions(["stats.read.own"]);
    renderApp("/requests/movies/949/steps");
    expect(
      await screen.findByRole("heading", { name: "Access denied" }),
    ).toBeVisible();
  });
});
