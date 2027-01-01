import { beforeEach, expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { getResponse, http, HttpResponse } from "msw";
import {
  handlers,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import {
  addMockComments,
  REPORT_OTHER,
  REPORT_OWN,
} from "../mocks/report-handlers.js";
import { renderApp } from "../test/render-app.js";
import { metadataSeriesSchema } from "../features/requests/api/metadata-schemas.js";
import { server } from "../test/server.js";

const MEMBER = ["requests.create", "requests.read.own"] as const;
const TITLE = "/requests/movies/27205";
const SERIES = "/requests/series/1396";

beforeEach(() => {
  signInMockSession();
});

it("AC-6 a handler sees everyone's reports in one list, and resolves one", async () => {
  const user = userEvent.setup();
  renderApp("/problem-reports");
  const table = await screen.findByRole("table", { name: "Problem reports" });
  expect(within(table).getAllByRole("row")).toHaveLength(3);
  expect(within(table).getByText("alice")).toBeVisible();
  await user.click(
    within(table).getByRole("link", { name: "Dark, season 1, episode 3" }),
  );
  expect(
    await screen.findByText("The subtitles are from another episode."),
  ).toBeVisible();
  await user.type(screen.getByLabelText("Add a comment"), "Replaced the file");
  await user.click(screen.getByRole("button", { name: "Send comment" }));
  expect(await screen.findByText("Replaced the file")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Resolve" }));
  expect(
    await screen.findByRole("button", { name: "Open again" }),
  ).toBeVisible();
  await user.click(screen.getByRole("link", { name: "All problem reports" }));
  expect(await screen.findByRole("link", { name: "The Matrix" })).toBeVisible();
  expect(screen.queryByRole("link", { name: /^Dark/ })).not.toBeInTheDocument();
  await user.click(
    screen.getByRole("checkbox", { name: "Show resolved reports" }),
  );
  expect(await screen.findByRole("link", { name: /^Dark/ })).toBeVisible();
});

it("AC-7 a member sees their own reports only, and cannot resolve them", async () => {
  setMockPermissions(MEMBER);
  const { unmount } = renderApp("/problem-reports");
  expect(await screen.findByRole("link", { name: "The Matrix" })).toBeVisible();
  expect(screen.queryByText("alice")).not.toBeInTheDocument();
  unmount();
  const own = renderApp(`/problem-reports/${REPORT_OWN}`);
  expect(await screen.findByText("No sound after one hour.")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Resolve" }),
  ).not.toBeInTheDocument();
  own.unmount();
  renderApp(`/problem-reports/${REPORT_OTHER}`);
  expect(
    await screen.findByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
});

it("AC-13 refuses the page without a permission", async () => {
  setMockPermissions(["stats.read.own"]);
  renderApp("/problem-reports");
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
});

async function openForm(title = TITLE) {
  const user = userEvent.setup();
  setMockPermissions(MEMBER);
  renderApp(title);
  await user.click(
    await screen.findByRole("button", { name: "Report a problem" }),
  );
  return {
    user,
    form: screen.getByRole("form", { name: /^Report a problem with/ }),
  };
}

it("AC-6 reports a problem from the page of a title", async () => {
  const { user, form } = await openForm();
  await user.click(within(form).getByRole("button", { name: "Send report" }));
  expect(within(form).getByRole("alert")).toHaveTextContent(
    "Describe the problem.",
  );
  await user.selectOptions(
    within(form).getByLabelText("What is wrong?"),
    "Audio",
  );
  await user.type(
    within(form).getByLabelText("Describe the problem"),
    "It is late",
  );
  await user.click(within(form).getByRole("button", { name: "Send report" }));
  expect(await screen.findByText(/Your report is sent/)).toHaveRole("status");

  // The same problem again: the person is told that it is open.
  await user.click(screen.getByRole("button", { name: "Report a problem" }));
  const again = screen.getByRole("form", { name: /^Report a problem with/ });
  await user.selectOptions(
    within(again).getByLabelText("What is wrong?"),
    "Audio",
  );
  await user.type(
    within(again).getByLabelText("Describe the problem"),
    "Still late",
  );
  await user.click(within(again).getByRole("button", { name: "Send report" }));
  expect(await within(again).findByRole("alert")).toHaveTextContent(
    "already reported and still open",
  );
});

it("keeps a draft when Resolve brings a new comment, and says what happened", async () => {
  const user = userEvent.setup();
  renderApp(`/problem-reports/${REPORT_OTHER}`);
  const draft = await screen.findByLabelText("Add a comment");
  await user.type(draft, "Replaced the file");
  addMockComments(REPORT_OTHER, 1, "Season 2 too");
  const resolve = screen.getByRole("button", { name: "Resolve" });
  await user.click(resolve);
  expect(await screen.findByText("Season 2 too")).toBeVisible();
  expect(screen.getByLabelText("Add a comment")).toHaveValue(
    "Replaced the file",
  );
  expect(await screen.findByText("The report is resolved.")).toHaveRole(
    "status",
  );
  expect(screen.getByRole("button", { name: "Open again" })).toHaveFocus();
});

it("keeps the focus in the form after a comment, and says that it is sent", async () => {
  const user = userEvent.setup();
  renderApp(`/problem-reports/${REPORT_OTHER}`);
  await user.type(await screen.findByLabelText("Add a comment"), "Which file?");
  await user.click(screen.getByRole("button", { name: "Send comment" }));
  expect(await screen.findByText("Your comment is sent.")).toHaveRole("status");
  const field = screen.getByLabelText("Add a comment");
  expect(field).toHaveValue("");
  expect(field).toHaveFocus();
});

it("AC-6 tells the reporter of a full report that it takes no more comments", async () => {
  setMockPermissions(MEMBER);
  addMockComments(REPORT_OWN, 200, "Still");
  const own = renderApp(`/problem-reports/${REPORT_OWN}`);
  expect(
    await screen.findByText(/This report takes no more comments/),
  ).toBeVisible();
  expect(screen.queryByLabelText("Add a comment")).not.toBeInTheDocument();
  own.unmount();

  // A handler can still answer, and sees that older comments are missing.
  signInMockSession();
  setMockPermissions([...MEMBER, "reports.manage"]);
  const user = userEvent.setup();
  renderApp(`/problem-reports/${REPORT_OWN}`);
  await user.type(await screen.findByLabelText("Add a comment"), "Fixed now");
  await user.click(screen.getByRole("button", { name: "Send comment" }));
  expect(await screen.findByText("Fixed now")).toBeVisible();
  expect(screen.getByText("The newest 200 of 201 comments.")).toBeVisible();
});

it("AC-6 never says tomorrow when a report got full meanwhile", async () => {
  const user = userEvent.setup();
  setMockPermissions(MEMBER);
  renderApp(`/problem-reports/${REPORT_OWN}`);
  await user.type(await screen.findByLabelText("Add a comment"), "Hello?");
  addMockComments(REPORT_OWN, 200, "Still");
  await user.click(screen.getByRole("button", { name: "Send comment" }));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("takes no more comments");
  expect(alert).not.toHaveTextContent("tomorrow");
});

it("shows the longest report that the server can send", async () => {
  addMockComments(REPORT_OTHER, 200, "\u{1f50a}".repeat(2000));
  renderApp(`/problem-reports/${REPORT_OTHER}`);
  expect(
    await screen.findByText("The subtitles are from another episode."),
  ).toBeVisible();
});

it("reads the reports again when the person gets to handle them", async () => {
  setMockPermissions(MEMBER);
  const { queryClient } = renderApp("/problem-reports");
  expect(await screen.findByRole("link", { name: "The Matrix" })).toBeVisible();
  expect(screen.queryByText("alice")).not.toBeInTheDocument();
  setMockPermissions([...MEMBER, "reports.manage"]);
  await queryClient.refetchQueries({ queryKey: ["auth"] });
  expect(await screen.findByText("alice")).toBeVisible();
});

it("moves the focus into the form, and back after it is sent or cancelled", async () => {
  const { user, form } = await openForm();
  expect(within(form).getByLabelText("What is wrong?")).toHaveFocus();
  await user.click(within(form).getByRole("button", { name: "Cancel" }));
  const open = screen.getByRole("button", { name: "Report a problem" });
  expect(open).toHaveFocus();
  await user.click(open);
  await user.type(screen.getByLabelText("Describe the problem"), "It is late");
  await user.click(screen.getByRole("button", { name: "Send report" }));
  expect(await screen.findByText(/Your report is sent/)).toHaveRole("status");
  expect(
    screen.getByRole("button", { name: "Report a problem" }),
  ).toHaveFocus();
});

it("marks the field that is wrong, and no other", async () => {
  const { user, form } = await openForm(SERIES);
  await user.selectOptions(
    await within(form).findByLabelText("Season"),
    "Season 1",
  );
  const episode = within(form).getByLabelText("Episode number (optional)");
  const text = within(form).getByLabelText("Describe the problem");
  await user.type(text, "No sound");
  await user.type(episode, "three");
  await user.click(within(form).getByRole("button", { name: "Send report" }));
  expect(episode).toBeInvalid();
  expect(episode).toHaveAccessibleDescription("Enter the episode as a number.");
  expect(episode).toHaveFocus();
  expect(text).toBeValid();

  // The server finds the same field.
  server.use(
    http.post("*/api/v1/problem-reports", () =>
      Response.json(
        {
          code: "validation_failed",
          message: "invalid",
          request_id: "r-1",
          fields: [
            { field: "episode", code: "not_in_library", message: "missing" },
          ],
        },
        { status: 422 },
      ),
    ),
  );
  await user.clear(episode);
  await user.type(episode, "99");
  await user.click(within(form).getByRole("button", { name: "Send report" }));
  await waitFor(() => {
    expect(episode).toHaveAccessibleDescription(
      "The library does not have this episode.",
    );
  });
  expect(text).toBeValid();
});

it("offers the specials that the library has", async () => {
  const { form } = await openForm(SERIES);
  expect(
    await within(form).findByRole("option", { name: "Specials" }),
  ).toBeInTheDocument();
});

it("AC-6 tells a handler why a report cannot be opened again", async () => {
  const user = userEvent.setup();
  renderApp(`/problem-reports/${REPORT_OTHER}`);
  await user.click(await screen.findByRole("button", { name: "Resolve" }));
  server.use(
    http.post("*/api/v1/problem-reports/:id/reopen", () =>
      Response.json(
        {
          code: "problem_already_reported",
          message: "reported",
          request_id: "r-1",
        },
        { status: 409 },
      ),
    ),
  );
  await user.click(await screen.findByRole("button", { name: "Open again" }));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(
    "This problem was reported again, and that report is still open.",
  );
  expect(alert).not.toHaveTextContent("You do not need to report it again");
});

// The library has one special and no episode of a regular season.
function onlySpecials(kept: number): void {
  server.use(
    http.get("*/api/v1/metadata/series/1396", async ({ request }) => {
      const answer = await getResponse(handlers, request);
      const series = metadataSeriesSchema.parse(await answer?.json());
      return HttpResponse.json({
        ...series,
        availability: "none",
        seasons: series.seasons.map((season) => ({
          ...season,
          availability: "missing",
          episodes_available: season.number === 0 ? kept : 0,
        })),
      });
    }),
  );
}

it("AC-6 offers the form when the library has only specials", async () => {
  onlySpecials(1);
  const { user, form } = await openForm(SERIES);
  await user.selectOptions(
    await within(form).findByLabelText("Season"),
    "Specials",
  );
  expect(within(form).queryByRole("option", { name: "Season 1" })).toBeNull();
});

it("offers no form for a series that the library does not have", async () => {
  onlySpecials(0);
  const { queryClient } = renderApp(SERIES);
  expect(
    await screen.findByRole("heading", { name: /The Arrival/, level: 1 }),
  ).toBeVisible();
  await waitFor(() => {
    expect(queryClient.isFetching()).toBe(0);
  });
  expect(
    screen.queryByRole("button", { name: "Report a problem" }),
  ).not.toBeInTheDocument();
});
