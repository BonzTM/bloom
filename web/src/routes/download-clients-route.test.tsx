import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  mockClientCredential,
  mockDownloadClient,
  setMockDownloadClients,
} from "../mocks/download-client-handlers.js";
import {
  jsonApi,
  setMockPermissions,
  signInMockSession,
} from "../mocks/handlers.js";
import {
  indexerRefusal,
  setMockDownloaders,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;

const PAGE = "/admin/download-clients";
const PATH = "*/api/v1/downloaders/clients";

function open(...clients: readonly (typeof mockDownloadClient)[]): AppRender {
  setMockDownloaders();
  setMockDownloadClients(clients);
  signInMockSession();
  return renderApp(PAGE);
}

async function change(user: User, label: string, value: string) {
  const field = screen.getByLabelText(label);
  await user.clear(field);
  await user.type(field, value);
}

async function fillNew(user: User, password: string): Promise<void> {
  await user.click(
    await screen.findByRole("button", { name: "Add download client" }),
  );
  await user.selectOptions(screen.getByLabelText("Kind"), "qBittorrent");
  await user.type(screen.getByLabelText("Name"), "Beta");
  await user.type(screen.getByLabelText("Address"), "http://192.168.1.11:8080");
  await user.type(screen.getByLabelText("User"), "bloom");
  await user.type(screen.getByLabelText("Password or API key"), password);
}

const save = (user: User) =>
  user.click(screen.getByRole("button", { name: "Check and save" }));

it("says that the module is off, and where to turn it on", async () => {
  signInMockSession();
  renderApp(PAGE);
  expect(await screen.findByText(/Downloaders is off/)).toBeVisible();
  expect(screen.getByRole("link", { name: "Open Modules" })).toHaveAttribute(
    "href",
    "/admin/modules",
  );
});

it("refuses the page without admin.settings", async () => {
  setMockPermissions(["requests.approve"]);
  signInMockSession();
  renderApp(PAGE);
  expect(
    await screen.findByRole("heading", { name: "Access denied" }),
  ).toBeVisible();
});

it("adds the first client with one of its categories, after a wrong password", async () => {
  const user = userEvent.setup();
  const { queryClient } = open();
  expect(await screen.findByText(/No download client yet/)).toBeVisible();

  await fillNew(user, "wrong");
  await user.click(screen.getByRole("button", { name: "Show categories" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "refuses this user or password",
  );
  expect(screen.getByLabelText("Name")).toHaveValue("Beta");
  await change(user, "Password or API key", mockClientCredential);
  await user.click(screen.getByRole("button", { name: "Show categories" }));
  expect(await screen.findByText(/has 2 categories/)).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  await user.selectOptions(screen.getByLabelText("Category"), "films");
  await save(user);

  expect(await screen.findByText("Saved Beta.")).toHaveFocus();
  const row = await screen.findByRole("row", { name: /^Beta/ });
  expect(row).toHaveTextContent("qBittorrent");
  expect(row).toHaveTextContent("films");
  expect(row).toHaveTextContent("Not checked");
  // A function or a callback could hold the password without showing it, so nothing of
  // what the form sent stays at all.
  expect(queryClient.getMutationCache().getAll()).toHaveLength(0);
  const cached = JSON.stringify([
    queryClient.getMutationCache().getAll(),
    queryClient
      .getQueryCache()
      .getAll()
      .map((query) => query.state),
  ]);
  expect(cached).toContain("Beta");
  expect(cached).not.toContain(mockClientCredential);
});

it("asks each kind for what it needs", async () => {
  const user = userEvent.setup();
  open();
  await user.click(
    await screen.findByRole("button", { name: "Add download client" }),
  );
  await save(user);
  expect(screen.getByLabelText("Kind")).toHaveFocus();
  expect(screen.getByText("Choose the client.")).toBeVisible();

  const kind = screen.getByLabelText("Kind");
  await user.selectOptions(kind, "SABnzbd");
  expect(screen.getByLabelText("API key")).toBeVisible();
  expect(screen.queryByLabelText("User")).not.toBeInTheDocument();
  await user.selectOptions(kind, "NZBGet");
  expect(screen.getByLabelText("Password")).toBeVisible();
  await user.type(screen.getByLabelText("Name"), "Beta");
  await user.type(screen.getByLabelText("Address"), "http://192.168.1.11:6789");
  await user.type(screen.getByLabelText("Category"), "TV🎬");
  await save(user);
  expect(screen.getByLabelText("Category")).toHaveFocus();
  expect(screen.getByText(/cannot pass on an emoji/)).toBeVisible();
});

it.each([
  ["wrong_key", "refuses this key"],
  ["add_only_key", "can only add jobs"],
  ["old_version", "too old"],
  ["unknown_category", "does not have this category"],
  ["host_refused", "host name or the port"],
  ["banned", "in an hour"],
  ["a_reason_of_a_newer_server", "check of the client failed"],
])("explains the reason %s", async (reason, sentence) => {
  const user = userEvent.setup();
  open();
  server.use(
    http.post(
      PATH,
      jsonApi(() =>
        indexerRefusal(422, "download_client_check_failed", { reason }),
      ),
    ),
  );
  await fillNew(user, mockClientCredential);
  await save(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(sentence);
});

it("changes a client without its password, but asks for it at another address or user", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  await user.click(await screen.findByRole("button", { name: "Edit Alpha" }));
  await change(user, "Address", "http://192.168.1.99:8080");
  await save(user);
  const password = screen.getByLabelText("Password or API key");
  expect(password).toHaveFocus();
  expect(screen.getByText(/Enter it again\. The stored one/)).toBeVisible();
  await change(user, "Address", mockDownloadClient.address);
  await change(user, "User", "somebody");
  await save(user);
  expect(password).toHaveFocus();

  await change(user, "User", mockDownloadClient.username);
  await user.click(screen.getByRole("button", { name: "Show categories" }));
  expect(await screen.findByText(/has 2 categories/)).toBeVisible();
  await user.selectOptions(screen.getByLabelText("Category"), "No category");
  await change(user, "Name", "Alpha 2");
  await save(user);
  const row = await screen.findByRole("row", { name: /^Alpha 2/ });
  expect(row).toHaveTextContent("None");
  expect(row).not.toHaveTextContent("Without a password");

  await user.click(screen.getByRole("button", { name: "Edit Alpha 2" }));
  await user.click(screen.getByLabelText("Remove the stored one"));
  await save(user);
  expect(await screen.findByText("Without a password or key")).toBeVisible();
});

it("changes when a download counts as stalled, within its bounds", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  await user.click(await screen.findByRole("button", { name: "Edit Alpha" }));
  const field = screen.getByLabelText("Stalled after (minutes)");
  expect(field).toHaveValue(60);
  for (const wrong of ["14", "10081", "20.5", ""]) {
    await user.clear(field);
    if (wrong !== "") {
      await user.type(field, wrong);
    }
    await user.click(screen.getByRole("button", { name: "Check and save" }));
    expect(field).toHaveAccessibleDescription(
      /Enter a time from 15 minutes to 7 days, in whole minutes\./u,
    );
    expect(field).toHaveFocus();
  }
  await user.clear(field);
  await user.type(field, "90");
  await user.click(screen.getByRole("button", { name: "Check and save" }));
  await screen.findByText("Saved Alpha.");
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  expect(screen.getByLabelText("Stalled after (minutes)")).toHaveValue(90);
});

it("chooses another category after the client renamed the stored one", async () => {
  const user = userEvent.setup();
  open({ ...mockDownloadClient, category: "renamed" });
  await user.click(await screen.findByRole("button", { name: "Edit Alpha" }));
  await user.click(screen.getByRole("button", { name: "Show categories" }));
  expect(await screen.findByText(/has 2 categories/)).toBeVisible();
  await user.selectOptions(screen.getByLabelText("Category"), "films");
  await save(user);
  expect(await screen.findByRole("row", { name: /^Alpha/ })).toHaveTextContent(
    "films",
  );
});

it("takes no change while it saves, and keeps Cancel and the focus", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  open();
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return indexerRefusal(422, "download_client_check_failed", {
          reason: "timeout",
        });
      }),
    ),
  );
  await fillNew(user, mockClientCredential);
  // Enter sends the form, and the field with the focus is one of those that lock.
  await user.type(screen.getByLabelText("Name"), "{Enter}");
  const sent = await screen.findByRole("button", {
    name: "Checking the client…",
  });
  expect(sent).toHaveFocus();
  expect(screen.getByText(/Bloom signs in to the client/)).toBeVisible();
  for (const label of ["Kind", "Name", "Address", "User", "Category"]) {
    expect(screen.getByLabelText(label)).toBeDisabled();
  }
  await user.type(screen.getByLabelText("Name"), "Gamma");
  expect(screen.getByLabelText("Name")).toHaveValue("Beta");
  expect(screen.getByRole("button", { name: "Cancel" })).toBeEnabled();
  gate.open();
  expect(await screen.findByRole("alert")).toHaveFocus();
  await change(user, "Name", "Gamma");
  expect(screen.getByLabelText("Name")).toHaveValue("Gamma");
});

it.each([
  ["Address", "http://192.168.1.99:8080"],
  ["User", "somebody"],
  ["Password or API key", "another"],
])("forgets the categories after another %s", async (label, value) => {
  const user = userEvent.setup();
  open();
  await fillNew(user, mockClientCredential);
  await user.click(screen.getByRole("button", { name: "Show categories" }));
  expect(await screen.findByText(/has 2 categories/)).toBeVisible();
  await user.selectOptions(screen.getByLabelText("Category"), "films");
  await change(user, label, value);
  expect(screen.queryByText(/has 2 categories/)).not.toBeInTheDocument();
  expect(screen.getByRole("textbox", { name: "Category" })).toHaveValue(
    "films",
  );
});

it("forgets a test when its client is changed or removed", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient, {
    ...mockDownloadClient,
    id: "0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c0003",
    name: "Other",
  });
  const test = async (name: string) => {
    await user.click(
      await screen.findByRole("button", { name: `Test ${name}` }),
    );
    expect(await screen.findByText(new RegExp(`${name} works`))).toBeVisible();
  };
  await test("Alpha");
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  await change(user, "Name", "Alpha 2");
  await save(user);
  expect(
    await screen.findByRole("button", { name: "Test Alpha 2" }),
  ).toBeVisible();
  expect(screen.queryByText(/works, with/)).not.toBeInTheDocument();
  await test("Alpha 2");
  await user.click(screen.getByRole("button", { name: "Remove Other" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm removing Other" }),
  );
  await waitFor(() => {
    expect(screen.queryByRole("row", { name: /^Other/ })).toBeNull();
  });
  expect(screen.getByText(/Alpha 2 works/)).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Remove Alpha 2" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm removing Alpha 2" }),
  );
  await waitFor(() => {
    expect(screen.queryByText(/works, with/)).not.toBeInTheDocument();
  });
});

it("does not overwrite what somebody else changed", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  await user.click(await screen.findByRole("button", { name: "Edit Alpha" }));
  setMockDownloadClients([
    { ...mockDownloadClient, name: "Theirs", revision: 2 },
  ]);
  await save(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Somebody else changed this client",
  );
  expect(await screen.findByRole("row", { name: /^Theirs/ })).toBeVisible();
});

it("says what to do after a refused login, and a good test ends that", async () => {
  const user = userEvent.setup();
  open({ ...mockDownloadClient, login_refused: true });
  expect(await screen.findByText("Login refused")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Test Alpha" }));
  expect(
    await screen.findByText("Alpha works, with version 5.3.2."),
  ).toBeVisible();
  await waitFor(() => {
    expect(screen.queryByText("Login refused")).not.toBeInTheDocument();
  });
});

it("says when a client that works takes no torrents", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(() =>
        HttpResponse.json({
          version: "5.3.2",
          categories: [],
          refuses: "merges_trackers",
        }),
      ),
    ),
  );
  await user.click(await screen.findByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByText(/merges trackers/)).toBeVisible();
});

it("tests a client, and removes it after a question", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  server.use(
    http.post(
      `${PATH}/:id/test`,
      jsonApi(() =>
        indexerRefusal(422, "download_client_check_failed", {
          reason: "timeout",
        }),
      ),
    ),
  );
  await user.click(await screen.findByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Alpha: The client took too long",
  );
  await user.click(screen.getByRole("button", { name: "Remove Alpha" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm removing Alpha" }),
  );
  await waitFor(() => {
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });
  expect(
    within(screen.getByRole("region", { name: "Clients" })).getByText(
      /No download client yet/,
    ),
  ).toBeVisible();
});

it.each(["Show categories", "Check and save"])(
  "keeps no password in the cache while %s runs or after it failed",
  async (action) => {
    const user = userEvent.setup();
    const gate = createGate();
    const { queryClient } = open();
    server.use(
      ...[PATH, `${PATH}/check`].map((path) =>
        http.post(
          path,
          jsonApi(async () => {
            await gate.wait;
            return indexerRefusal(422, "download_client_check_failed", {
              reason: "wrong_login",
            });
          }),
        ),
      ),
    );
    const kept = () =>
      queryClient
        .getMutationCache()
        .getAll()
        .map((mutation) => mutation.state.variables);
    await fillNew(user, mockClientCredential);
    await user.click(screen.getByRole("button", { name: action }));
    expect(kept()).toEqual([undefined]);
    gate.open();
    expect(await screen.findByRole("alert")).toBeVisible();
    expect(kept()).toEqual([undefined]);
  },
);

it("keeps the answer to a form that was closed out of the next one", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  const { queryClient } = open(mockDownloadClient);
  server.use(
    http.post(
      PATH,
      jsonApi(async () => {
        await gate.wait;
        return indexerRefusal(422, "download_client_check_failed", {
          reason: "wrong_login",
        });
      }),
    ),
  );
  await fillNew(user, mockClientCredential);
  await save(user);
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  await user.click(screen.getByRole("button", { name: "Edit Alpha" }));
  const form = within(screen.getByRole("form", { name: "Change Alpha" }));
  expect(form.getByRole("button", { name: "Check and save" })).toBeEnabled();
  gate.open();
  await waitFor(() => {
    expect(queryClient.isMutating()).toBe(0);
  });
  expect(form.queryByRole("alert")).not.toBeInTheDocument();
});

it("takes the page out of the menu when somebody else turned the module off", async () => {
  const user = userEvent.setup();
  open(mockDownloadClient);
  await user.click(await screen.findByRole("button", { name: "Test Alpha" }));
  const menu = within(
    screen.getByRole("navigation", { name: "Settings pages" }),
  );
  expect(menu.getByRole("link", { name: "Download clients" })).toBeVisible();
  setMockDownloaders(["indexers"]);
  setMockModule("off");
  await user.click(await screen.findByRole("button", { name: "Test Alpha" }));
  expect(await screen.findByText(/Downloaders is off/)).toBeVisible();
  await waitFor(() => {
    expect(
      menu.queryByRole("link", { name: "Download clients" }),
    ).not.toBeInTheDocument();
  });
});
