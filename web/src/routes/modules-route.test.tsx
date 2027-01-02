import { expect, it } from "@jest/globals";
import { focusManager, type QueryClient } from "@tanstack/react-query";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  setMockDownloaders,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import { createQueryClient } from "../app/query-client.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const PATH = "*/api/v1/modules/indexers";

async function openModules(queryClient?: QueryClient) {
  signInMockSession();
  renderApp("/admin/modules", queryClient);
  return within(await screen.findByRole("region", { name: "Indexers" }));
}

function settingsTab(name: string) {
  return within(
    screen.getByRole("navigation", { name: "Settings pages" }),
  ).queryByRole("link", { name });
}

it("turns a module on, says that it takes a while, and adds its page to the menu", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  server.use(
    http.put(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        setMockModule("on");
        return HttpResponse.json({
          name: "indexers",
          enabled: true,
          status: "on",
        });
      }),
    ),
  );
  const card = await openModules();
  expect(card.getByText("Off")).toBeVisible();
  expect(settingsTab("Indexers")).not.toBeInTheDocument();

  await user.click(card.getByRole("button", { name: "Turn on Indexers" }));
  expect(
    await card.findByRole("button", { name: "Turning on… Indexers" }),
  ).toHaveFocus();
  expect(card.getByRole("status")).toHaveTextContent("about 4 seconds");

  gate.open();
  expect(await card.findByText("On")).toBeVisible();
  expect(settingsTab("Indexers")).toBeVisible();
  await user.click(card.getByRole("link", { name: "Set up indexers" }));
  expect(
    await screen.findByRole("heading", { name: "Indexers", level: 1 }),
  ).toBeVisible();
});

it("says that a module is still stopping, until it is off", async () => {
  setMockModule("stopping");
  const card = await openModules();
  expect(card.getByText("Still stopping")).toBeVisible();
  expect(card.getByRole("status")).toHaveTextContent("within 30 seconds");

  setMockModule("off");
  expect(
    await card.findByText("Off", undefined, { timeout: 4_000 }),
  ).toBeVisible();
});

it("shows the state now when somebody else switched the module", async () => {
  const user = userEvent.setup();
  server.use(
    http.put(
      PATH,
      jsonApi(() => {
        setMockModule("on");
        return indexerRefusal(409, "module_switched_again");
      }),
    ),
  );
  const card = await openModules();
  await user.click(card.getByRole("button", { name: "Turn on Indexers" }));
  expect(await card.findByRole("alert")).toHaveTextContent(
    "Somebody else switched it",
  );
  expect(await card.findByText("On")).toBeVisible();
});

it("says which other module stands in the way", async () => {
  const user = userEvent.setup();
  const indexers = await openModules();
  const downloaders = within(
    screen.getByRole("region", { name: "Downloaders" }),
  );
  await user.click(
    downloaders.getByRole("button", { name: "Turn on Downloaders" }),
  );
  expect(await downloaders.findByRole("alert")).toHaveTextContent(
    "It needs Indexers. Turn that on first.",
  );
  await user.click(indexers.getByRole("button", { name: "Turn on Indexers" }));
  expect(await indexers.findByText("On")).toBeVisible();
  await user.click(
    downloaders.getByRole("button", { name: "Turn on Downloaders" }),
  );
  expect(await downloaders.findByText("On")).toBeVisible();
  await user.click(indexers.getByRole("button", { name: "Turn off Indexers" }));
  expect(await indexers.findByRole("alert")).toHaveTextContent(
    "Downloaders needs it. Turn that off first.",
  );
});

it.each([
  [true, "The answer got lost, but Indexers is on."],
  [false, "Bloom did not answer, and Indexers is still off. Try again."],
])(
  "reads the state again when the answer got lost (switched: %s)",
  async (switched, sentence) => {
    const user = userEvent.setup();
    server.use(
      http.put(
        PATH,
        jsonApi(() => {
          if (switched) {
            setMockModule("on");
          }
          return HttpResponse.error();
        }),
      ),
    );
    const card = await openModules();
    await user.click(card.getByRole("button", { name: "Turn on Indexers" }));
    expect(await card.findByText(sentence)).toBeVisible();
    expect(card.queryByText(/Check your connection/)).not.toBeInTheDocument();
    expect(card.getByText(switched ? "On" : "Off")).toBeVisible();
  },
);

it("shows what another tab switched when the person comes back", async () => {
  const card = await openModules(createQueryClient());
  expect(card.getByText("Off")).toBeVisible();
  setMockModule("on");
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
  expect(await card.findByText("On")).toBeVisible();
  expect(settingsTab("Indexers")).toBeVisible();
});

it("names what a module needs that is on but does not work", async () => {
  const user = userEvent.setup();
  setMockDownloaders(["indexers"]);
  const indexers = await openModules();
  const downloaders = within(
    screen.getByRole("region", { name: "Downloaders" }),
  );
  expect(downloaders.getByText("Does not work")).toBeVisible();
  expect(
    downloaders.getByText(/it needs Indexers\. Turn on Indexers/),
  ).toBeVisible();
  expect(downloaders.queryByRole("link")).not.toBeInTheDocument();
  expect(settingsTab("Download clients")).not.toBeInTheDocument();

  await user.click(indexers.getByRole("button", { name: "Turn on Indexers" }));
  expect(await downloaders.findByText("On")).toBeVisible();
  expect(downloaders.queryByText(/does not work/)).not.toBeInTheDocument();
  expect(settingsTab("Download clients")).toBeVisible();
});
