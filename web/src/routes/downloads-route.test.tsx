import { afterEach, expect, it, jest } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { Download } from "../features/downloads/api/download-schemas.js";
import { nextRead } from "../features/downloads/hooks/downloads-queries.js";
import {
  mockDownload,
  mockDownloadsActed,
  setMockDownloads,
  setMockRemovalPlan,
} from "../mocks/download-handlers.js";
import { setMockPermissions, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  setMockDownloaders,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

afterEach(() => {
  jest.restoreAllMocks();
});

const LIST = "*/api/v1/downloaders/downloads";

function signIn(...more: Parameters<typeof setMockPermissions>[0]): void {
  signInMockSession();
  setMockPermissions(["downloads.manage", "releases.search", ...more]);
  setMockDownloaders();
}

const job = (more: Partial<NonNullable<Download["job"]>> = {}) => ({
  state: "downloading" as const,
  left: 500_000_000,
  size: 1_500_000_000,
  seen_at: new Date().toISOString(),
  ...more,
});

function uncertain(number: number, more: Partial<Download> = {}): Download {
  return mockDownload(number, {
    phase: "uncertain",
    reason: "timeout",
    sent_at: "2027-01-02T12:01:00Z",
    ...more,
  });
}

const rowOf = async (name: RegExp): Promise<HTMLElement> => {
  const found = (await screen.findByRole("rowheader", { name })).closest("tr");
  if (found === null) {
    throw new Error("no row");
  }
  return found;
};

it("is in the menu only with the permission and while the module is on", async () => {
  signIn("requests.create");
  const first = renderApp("/");
  expect(
    await screen.findByRole("link", { name: "Downloads" }),
  ).toHaveAttribute("href", "/downloads");
  first.unmount();

  setMockModule("on");
  setMockPermissions(["releases.search", "requests.create"]);
  renderApp("/");
  await screen.findByRole("link", { name: "Find releases" });
  expect(screen.queryByRole("link", { name: "Downloads" })).toBeNull();
});

it("shows each state in words, with what is missing and why", async () => {
  signIn();
  const following = (number: number, more: Parameters<typeof job>[0]) =>
    mockDownload(number, { phase: "following", job: job(more) });
  setMockDownloads([
    mockDownload(1, {
      reason: "site_daily_limit",
      next_try_at: "2027-01-02T13:00:00Z",
    }),
    mockDownload(2, { phase: "sending" }),
    following(3, {}),
    following(4, { state: "queued" }),
    following(5, { state: "paused" }),
    following(6, { state: "processing", left: 0 }),
    following(7, { state: "unknown", client_state: "Repairing" }),
    following(8, { problem: "invalid_size" }),
    following(9, { problem: "no_id" }),
    following(10, { problem: "unreadable" }),
  ]);
  renderApp("/downloads");
  for (const [number, ...texts] of [
    [1, "Waiting", "The daily limit of files of Site is reached.", "Next try"],
    [2, "Being sent"],
    [3, "Downloading", "500 MB of 1.5 GB left", "Last seen"],
    [4, "In the queue"],
    [5, "Paused"],
    [6, "Processing"],
    [7, "Unknown", "Repairing"],
    [8, "Downloading", "Its size is not a number. The rest is from before."],
    [9, "Downloading", "The client gave it no ID."],
    [10, "Downloading", "Bloom could not read what the client said about it."],
  ] as const) {
    const row = await rowOf(new RegExp(`^Release\\.${String(number)}\\b`, "u"));
    for (const text of texts) {
      expect(row).toHaveTextContent(text);
    }
  }
});

it("says what stalls, and what its client has no more", async () => {
  signIn();
  const gone = { missing_since: "2027-01-02T11:00:00Z" };
  const following = (number: number, more: Partial<Download>) =>
    mockDownload(number, { phase: "following", job: job(), ...more });
  setMockDownloads([
    following(1, {
      stalled: true,
      idle_seconds: 3_660,
      last_byte_at: "2027-01-02T11:00:00Z",
    }),
    following(2, { stalled: true, idle_seconds: 90_000 }),
    following(3, gone),
    following(4, { ...gone, job: job({ state: "failed" }) }),
  ]);
  const first = renderApp("/downloads?view=attention");
  for (const [number, ...texts] of [
    [
      1,
      "Stalled",
      "No new part for 1h 1m. The last one came",
      "qBittorrent can be paused",
    ],
    [
      2,
      "Stalled",
      "500 MB of 1.5 GB left",
      "No new part for 25h. None came since Bloom follows it.",
    ],
    [3, "Missing", "Alpha does not have it any more since"],
    [4, "Failed", "Not at Alpha any more."],
  ] as const) {
    const row = await rowOf(new RegExp(`^Release\\.${String(number)}`, "u"));
    for (const text of texts) {
      expect(row).toHaveTextContent(text);
    }
  }
  first.unmount();

  setMockDownloads([
    following(5, { ...gone, job: job({ state: "finished", left: 0 }) }),
  ]);
  renderApp("/downloads?view=ended");
  const ended = await rowOf(/^Release\.5/u);
  expect(ended).toHaveTextContent("Finished");
  expect(ended).toHaveTextContent("Not at Alpha any more.");
});

it("names what came from a title page by its title", async () => {
  signIn();
  setMockDownloads([
    mockDownload(1, {
      title: { name: "Zoë", year: 2026, season: 2, episode: 0 },
    }),
  ]);
  renderApp("/downloads");
  const row = await rowOf(/^Zoë \(2026\) season 2 episode 0/u);
  expect(within(row).getByText("Release.1")).toBeInTheDocument();
});

it("keeps what needs a person apart, and counts it in each view", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    uncertain(1),
    mockDownload(2, { phase: "failed", reason: "site_gone" }),
    mockDownload(3, {
      phase: "following",
      job: job({ state: "failed", failure: "missing articles" }),
    }),
    mockDownload(4, {
      phase: "following",
      job: job({ state: "finished", left: 0, location: "/data/tv/four" }),
    }),
    mockDownload(5, { phase: "given_up" }),
  ]);
  const { router } = renderApp("/downloads");
  expect(await screen.findByText("No download is running.")).toBeVisible();
  const needs = await screen.findByRole("link", { name: "Needs you (3)" });
  await user.click(needs);
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent(
    "Alpha gave no clear answer, so it can have it.",
  );
  expect(await rowOf(/^Release\.2/u)).toHaveTextContent(
    "Site does not have this file any more.",
  );
  expect(
    within(await rowOf(/^Release\.3/u)).getAllByText("missing articles"),
  ).toHaveLength(2); // Beside the state, and in the details.
  expect(screen.getByRole("link", { name: "Needs you (3)" })).toHaveFocus();
  expect(router.state.location.search).toBe("?view=attention");

  await user.click(screen.getByRole("link", { name: "Ended" }));
  expect(await rowOf(/^Release\.4/u)).toHaveTextContent("In /data/tv/four");
  expect(await rowOf(/^Release\.5/u)).toHaveTextContent("Given up");
});

it("gives up one that waits, says so once, and keeps the keyboard in the list", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { reason: "unreachable" })]);
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Give up Release.1" }),
  );
  expect(
    await screen.findByText(
      "Gave up Release.1. If Alpha got it at this moment, Bloom follows it again.",
    ),
  ).toHaveAttribute("role", "status");
  expect(screen.getByRole("heading", { name: "Running" })).toHaveFocus();
  expect(await screen.findByText("No download is running.")).toBeVisible();
  expect(mockDownloadsActed()).toEqual(["give up Release.1"]);
});

it("handles what ended, without a question, and says where it is", async () => {
  const user = userEvent.setup();
  signIn();
  const following = (number: number, more: Partial<Download>) =>
    mockDownload(number, { phase: "following", job: job(), ...more });
  const done = job({ state: "finished", left: 0, location: "/data/one" });
  setMockDownloads([
    following(1, {
      job: done,
      leftover: true,
      ended_at: "2026-12-01T12:00:00Z",
    }),
    following(2, { job: job({ state: "failed" }) }),
    following(3, { missing_since: "2027-01-02T11:00:00Z" }),
    following(4, { stalled: true, idle_seconds: 3_600 }),
  ]);
  renderApp("/downloads?view=attention");
  const first = await rowOf(/^Release\.1/u);
  expect(first).toHaveTextContent(/Finished.*and nobody handled it\./u);
  expect(
    within(await rowOf(/^Release\.4/u)).queryByRole("button", {
      name: /^Handled/u,
    }),
  ).toBeNull();
  for (const number of [1, 2, 3]) {
    const name = `Release.${String(number)}`;
    await user.click(screen.getByRole("button", { name: `Handled ${name}` }));
    expect(
      await screen.findByText(`${name} is handled. You find it under Ended.`),
    ).toHaveAttribute("role", "status");
    await waitFor(() => {
      expect(
        screen.queryByRole("rowheader", { name: new RegExp(`^${name}`, "u") }),
      ).toBeNull();
    });
    expect(screen.getByRole("heading", { name: "Needs you" })).toHaveFocus();
  }
  expect(screen.queryByRole("dialog")).toBeNull();
  await user.click(screen.getByRole("link", { name: "Ended" }));
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent("In /data/one");
  expect(row).toHaveTextContent("Handled just now");
  expect(within(row).queryByRole("button", { name: /^Handled/u })).toBeNull();
});

const atUsenet = (number: number, more: Partial<Download> = {}): Download =>
  mockDownload(number, {
    phase: "following",
    job: job(),
    client: { ...mockDownload(number).client, kind: "nzbget" },
    ...more,
  });

it("removes a job and keeps its files, after a question that says where", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([atUsenet(1)]);
  setMockRemovalPlan({
    way: "keep_files",
    size: 1_500_000_000,
    folder: "/data/one",
  });
  renderApp("/downloads");
  const button = await screen.findByRole("button", {
    name: "Remove… Release.1",
  });
  await user.click(button);
  const question = screen.getByRole("dialog", {
    name: "Remove this download?",
  });
  expect(question).toHaveTextContent("At Alpha: bloom-1");
  const confirm = await within(question).findByRole("button", {
    name: "Remove the job, keep its files",
  });
  expect(question).toHaveTextContent(
    /Size: 1\.5 GB.*Bloom deletes no file\..*Its files stay in \/data\/one\./u,
  );
  await user.click(within(question).getByRole("button", { name: "Cancel" }));
  expect(button).toHaveFocus();
  expect(mockDownloadsActed()).toEqual([]);

  await user.click(button);
  await user.click(
    await screen.findByRole("button", { name: confirm.textContent }),
  );
  expect(
    await screen.findByText(
      "Bloom removed Release.1 at Alpha, and its files are still there. You find it under Needs you.",
    ),
  ).toHaveAttribute("role", "status");
  expect(mockDownloadsActed()).toEqual(["keep_files Release.1"]);
  await user.click(screen.getByRole("link", { name: /^Needs you/u }));
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent("Removed");
  expect(row).toHaveTextContent("Bloom removed it at Alpha just now");
  expect(row).toHaveTextContent("in its folder for what is not complete.");
  expect(within(row).queryByRole("button", { name: /^Remove/u })).toBeNull();
  await user.click(within(row).getByRole("button", { name: /^Handled/u }));
  expect(
    await screen.findByText("Release.1 is handled. You find it under Ended."),
  ).toBeVisible();
});

it.each([
  [
    { asked_minutes: 4_320, asked_ratio: 1, minutes: 1_860, ratio: 0.42 },
    "Site asks for 72h of seeding and a ratio of 1. This torrent has 31h and a ratio of 0.42. It is not seeded any more after the removal, so look at the rules of Site first.",
  ],
  [
    { asked_minutes: 2_880, minutes: 2_880, ratio: 0.1 },
    "Site asks for 48h of seeding. This torrent has 48h and a ratio of 0.1. It is not seeded any more after the removal.",
  ],
  [
    { asked_ratio: 1.1, minutes: 9_000, ratio: 1.09 },
    "Site asks for a ratio of 1.1. This torrent has 150h and a ratio of 1.09. It is not seeded any more after the removal, so look at the rules of Site first.",
  ],
  [undefined, "It is not seeded any more after that."],
])("says what the site wants seeded: %j", async (seeding, text) => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, { phase: "following", job: job({ state: "finished" }) }),
  ]);
  setMockRemovalPlan({ way: "keep_files", folder: "/data/one", seeding });
  renderApp("/downloads?view=ended");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  const question = screen.getByRole("dialog");
  expect(await within(question).findByText(text)).toBeVisible();
  expect(question).toHaveTextContent("The torrent leaves Alpha");
  expect(within(question).queryAllByText("Not seeded enough yet")).toHaveLength(
    text.includes("look at the rules") ? 1 : 0,
  );
  await user.click(
    within(question).getByRole("button", {
      name: "Remove the job, keep its files",
    }),
  );
  expect(await screen.findByText(/Bloom removed Release\.1/u)).toBeVisible();
});

const deletion = (count: number) => ({
  fingerprint: "1.print",
  count,
  size: 5_200_000_000,
  files: Array.from({ length: Math.min(count, 20) }, (_, index) => ({
    path: `/data/one/${String(index + 1)}.mkv`,
    size: 1,
  })),
});

it("deletes the files only after the second choice, and shows them first", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, { phase: "following", job: job({ state: "finished" }) }),
  ]);
  setMockRemovalPlan({
    way: "keep_files",
    folder: "/data/one",
    deletion: deletion(414),
  });
  renderApp("/downloads?view=ended");
  const open = await screen.findByRole("button", { name: "Remove… Release.1" });
  await user.click(open);
  const question = screen.getByRole("dialog");
  const keeps = await within(question).findByRole("radio", {
    name: "Keep them",
  });
  const deletes = within(question).getByRole("radio", {
    name: "Delete them too: 414 files, 5.2 GB",
  });
  expect(keeps).toBeChecked();
  expect(question).toHaveTextContent("Its files are in /data/one.");
  expect(question).not.toHaveTextContent("1.mkv");
  await user.click(deletes);
  await user.keyboard("{Enter}");
  expect(mockDownloadsActed()).toEqual([]);
  const files = within(question).getByRole("group", {
    name: "Files to delete",
  });
  expect(within(files).getAllByRole("listitem")).toHaveLength(20);
  expect(files).toHaveTextContent("And 394 more files.");
  expect(files).toHaveTextContent("also for your media library");
  expect(
    within(question).queryByRole("button", { name: /keep its files/u }),
  ).toBeNull();
  await user.click(
    within(question).getByRole("button", { name: "Delete 414 files" }),
  );
  expect(
    await screen.findByText(
      "Bloom removed Release.1 at Alpha, with its files. You find it under Ended.",
    ),
  ).toBeVisible();
  expect(mockDownloadsActed()).toEqual(["delete_files Release.1"]);
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent(
    /Removed.*Bloom removed it at Alpha just now.*, with its files\./u,
  );
  expect(
    within(row)
      .getAllByRole("button")
      .map((one) => one.textContent),
  ).toEqual(["Block… Release.1"]);
});

it("sends a broken download once more after it was deleted with its files", async () => {
  const user = userEvent.setup();
  signIn();
  const deleted = (number: number, more: Partial<Download>) =>
    mockDownload(number, {
      phase: "following",
      job: job({ state: "failed" }),
      removed_at: "2027-01-02T12:00:00Z",
      handled_at: "2027-01-02T12:00:00Z",
      handled_how: "files_deleted",
      files_gone: "files_deleted",
      ...more,
    });
  setMockDownloads([
    deleted(1, { retry: "possible" }),
    deleted(2, { handled_how: "retried" }),
  ]);
  renderApp("/downloads?view=ended");
  const before = await rowOf(/^Release\.2/u);
  expect(before).toHaveTextContent(", with its files.");
  expect(before).toHaveTextContent("Sent again");
  expect(within(before).queryByRole("button", { name: /^Retry/u })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Retry Release.1" }));
  expect(mockDownloadsActed()).toEqual(["retry Release.1"]);
});

it("does not say that the files are there when nobody knows", async () => {
  const user = userEvent.setup();
  signIn();
  const download = mockDownload(1, { phase: "following", job: job() });
  setMockDownloads([download]);
  setMockRemovalPlan({ way: "keep_files", deletion: deletion(1) });
  server.use(
    http.post(`${LIST}/:id/removal`, () =>
      HttpResponse.json({
        ...download,
        removed_at: "2027-01-02T12:00:00Z",
        files_unclear: true,
        updated_at: download.created_at,
      }),
    ),
  );
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  await user.click(await screen.findByRole("radio", { name: /^Delete/u }));
  await user.click(screen.getByRole("button", { name: "Delete 1 file" }));
  expect(
    await screen.findByText(
      "Bloom removed Release.1 at Alpha, and has not seen that its files are gone. You find it under Needs you.",
    ),
  ).toBeVisible();
});

it("says that the trash still takes space", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { phase: "following", job: job() })]);
  setMockRemovalPlan({
    way: "keep_files",
    deletion: { ...deletion(3), trash: true },
  });
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  await user.click(
    await screen.findByRole("radio", {
      name: "Move them to the trash too: 3 files, 5.2 GB",
    }),
  );
  expect(
    screen.getByRole("group", { name: "Files to delete" }),
  ).toHaveTextContent("In the trash of the client, they still take space.");
  await user.click(
    screen.getByRole("button", { name: "Move 3 files to the trash" }),
  );
  expect(
    await screen.findByText(/and its files are in the trash there/u),
  ).toBeVisible();
  await user.click(screen.getByRole("link", { name: "Ended" }));
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent(
    "its files are in the trash of Alpha. They still take space there.",
  );
});

it("keeps the files when the person goes back to the first choice", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { phase: "following", job: job() })]);
  setMockRemovalPlan({ way: "keep_files", deletion: deletion(1) });
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  await user.click(
    await screen.findByRole("radio", {
      name: "Delete them too: 1 file, 5.2 GB",
    }),
  );
  expect(screen.getByRole("button", { name: "Delete 1 file" })).toBeVisible();
  await user.click(screen.getByRole("radio", { name: "Keep them" }));
  await user.click(
    screen.getByRole("button", { name: "Remove the job, keep its files" }),
  );
  await screen.findByText(/Its files|its files are still there/u);
  expect(mockDownloadsActed()).toEqual(["keep_files Release.1"]);
});

it.each([
  ["shared", "Another torrent at Alpha has some of these files too."],
  ["crowded", "More than 50 other torrents lie in the same folder at Alpha."],
  ["busy", "Alpha checks the files now."],
  ["missing", "Alpha does not find the files now. A disk can be away."],
  ["unknown", "Alpha does not say exactly which files these are."],
])("says why the files must stay: %s", async (refusal, text) => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { phase: "following", job: job() })]);
  setMockRemovalPlan({ way: "keep_files", deletion: { refusal } });
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  const question = screen.getByRole("dialog");
  expect(
    await within(question).findByText(new RegExp(text, "u")),
  ).toBeVisible();
  expect(within(question).queryByRole("radio")).toBeNull();
  expect(
    within(question).getByRole("button", {
      name: "Remove the job, keep its files",
    }),
  ).toBeVisible();
});

it("says that the files have changed since the question, and what nobody knows", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, { phase: "following", job: job() }),
    mockDownload(2, {
      phase: "following",
      job: job({ state: "finished", location: "/data/two" }),
      removed_at: "2027-01-02T12:00:00Z",
      files_unclear: true,
    }),
  ]);
  setMockRemovalPlan({ way: "keep_files", deletion: deletion(2) });
  server.use(
    http.post(`${LIST}/:id/removal`, () =>
      indexerRefusal(409, "download_files_changed"),
    ),
  );
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  await user.click(await screen.findByRole("radio", { name: /^Delete/u }));
  await user.click(screen.getByRole("button", { name: "Delete 2 files" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "So nothing was deleted. Choose Remove again",
  );
  await user.click(screen.getByRole("link", { name: /^Needs you/u }));
  const row = await rowOf(/^Release\.2/u);
  expect(row).toHaveTextContent(
    "Its files were to go too, but Bloom has not seen that they are gone. Look for them: /data/two",
  );
  expect(within(row).getByRole("button", { name: /^Handled/u })).toBeVisible();
});

it("pauses what the client would delete with its folder", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([atUsenet(1)]);
  setMockRemovalPlan({ way: "pause", folder: "/data/inter/one" });
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  await user.click(
    await screen.findByRole("button", { name: "Pause it there" }),
  );
  expect(
    await screen.findByText(
      "Bloom paused Release.1 at Alpha. You find it under Ended.",
    ),
  ).toBeVisible();
  await user.click(screen.getByRole("link", { name: "Ended" }));
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent(/Paused.*Bloom paused it just now/u);
  expect(row).toHaveTextContent("The job and its folder stay at Alpha.");
  expect(
    within(row).queryByRole("button", { name: /^(Handled|Remove)/u }),
  ).toBeNull();
});

it.each([
  [
    { refusal: "deletes_folder", folder: "/data/one" },
    "remove the job in NZBGet",
  ],
  [{ refusal: "busy" }, "Wait until it is done"],
  [{ refusal: "something_new" }, "Remove it at the client."],
])("offers nothing when the client says %j", async (plan, text) => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([atUsenet(1, { job: job({ state: "failed" }) })]);
  setMockRemovalPlan(plan);
  renderApp("/downloads?view=attention");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  const question = screen.getByRole("dialog");
  expect(
    await within(question).findByText(new RegExp(text, "u")),
  ).toBeVisible();
  expect(
    within(question)
      .getAllByRole("button")
      .map((one) => one.textContent),
  ).toEqual(["Close", "Close"]);
});

it.each([
  { way: "keep_files", inside: true, folder: "/incomplete" },
  { way: "pause", folder: "/inter/one" },
  { refusal: "deletes_folder", folder: "/inter/one" },
  { refusal: "busy" },
] as const)("names the size in the question for %j", async (plan) => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([atUsenet(1)]);
  setMockRemovalPlan({ ...plan, size: 1_500_000_000 });
  renderApp("/downloads");
  await user.click(
    await screen.findByRole("button", { name: "Remove… Release.1" }),
  );
  expect(
    await within(screen.getByRole("dialog")).findByText("Size: 1.5 GB"),
  ).toBeVisible();
});

it("says why the client gave no answer to the question, and what changed after it", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([atUsenet(1)]);
  setMockRemovalPlan({ way: "keep_files" });
  server.use(
    http.get(
      `${LIST}/:id/removal`,
      () =>
        HttpResponse.json(
          {
            code: "download_client_check_failed",
            message: "m",
            reason: "unreachable",
            request_id: "r",
          },
          { status: 422 },
        ),
      { once: true },
    ),
    http.post(`${LIST}/:id/removal`, () =>
      indexerRefusal(409, "download_removal_changed"),
    ),
  );
  renderApp("/downloads");
  const button = await screen.findByRole("button", {
    name: "Remove… Release.1",
  });
  await user.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Nothing was removed. The client does not answer.",
  );
  const closes = screen.getAllByRole("button", { name: "Close" });
  expect(closes).toHaveLength(2);
  for (const close of closes.slice(1)) {
    await user.click(close);
  }
  await user.click(button);
  await user.click(
    await screen.findByRole("button", {
      name: "Remove the job, keep its files",
    }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The job has changed since the question, so nothing was done.",
  );
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("opens the list after a step back from a version that can do more", async () => {
  signIn();
  setMockDownloads([
    atUsenet(1, { removal: { way: "something_new", state: "unclear" } }),
    atUsenet(2, {
      job: job({ state: "finished", location: "/data/two" }),
      removed_at: "2027-01-02T12:00:00Z",
      handled_at: "2027-01-02T12:00:00Z",
      handled_how: "files_somewhere",
    }),
    atUsenet(3),
  ]);
  const first = renderApp("/downloads");
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent(
    "Alpha gave no clear answer to something that this version of Bloom does not know.",
  );
  expect(await rowOf(/^Release\.3/u)).toBeVisible();
  first.unmount();
  renderApp("/downloads?view=ended");
  const row = await rowOf(/^Release\.2/u);
  expect(row).toHaveTextContent("Bloom removed it at Alpha");
  expect(row).not.toHaveTextContent("still there");
});

it("says how a removal without an answer stands, and offers it again", async () => {
  signIn();
  const removal = (number: number, state: "running" | "unclear" | "failed") =>
    atUsenet(number, { removal: { way: "keep_files", state } });
  setMockDownloads([
    removal(1, "running"),
    removal(2, "unclear"),
    removal(3, "failed"),
  ]);
  renderApp("/downloads");
  for (const [number, text, buttons] of [
    [1, "Bloom asked Alpha to remove it, and has no answer yet.", 0],
    [2, "Alpha gave no clear answer to the removal.", 1],
    [3, "The removal did not get through.", 1],
  ] as const) {
    const row = await rowOf(new RegExp(`^Release\\.${String(number)}`, "u"));
    expect(row).toHaveTextContent(text);
    expect(within(row).queryAllByRole("button")).toHaveLength(buttons);
  }
});

it("asks before it sends an uncertain one again, and says where to look", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([uncertain(1, { title: { name: "Zoë" } })]);
  renderApp("/downloads?view=attention");
  const button = await screen.findByRole("button", { name: "Send again Zoë" });
  await user.click(button);
  const question = screen.getByRole("dialog", { name: "Send it again?" });
  expect(question).toHaveTextContent(/Zoë.*Bloom sent this to Alpha/u);
  expect(question).toHaveTextContent(
    "Look in Alpha for a torrent with the tag bloom-1. If it is there, this makes a second job",
  );
  await user.click(within(question).getByRole("button", { name: "Cancel" }));
  expect(button).toHaveFocus();
  expect(mockDownloadsActed()).toEqual([]);

  await user.click(button);
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", {
      name: "Send again",
    }),
  );
  expect(
    await screen.findByText("Bloom sends Zoë again. See Running."),
  ).toBeVisible();
  expect(screen.getByRole("heading", { name: "Needs you" })).toHaveFocus();
  expect(mockDownloadsActed()).toEqual(["send again Release.1"]);
});

it("names the job as the client shows it", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    uncertain(1, {
      job_name: "Release.1 [bloom-1]",
      client: { ...mockDownload(1).client, kind: "sabnzbd" },
    }),
  ]);
  renderApp("/downloads?view=attention");
  await user.click(
    await screen.findByRole("button", { name: "Give up Release.1" }),
  );
  const question = screen.getByRole("dialog", { name: "Give it up?" });
  expect(question).toHaveTextContent(
    "Look in Alpha for a job with the name Release.1 [bloom-1].",
  );
  expect(question).toHaveTextContent("shows up there within a day");
});

it("does not offer Send again without the permission to search, and says why", async () => {
  signInMockSession();
  setMockPermissions(["downloads.manage"]);
  setMockDownloaders();
  setMockDownloads([uncertain(1, { reason: "restored" })]);
  renderApp("/downloads?view=attention");
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent(
    "It waited in the backup that was restored, so Alpha can have it from before.",
  );
  expect(row).toHaveTextContent("you need the permission to search");
  expect(within(row).queryByRole("button", { name: /Send again/u })).toBeNull();
  expect(within(row).getByRole("button", { name: /Give up/u })).toBeVisible();
});

it("says that somebody else was faster, and shows the state now", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1)]);
  renderApp("/downloads");
  const button = await screen.findByRole("button", {
    name: "Give up Release.1",
  });
  setMockDownloads([mockDownload(1, { phase: "sending" })]);
  await user.click(button);
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(/has changed in the meantime/u);
  expect(alert).toHaveFocus();
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent("Being sent");
});

it("keeps the list when only sending is refused, and the button goes", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([uncertain(1)]);
  renderApp("/downloads?view=attention");
  await user.click(
    await screen.findByRole("button", { name: "Send again Release.1" }),
  );
  server.use(
    http.post(`${LIST}/:id/send-again`, () => indexerRefusal(403, "forbidden")),
  );
  setMockPermissions(["downloads.manage"]); // Somebody took the other one away.
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", {
      name: "Send again",
    }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "You no longer have permission to do this.",
  );
  expect(await rowOf(/^Release\.1/u)).toBeVisible();
  await waitFor(() => {
    expect(screen.queryByRole("button", { name: /^Send again/u })).toBeNull();
  });
  expect(
    screen.getByRole("button", { name: "Give up Release.1" }),
  ).toBeVisible();
});

it("keeps the list while Bloom does not answer, and says from when it is", async () => {
  signIn();
  setMockDownloads([mockDownload(1)]);
  const { queryClient } = renderApp("/downloads");
  await rowOf(/^Release\.1/u);
  server.use(http.get(LIST, () => HttpResponse.error()));
  void queryClient.refetchQueries({ queryKey: ["downloaders"] });
  expect(
    await screen.findByText(/^The downloads could not be refreshed\./u),
  ).toBeVisible();
  expect(screen.getByText(/^This is from/u)).toBeVisible();
  expect(await rowOf(/^Release\.1/u)).toBeVisible();
});

it("says that the module is off, also when it goes off under the page", async () => {
  signIn();
  setMockDownloads([mockDownload(1)]);
  const { queryClient } = renderApp("/downloads");
  await rowOf(/^Release\.1/u);
  server.use(http.get(LIST, () => indexerRefusal(404, "module_disabled")));
  void queryClient.refetchQueries({ queryKey: ["downloaders"] });
  expect(await screen.findByText(/^Downloaders is off\./u)).toBeVisible();
  expect(screen.queryByRole("link", { name: "Open Modules" })).toBeNull();
});

it("closes when the permission is taken away", async () => {
  signIn();
  setMockDownloads([mockDownload(1)]);
  const { queryClient } = renderApp("/downloads");
  await rowOf(/^Release\.1/u);
  setMockPermissions(["requests.create"]);
  void queryClient.refetchQueries({ queryKey: ["downloaders"] });
  await waitFor(() => {
    expect(screen.queryByRole("rowheader")).toBeNull();
  });
});

it("loads more than one page", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads(
    Array.from({ length: 51 }, (_, index) => uncertain(index + 1)),
  );
  renderApp("/downloads?view=attention");
  expect(
    await screen.findByRole("link", { name: "Needs you (50+)" }),
  ).toBeVisible();
  await user.click(
    await screen.findByRole("button", { name: "Load more downloads" }),
  );
  expect(await rowOf(/^Release\.51/u)).toBeVisible();
});

it("waits with Load more only while the list is read after an action", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads(
    Array.from({ length: 52 }, (_, index) => mockDownload(index + 1)),
  );
  const { queryClient } = renderApp("/downloads");
  const more = await screen.findByRole("button", {
    name: "Load more downloads",
  });
  let gate = createGate();
  let reads = 0;
  // Without an answer, the request goes on to the handler of the list.
  server.use(
    http.get(LIST, async () => {
      reads += 1;
      await gate.wait;
    }),
  );
  void queryClient.refetchQueries({ queryKey: ["downloaders"] }); // As a poll.
  await waitFor(() => {
    expect(reads).toBeGreaterThan(0);
  });
  expect(more).toBeEnabled();
  gate.open();
  await waitFor(() => {
    expect(queryClient.isFetching()).toBe(0);
  });

  gate = createGate();
  reads = 0;
  await user.click(screen.getByRole("button", { name: "Give up Release.1" }));
  await waitFor(() => {
    expect(reads).toBeGreaterThan(0);
  });
  // Loading more now would end this read, and the list would keep what was given up.
  expect(more).toBeDisabled();
  gate.open();
  await waitFor(() => {
    expect(more).toBeEnabled();
  });
  expect(
    screen.queryByRole("rowheader", { name: /^Release\.1\b/u }),
  ).toBeNull();
});

it("reads soon while something moves, and less often otherwise", () => {
  const list = (...pages: readonly (readonly Download[])[]) => ({
    pages: pages.map((items) => ({ items: [...items], next_cursor: "" })),
    pageParams: [],
  });
  const running = mockDownload(1, { phase: "following", job: job() });
  expect(nextRead(list([running]))).toBe(5_000);
  expect(nextRead(list([]))).toBe(10_000);
  expect(
    nextRead(
      list([
        uncertain(1),
        { ...running, job: job({ state: "finished" }) },
        { ...running, client: { ...running.client, removed: true } },
      ]),
    ),
  ).toBe(10_000);
  expect(nextRead(list([running], [running]))).toBe(30_000);
});

it("retries what failed, and says what came of it", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, { phase: "failed", reason: "rejected", retry: "possible" }),
    mockDownload(2, {
      phase: "following",
      job: job({ state: "failed", failure: "Duplicate NZB" }),
      retry: "possible",
    }),
  ]);
  renderApp("/downloads?view=attention");
  expect(await rowOf(/^Release\.2/u)).toHaveTextContent("Duplicate NZB");
  for (const name of ["Release.1", "Release.2"]) {
    await user.click(
      await screen.findByRole("button", { name: `Retry ${name}` }),
    );
    expect(
      await screen.findByText(`Bloom sends ${name} again. See Running.`),
    ).toBeVisible();
    await waitFor(() => {
      expect(
        screen.queryByRole("button", { name: `Retry ${name}` }),
      ).toBeNull();
    });
  }
  expect(mockDownloadsActed()).toEqual(["retry Release.1", "retry Release.2"]);
  await user.click(screen.getByRole("link", { name: "Ended" }));
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent("Sent again just now");
  expect(await rowOf(/^Release\.2/u)).toHaveTextContent("Sent again just now");
  await user.click(screen.getByRole("link", { name: "Running" }));
  expect(await rowOf(/^Release\.2/u)).toHaveTextContent("Waiting");
});

it("retries a failed one that was removed before, and keeps Handled for it", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([
    mockDownload(1, {
      phase: "following",
      job: job({ state: "failed" }),
      removed_at: "2027-01-02T12:00:00Z",
      retry: "possible",
    }),
  ]);
  renderApp("/downloads?view=attention");
  const row = await rowOf(/^Release\.1/u);
  expect(row).toHaveTextContent("Removed");
  expect(
    within(row)
      .getAllByRole("button")
      .map(({ textContent }) => textContent),
  ).toEqual(["Retry Release.1", "Handled Release.1", "Block… Release.1"]);
  await user.click(within(row).getByRole("button", { name: /^Retry/u }));
  expect(
    await screen.findByText("Bloom sends Release.1 again. See Running."),
  ).toBeVisible();
});

it.each([
  ["client_removed", "Alpha was removed from Bloom."],
  ["release_gone", "Site does not have this file for Bloom any more."],
  ["still_at_client", "The torrent is still at Alpha"],
  ["of_a_later_version", "Bloom cannot send it again."],
])("says why there is no retry: %s", async (retry, text) => {
  signIn();
  setMockDownloads([mockDownload(1, { phase: "failed", retry })]);
  renderApp("/downloads?view=attention");
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent(text);
  expect(screen.queryByRole("button", { name: /^Retry/u })).toBeNull();
  expect(
    screen.getByRole("button", { name: "Give up Release.1" }),
  ).toBeVisible();
});

it("says who may retry, and what happened when the other click was first", async () => {
  const user = userEvent.setup();
  signIn();
  setMockDownloads([mockDownload(1, { phase: "failed", retry: "possible" })]);
  const { queryClient } = renderApp("/downloads?view=attention");
  const retry = await screen.findByRole("button", { name: "Retry Release.1" });
  server.use(
    http.post(`${LIST}/:id/retry`, () =>
      indexerRefusal(409, "download_in_other_phase"),
    ),
  );
  await user.click(retry);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "This download has changed in the meantime",
  );
  setMockPermissions(["downloads.manage"]);
  void queryClient.invalidateQueries();
  await waitFor(() => {
    expect(screen.queryByRole("button", { name: /^Retry/u })).toBeNull();
  });
  expect(await rowOf(/^Release\.1/u)).toHaveTextContent(
    "To send it again, you need the permission to search for releases.",
  );
});
