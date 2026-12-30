import { expect, it } from "@jest/globals";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  envelope,
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import { openArea } from "../test/navigation.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const CABIN_USERS =
  "*/api/v1/people/servers/3d7f1a2b-0000-4000-8000-000000000001/users";

async function openPeople(path = "/admin/people"): Promise<HTMLElement> {
  signInMockSession();
  renderApp(path);
  return screen.findByRole("table", { name: "People, ordered by name" });
}

function names(table: HTMLElement): (string | null | undefined)[] {
  return within(table)
    .getAllByRole("rowheader")
    .map((cell) => cell.textContent);
}

it("lists everyone on every server from the first Users tab", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  await openArea(user, "Users", "People");
  expect(document.title).toBe("People | Bloom");
  const table = await screen.findByRole("table", {
    name: "People, ordered by name",
  });
  await within(table).findByRole("row", { name: /Kim/ });
  expect(names(table)).toEqual(["Aalice", "KKim", "Rroot", "Ssam"]);

  const sam = within(table).getByRole("row", { name: /sam/ });
  expect(sam).toHaveTextContent("Cabin");
  expect(sam).toHaveTextContent("Enabled");
  expect(sam).toHaveTextContent("1 library");
  expect(sam).toHaveTextContent("None");
  expect(within(table).getByRole("row", { name: /root/ })).toHaveTextContent(
    "Administrator",
  );
  const kim = within(table).getByRole("row", { name: /Kim/ });
  expect(kim).toHaveTextContent("Disabled");
  expect(kim).toHaveTextContent("Never");
  expect(kim).toHaveTextContent("Ended Sep 1, 2026");
  const alice = within(table).getByRole("row", { name: /alice/ });
  const links = within(alice).getAllByRole("link");
  expect(links.map((link) => link.getAttribute("href"))).toEqual([
    "/admin/statistics/users/3d7f1a2b-0000-4000-8000-000000000001/5b1c2d3e-0000-4000-8000-000000000003",
    "/admin/accounts/0b6c3d2e-1111-4a2b-9c3d-000000000002",
    "/admin/people/3d7f1a2b-0000-4000-8000-000000000001/5b1c2d3e-0000-4000-8000-000000000003",
  ]);
});

it("does not link to statistics the viewer may not read", async () => {
  setMockPermissions(["users.manage"]);
  const table = await openPeople();
  expect(
    within(table).queryByRole("link", { name: "sam" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("link", { name: "Everyone's statistics" }),
  ).not.toBeInTheDocument();
});

it("filters by name, linked account, and server", async () => {
  const user = userEvent.setup();
  const table = await openPeople();
  await within(table).findByRole("row", { name: /Kim/ });
  await user.type(screen.getByLabelText("Name"), "SA");
  expect(names(table)).toEqual(["Ssam"]);
  await user.clear(screen.getByLabelText("Name"));
  await user.selectOptions(screen.getByLabelText("Server"), "Living room");
  expect(
    names(
      await screen.findByRole("table", { name: "People, ordered by name" }),
    ),
  ).toEqual(["KKim"]);
  await user.type(screen.getByLabelText("Name"), "zed");
  expect(await screen.findByText('No one matches "zed".')).toBeVisible();
});

it("keeps the other servers when one does not answer", async () => {
  const user = userEvent.setup();
  let down = true;
  server.use(
    http.get(
      CABIN_USERS,
      jsonApi(() =>
        down
          ? envelope(
              502,
              "media_server_failure",
              "Bad Gateway",
              {},
              "unreachable",
            )
          : undefined,
      ),
    ),
  );
  const table = await openPeople();
  expect(names(table)).toEqual(["KKim"]);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Cabin did not answer, so its people are not shown.",
  );
  down = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await within(table).findByRole("row", { name: /sam/ })).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("says how many users a server sent that could not be read", async () => {
  server.use(
    http.get(
      CABIN_USERS,
      jsonApi(() => HttpResponse.json({ items: [], skipped: 2 })),
    ),
  );
  await openPeople();
  expect(
    await screen.findByText(
      "2 users on Cabin could not be read and are not shown.",
    ),
  ).toBeVisible();
});

it("points at registration when no server exists", async () => {
  server.use(
    http.get(
      "*/api/v1/people/servers",
      jsonApi(() => HttpResponse.json({ items: [], next_cursor: "" })),
    ),
  );
  signInMockSession();
  renderApp("/admin/people");
  expect(
    await screen.findByRole("link", { name: "Register one first." }),
  ).toHaveAttribute("href", "/admin/media-servers");
});

it("denies the page without users.manage", async () => {
  setMockPermissions(["users.invite"]);
  signInMockSession();
  renderApp("/admin/people");
  expect(
    await screen.findByRole("heading", { name: "Access denied", level: 1 }),
  ).toBeVisible();
});
