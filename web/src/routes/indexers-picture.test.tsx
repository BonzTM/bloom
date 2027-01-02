import { expect, it } from "@jest/globals";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  mockIndexerSite,
  mockTrackerForm,
  mockTrackerKey,
  setMockIndexerSites,
} from "../mocks/indexer-handlers.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const SITES = "*/api/v1/indexers/sites";

type Sent = Record<string, unknown>;

// The site shows another picture each time. An answer gets what `judge` says.
function showPictures(
  judge: (body: Sent) => Response,
  sendingsLeft = () => 3,
): Sent[] {
  const sent: Sent[] = [];
  const answer = jsonApi(async ({ request }) => {
    const text = await request.text();
    const body: Sent = {
      ...(text === "" ? {} : (JSON.parse(text) as Sent)),
      search: new URL(request.url).search,
    };
    sent.push(body);
    return body.picture === undefined
      ? indexerRefusal(409, "indexer_picture_needed", {
          picture: {
            type: "image/png",
            data: "iVBORw0KGgo=",
            ticket: `ticket-${String(sent.length)}`,
            sendings_left: sendingsLeft(),
          },
        })
      : judge(body);
  });
  server.use(
    http.post(SITES, answer),
    http.put(`${SITES}/:id`, answer),
    http.post(`${SITES}/:id/test`, answer),
  );
  return sent;
}

const tracker = {
  ...mockIndexerSite,
  name: "My tracker",
  protocol: "torznab" as const,
  definition: { id: "tracker", settings: {}, stored_settings: ["apikey"] },
};

const refused = () =>
  indexerRefusal(422, "indexer_check_failed", {
    reason: "login_or_picture_refused",
  });

async function openAddForm() {
  const user = userEvent.setup();
  setMockIndexerSites([]);
  signInMockSession();
  renderApp("/admin/indexers");
  await user.click(await screen.findByRole("button", { name: "Add site" }));
  await user.click(
    await screen.findByRole("button", { name: "Choose from the list" }),
  );
  await user.click(
    await screen.findByRole("button", { name: /^Choose Tracker/ }),
  );
  const form = within(await screen.findByRole("form", { name: "Add Tracker" }));
  await user.type(form.getByLabelText("API key"), mockTrackerKey);
  await user.click(form.getByRole("button", { name: "Check and save" }));
  return { user, form };
}

it("shows the picture of a new site, and sends the same form with the answer", async () => {
  const sent = showPictures(() => Response.json(tracker, { status: 201 }));
  const { user, form } = await openAddForm();
  const answer = await form.findByLabelText("What does the picture show?");
  expect(answer).toHaveFocus();
  expect(
    form.getByRole("img", { name: "What the site wants you to read" }),
  ).toHaveAttribute("src", "data:image/png;base64,iVBORw0KGgo=");
  expect(form.getByText(/Nothing was sent yet/)).toBeVisible();
  // In words, for somebody who cannot see it.
  expect(
    form.getByText(/If you cannot see the picture.*somebody else/),
  ).toBeVisible();
  // Typing does not take the picture away, and the login stays in the form.
  await user.type(answer, "aB3x");
  expect(form.getByRole("img")).toBeVisible();
  expect(form.getByLabelText("API key")).toHaveValue(mockTrackerKey);
  await user.keyboard("{Enter}");
  expect(await screen.findByText("Saved My tracker.")).toBeVisible();
  expect(sent).toHaveLength(2);
  expect(sent[1]).toMatchObject({
    settings: { apikey: mockTrackerKey },
    picture: { ticket: "ticket-1", answer: "aB3x" },
  });
});

it("asks for an answer before it sends one", async () => {
  const sent = showPictures(refused);
  const { user, form } = await openAddForm();
  await form.findByRole("img");
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(form.getByText("Enter what the picture shows.")).toBeVisible();
  expect(form.getByLabelText("What does the picture show?")).toHaveFocus();
  expect(sent).toHaveLength(1);
});

it("offers a new picture after a wrong answer", async () => {
  const sent = showPictures(refused);
  const { user, form } = await openAddForm();
  await user.type(
    await form.findByLabelText("What does the picture show?"),
    "nope{Enter}",
  );
  expect(
    await form.findByText(/refuses the login or your answer to its picture/),
  ).toBeVisible();
  expect(form.queryByRole("img")).toBeNull();
  await user.click(form.getByRole("button", { name: "Show a new picture" }));
  expect(await form.findByLabelText("What does the picture show?")).toHaveValue(
    "",
  );
  expect(sent.map(({ picture }) => picture)).toEqual([
    undefined,
    { ticket: "ticket-1", answer: "nope" },
    undefined,
  ]);
});

it("says so when the browser cannot show the picture, and gets another one", async () => {
  const sent = showPictures(refused);
  const { user, form } = await openAddForm();
  fireEvent.error(await form.findByRole("img"));
  expect(
    await form.findByText("Your browser cannot show this picture."),
  ).toBeVisible();
  expect(form.getByText(/A new one costs none of your answers/)).toBeVisible();
  expect(form.queryByRole("img")).toBeNull();
  await user.click(form.getByRole("button", { name: "Show a new picture" }));
  expect(await form.findByRole("img")).toBeVisible();
  expect(form.queryByText(/Your browser cannot show/)).toBeNull();
  // The button of the form does the same.
  fireEvent.error(form.getByRole("img"));
  await user.click(form.getByRole("button", { name: "Check and save" }));
  expect(await form.findByRole("img")).toBeVisible();
  // No answer went out.
  expect(sent.map(({ picture }) => picture)).toEqual([
    undefined,
    undefined,
    undefined,
  ]);
});

it("asks for a new code of an app beside the picture", async () => {
  server.use(
    http.get(
      "*/api/v1/indexers/definitions/sites/:id",
      jsonApi(() =>
        Response.json({
          ...mockTrackerForm,
          settings: [
            ...mockTrackerForm.settings,
            { name: "2facode", type: "text", label: "2FA code", secret: true },
          ],
        }),
      ),
    ),
  );
  showPictures(refused);
  const { form } = await openAddForm();
  expect(
    await form.findByText(/also enter a new code under 2FA code/),
  ).toBeVisible();
});

it("reads the picture of a saved site in its test, and warns before the last answer", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  signInMockSession();
  let left = 2;
  const sent = showPictures(
    () => {
      left -= 1;
      return left === 1 ? refused() : Response.json(tracker);
    },
    () => left,
  );
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Test My tracker" }),
  );
  const first = await screen.findByLabelText("What does the picture show?");
  expect(
    screen.getByText(/2 answers are left for these 24 hours/),
  ).toBeVisible();
  await user.type(first, "nope{Enter}");
  await user.click(
    await screen.findByRole("button", { name: "Show a new picture" }),
  );
  expect(
    await screen.findByText(
      /This is the last answer for these 24 hours.*Bloom sends nothing to this site until then/,
    ),
  ).toBeVisible();
  await user.type(
    screen.getByLabelText("What does the picture show?"),
    "right{Enter}",
  );
  expect(await screen.findByText("My tracker works.")).toBeVisible();
  expect(sent.map(({ picture }) => picture)).toEqual([
    undefined,
    { ticket: "ticket-1", answer: "nope" },
    undefined,
    { ticket: "ticket-3", answer: "right" },
  ]);
});

it("keeps the wish to send a refused login again while a person reads the picture", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  signInMockSession();
  const sent = showPictures(() => Response.json(tracker));
  server.use(
    http.post(
      `${SITES}/:id/test`,
      jsonApi(() => indexerRefusal(409, "login_was_refused")),
      { once: true },
    ),
  );
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Test My tracker" }),
  );
  await user.click(
    await screen.findByRole("button", { name: "Send this login again" }),
  );
  await user.type(
    await screen.findByLabelText("What does the picture show?"),
    "x7{Enter}",
  );
  await waitFor(() => {
    expect(sent.map(({ search }) => search)).toEqual([
      "?confirm_login=true",
      "?confirm_login=true",
    ]);
  });
});

// The list is read again meanwhile, and the site is not in it any more.
it.each(["while somebody reads", "before the answer arrives"])(
  "says that the site is gone when somebody removed it %s",
  async (when) => {
    const user = userEvent.setup();
    setMockIndexerSites([tracker]);
    signInMockSession();
    showPictures(() => {
      setMockIndexerSites([]);
      return indexerRefusal(404, "not_found");
    });
    const { queryClient } = renderApp("/admin/indexers");
    await user.click(
      await screen.findByRole("button", { name: "Test My tracker" }),
    );
    const answer = await screen.findByLabelText("What does the picture show?");
    if (when === "while somebody reads") {
      setMockIndexerSites([]);
      await act(() => queryClient.invalidateQueries());
    } else {
      await user.type(answer, "x7{Enter}");
    }
    expect(
      await screen.findByText("My tracker: It no longer exists."),
    ).toBeVisible();
    expect(screen.queryByRole("img")).toBeNull();
  },
);

it("says nothing about a site that the person removes themselves", async () => {
  const user = userEvent.setup();
  setMockIndexerSites([tracker]);
  signInMockSession();
  showPictures(refused);
  renderApp("/admin/indexers");
  await user.click(
    await screen.findByRole("button", { name: "Test My tracker" }),
  );
  await screen.findByRole("img");
  await user.click(screen.getByRole("button", { name: "Remove My tracker" }));
  await user.click(
    await screen.findByRole("button", { name: "Confirm removing My tracker" }),
  );
  await waitFor(() => {
    expect(screen.queryByRole("row", { name: /^My tracker/ })).toBeNull();
  });
  expect(screen.queryByText(/It no longer exists/)).toBeNull();
});
