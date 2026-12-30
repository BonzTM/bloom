import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../../../mocks/handlers.js";
import { renderApp } from "../../../test/render-app.js";
import { server } from "../../../test/server.js";

async function openCard(): Promise<HTMLElement> {
  signInMockSession();
  renderApp("/admin/playback");
  const card = await screen.findByRole("article", { name: "alice" });
  // What can be done about a stream is folded away with its details.
  await userEvent.click(within(card).getByText(/^Stream details/));
  return card;
}

it("stops a stream only after saying what will happen", async () => {
  const user = userEvent.setup();
  const stopped: string[] = [];
  server.use(
    http.post("*/api/v1/playback/watches/:id/stop", ({ params }) => {
      stopped.push(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const card = await openCard();
  await user.click(
    within(card).getByRole("button", { name: /^Stop Fringe.*for alice$/ }),
  );
  expect(card).toHaveTextContent(
    "This ends Fringe S01E01 · Pilot on Living room TV right away.",
  );
  expect(stopped).toEqual([]);
  await user.click(within(card).getByRole("button", { name: "Cancel" }));
  await user.click(within(card).getByRole("button", { name: /^Stop Fringe/ }));
  await user.click(
    within(card).getByRole("button", { name: "Stop the stream" }),
  );
  expect(await within(card).findByText(/^Stopping\./)).toHaveRole("status");
  expect(stopped).toEqual(["7b2c3d4e-0000-4000-8000-000000000001"]);
});

it("says so when the stream had already ended", async () => {
  const user = userEvent.setup();
  server.use(
    http.post(
      "*/api/v1/playback/watches/:id/stop",
      jsonApi(() => envelope(409, "session_ended", "ended")),
    ),
  );
  const card = await openCard();
  await user.click(within(card).getByRole("button", { name: /^Stop Fringe/ }));
  await user.click(
    within(card).getByRole("button", { name: "Stop the stream" }),
  );
  expect(
    await within(card).findByText("This stream has already ended."),
  ).toHaveRole("alert");
});

it("sends a trimmed message and refuses an empty one", async () => {
  const user = userEvent.setup();
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/playback/watches/:id/message", async ({ request }) => {
      sent.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const card = await openCard();
  await user.click(within(card).getByRole("button", { name: "Message alice" }));
  await user.click(within(card).getByRole("button", { name: "Send" }));
  expect(within(card).getByRole("alert")).toHaveTextContent(
    "Write a message of at most 500 bytes.",
  );
  await user.type(
    within(card).getByLabelText("Message to alice"),
    " dinner is ready ",
  );
  await user.click(within(card).getByRole("button", { name: "Send" }));
  expect(await within(card).findByText("Message sent.")).toBeVisible();
  expect(sent).toEqual([{ text: "dinner is ready" }]);
});

it("hides the controls from someone who may only read statistics", async () => {
  setMockPermissions(["stats.read.all"]);
  const card = await openCard();
  expect(within(card).queryByRole("button")).not.toBeInTheDocument();
});
