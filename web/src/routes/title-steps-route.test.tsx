import { beforeEach, describe, expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import type {
  TitleTrail,
  TrailDownload,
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
      HttpResponse.json({
        items: [],
        truncated: false,
        downloads: [],
        downloads_truncated: false,
        ...trail,
      }),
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

const CLIENT = {
  kind: "download_client",
  id: "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
  name: "SABnzbd",
} as const;
const LATER = "2027-02-02T12:00:00Z";

function download(change: Partial<TrailDownload> = {}): TrailDownload {
  return {
    title: "Heat",
    year: 1995,
    steps: [
      { step: "download_waits", at: AT },
      { step: "download_sent", at: AT },
      { step: "download_failed", at: LATER },
    ],
    ...change,
  };
}

describe("OP-1 and OP-2 steps of a download", () => {
  it("shows an approver which client failed, and no release", async () => {
    setMockPermissions(["requests.approve"]);
    serve({
      downloads: [
        download({
          season: 2,
          episode: 3,
          steps: [
            { step: "download_waits", at: AT, connection: CLIENT },
            { step: "download_sent", connection: CLIENT },
            { step: "download_failed", at: LATER, connection: CLIENT },
            { step: "download_retried", at: LATER, connection: CLIENT },
            { step: "download_waits", at: LATER, connection: CLIENT },
            {
              step: "download_not_sent",
              at: LATER,
              failure: "not_found",
              connection: { kind: "indexer_site", id: "s", name: "My site" },
            },
          ],
        }),
      ],
      downloads_truncated: true,
    });
    renderApp("/requests/movies/949/steps");
    expect(
      await screen.findByRole("heading", { name: "Steps of Heat (1995)" }),
    ).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "Download of Season 2, episode 3" }),
    ).toBeVisible();
    const [time, later] = [formatExact(AT), formatExact(LATER)];
    expect(await steps()).toEqual([
      `Release chosen${time}`,
      "Sent to SABnzbdTime not recorded",
      `Failed at SABnzbd${later}`,
      `Sent once more${later}`,
      `Release chosen${later}`,
      `Could not be sent: My site${later}It does not have the release any more.`,
    ]);
    expect(screen.getByText("Older downloads are not shown.")).toBeVisible();
    expect(screen.queryByRole("link", { name: "Open Downloads" })).toBeNull();
  });

  it("says what happened to the files of a removed job", async () => {
    setMockPermissions(["requests.approve"]);
    serve({
      downloads: [
        download({
          steps: [
            {
              step: "download_removed_with_files",
              at: AT,
              connection: CLIENT,
            },
            {
              step: "download_removed_to_trash",
              at: LATER,
              connection: CLIENT,
            },
            { step: "download_paused", at: LATER, connection: CLIENT },
          ],
        }),
      ],
    });
    renderApp("/requests/movies/949/steps");
    await screen.findByRole("heading", { name: "Download" });
    expect(await steps()).toEqual([
      `Removed from SABnzbd with its files${formatExact(AT)}`,
      `Removed from SABnzbd, files in its trash${formatExact(LATER)}`,
      `Paused by Bloom at SABnzbd${formatExact(LATER)}`,
    ]);
  });

  it("shows a member steps and times only", async () => {
    setMockPermissions(["requests.read.own"]);
    serve({
      items: [item([{ step: "requested", at: AT }])],
      downloads: [
        download({
          steps: [
            { step: "download_waits", at: AT, failure: "unreachable" },
            { step: "download_runs", last_at: LATER },
            { step: "download_stopped" },
            { step: "download_paused", at: LATER },
          ],
        }),
      ],
    });
    renderApp("/requests/movies/949/steps");
    await screen.findByRole("heading", { name: "Download" });
    const lists = screen.getAllByRole("list", { name: "Steps" });
    const texts = lists.map((list) =>
      within(list)
        .getAllByRole("listitem")
        .map((entry) => entry.textContent),
    );
    expect(texts).toHaveLength(2);
    expect(texts[1]).toEqual([
      `Waits to be sent${formatExact(AT)}It did not answer.`,
      `In progress at the download clientLast seen ${formatExact(LATER)}`,
      "The download client waits for a personTime not recorded",
      `Paused${formatExact(LATER)}`,
    ]);
  });

  it("shows who manages downloads the release, its folder, and the way to it", async () => {
    setMockPermissions(["requests.approve", "downloads.manage"]);
    serve({
      downloads: [
        download({
          id: "dddddddd-dddd-4ddd-8ddd-dddddddddddd",
          release: "Heat.1995.1080p",
          folder: "/data/heat",
        }),
      ],
    });
    renderApp("/requests/movies/949/steps");
    expect(
      await screen.findByText(/Heat\.1995\.1080p in \/data\/heat/),
    ).toBeVisible();
    expect(
      screen.getByRole("link", { name: "Open Downloads" }),
    ).toHaveAttribute("href", "/downloads");
  });
});
