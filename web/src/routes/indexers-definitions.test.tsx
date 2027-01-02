import { expect, it } from "@jest/globals";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { DefinitionState } from "../features/indexers/api/indexer-schemas.js";
import { readAgainAfter } from "../features/indexers/hooks/definitions-queries.js";
import { jsonApi, signInMockSession } from "../mocks/handlers.js";
import {
  indexerRefusal,
  mockDefinitions,
  setMockDefinitions,
  setMockIndexerSites,
  setMockModule,
} from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

const PATH = "*/api/v1/indexers/definitions";

async function openDefinitions(state?: DefinitionState): Promise<HTMLElement> {
  setMockIndexerSites([]);
  if (state !== undefined) {
    setMockDefinitions(state);
  }
  signInMockSession();
  renderApp("/admin/indexers");
  const section = await screen.findByRole("region", { name: "Definitions" });
  await within(section).findByRole("button", { name: "Change source" });
  return section;
}

// The value beside a label in the list of facts.
function fact(section: HTMLElement, label: string): string {
  const term = within(section).getByText(label, { selector: "dt" });
  return term.nextElementSibling?.textContent ?? "";
}

it("shows the definitions in use, and the ones that Bloom cannot use", async () => {
  const section = await openDefinitions();
  expect(
    within(section).getByRole("link", { name: "The public set on GitHub" }),
  ).toHaveAttribute("href", "https://source.example.com/definitions.zip");
  expect(fact(section, "Definitions")).toBe("578");
  expect(fact(section, "Version")).toBe("ed76c8a");
  expect(fact(section, "Date")).toContain("2026");
  expect(fact(section, "License")).toBe("Not declared");
  await userEvent.click(within(section).getByText("1 that Bloom cannot use"));
  expect(within(section).getByText(/the filter x is not known/)).toBeVisible();
  expect(within(section).queryByText(/Only the first/)).toBeNull();
  expect(within(section).queryByRole("alert")).toBeNull();
});

it("says that the first definitions are on their way, and then shows them", async () => {
  const { source } = mockDefinitions;
  const section = await openDefinitions({ source, loading: true });
  expect(within(section).getByRole("status")).toHaveTextContent(
    "Bloom gets the definitions from the public set on GitHub.",
  );
  expect(within(section).queryByText("Version")).toBeNull();
  setMockDefinitions(mockDefinitions);
  await waitFor(
    () => {
      expect(fact(section, "Version")).toBe("ed76c8a");
    },
    {
      timeout: 4_000,
    },
  );
  expect(within(section).getByRole("status")).toBeEmptyDOMElement();
});

it("says why there are none, and tries again at once when asked", async () => {
  const section = await openDefinitions({
    source: mockDefinitions.source,
    loading: true,
    failure: {
      message: "the source cannot be reached",
      retry_at: "2027-01-01T12:30:00Z",
    },
  });
  expect(within(section).getByRole("alert")).toHaveTextContent(
    "the source cannot be reached. Next try:",
  );
  await userEvent.click(
    within(section).getByRole("button", { name: "Try again now" }),
  );
  await waitFor(() => {
    expect(within(section).queryByRole("alert")).toBeNull();
  });
  expect(within(section).getByRole("status")).toHaveTextContent(
    "Bloom gets the definitions",
  );
  expect(
    within(section).queryByRole("button", { name: "Try again now" }),
  ).toBeNull();
});

// This page still shows the failure of the old source. Somebody else has entered a new one.
it("tries the newest source again, and never brings an older one back", async () => {
  const failure = { message: "the source cannot be reached" };
  const section = await openDefinitions({
    source: mockDefinitions.source,
    loading: true,
    failure,
  });
  const newest = {
    address: "https://new.example.org/set.zip",
    allowed_hosts: [],
    is_default: false,
  };
  setMockDefinitions({ source: newest, loading: true, failure });
  await userEvent.click(
    within(section).getByRole("button", { name: "Try again now" }),
  );
  await waitFor(() => {
    expect(within(section).getByRole("status")).toHaveTextContent(
      "Bloom gets the definitions from https://new.example.org/set.zip",
    );
  });
  expect(within(section).queryByRole("alert")).toBeNull();
});

it("names another source, and keeps the definitions until its own are there", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions();
  await user.click(screen.getByRole("button", { name: "Change source" }));
  await user.click(screen.getByLabelText("Another address"));
  const address = screen.getByLabelText("Address");
  await user.type(address, "files.example.org/set.zip");
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  expect(address).toHaveFocus();
  expect(address).toBeInvalid();
  await user.clear(address);
  await user.type(address, "https://files.example.org/set.zip");
  await user.type(
    screen.getByLabelText("Other allowed hosts"),
    "CDN.example.org{enter}",
  );
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  expect(await screen.findByText("Saved the source.")).toHaveFocus();
  expect(within(section).getByText(/keeps the ones below/)).toBeVisible();
  expect(fact(section, "Version")).toBe("ed76c8a");
  // The set in use is still the public one.
  expect(fact(section, "Source")).toBe("The public set on GitHub");
  expect(within(section).getByRole("status")).toHaveTextContent(
    "https://files.example.org/set.zip",
  );

  await user.click(screen.getByRole("button", { name: "Change source" }));
  expect(screen.getByLabelText("Address")).toHaveValue(
    "https://files.example.org/set.zip",
  );
  expect(screen.getByLabelText("Other allowed hosts")).toHaveValue(
    "cdn.example.org",
  );
  await user.click(screen.getByLabelText("The public source"));
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  await waitFor(() => {
    expect(within(section).getByRole("status")).toHaveTextContent(
      "from the public set on GitHub",
    );
  });
});

it("shows the source that is stored, when only the answer to the change is lost", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions();
  server.use(
    http.put(
      `${PATH}/source`,
      jsonApi(() => {
        setMockDefinitions({ ...mockDefinitions, loading: true });
        return HttpResponse.json(
          { code: "internal", message: "no answer" },
          { status: 500 },
        );
      }),
    ),
  );
  await user.click(screen.getByRole("button", { name: "Change source" }));
  await user.click(screen.getByLabelText("The public source"));
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  expect(
    await within(section).findByText(/keeps the ones below/),
  ).toBeVisible();
});

it("explains an address that the server refuses", async () => {
  const user = userEvent.setup();
  server.use(
    http.put(
      `${PATH}/source`,
      jsonApi(() =>
        indexerRefusal(422, "validation_failed", {
          fields: [{ field: "address", code: "invalid", message: "no" }],
        }),
      ),
    ),
  );
  await openDefinitions();
  await user.click(screen.getByRole("button", { name: "Change source" }));
  await user.click(screen.getByLabelText("Another address"));
  await user.type(screen.getByLabelText("Address"), "http://127.0.0.1/set.zip");
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  expect(await screen.findByText(/Nothing was changed/)).toBeVisible();
  expect(screen.getByLabelText("Address")).toHaveAccessibleDescription(
    /cannot lead to the computer that runs Bloom/,
  );
  expect(screen.getByLabelText("Address")).toHaveValue(
    "http://127.0.0.1/set.zip",
  );
  // The refusal belongs to the address before.
  await user.type(screen.getByLabelText("Address"), "x");
  expect(screen.queryByText(/Nothing was changed/)).toBeNull();
  expect(screen.getByLabelText("Address")).toBeValid();
});

it("uploads a file, after one that Bloom cannot use", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions();
  await user.click(screen.getByRole("button", { name: "Upload a file" }));
  await user.click(screen.getByRole("button", { name: "Upload" }));
  expect(screen.getByLabelText("File")).toHaveAccessibleDescription(
    /Choose a .zip file/,
  );
  // Windows names the type of a zip file differently.
  const type = "application/x-zip-compressed";
  await user.upload(
    screen.getByLabelText("File"),
    new File(["holiday photos"], "photos.zip", { type }),
  );
  await user.click(screen.getByRole("button", { name: "Upload" }));
  await waitFor(() => {
    expect(screen.getByLabelText("File")).toHaveAccessibleDescription(
      /the archive has no definition that Bloom can use/,
    );
  });
  expect(fact(section, "Definitions")).toBe("578");

  await user.upload(
    screen.getByLabelText("File"),
    new File(["one definition"], "set.zip", { type }),
  );
  // The refusal belongs to the file before.
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByLabelText("File")).toBeValid();
  await user.click(screen.getByRole("button", { name: "Upload" }));
  expect(await screen.findByText("Uploaded 1 definition.")).toHaveFocus();
  expect(fact(section, "Source")).toBe("An uploaded file");
  expect(fact(section, "License")).toBe("MIT License");
  expect(fact(section, "Date")).toBe("Not known");
});

// An upload over a slow line takes minutes, and another choice would be lost with the form.
it("takes no other file and no other address while it sends one", async () => {
  const user = userEvent.setup();
  const gate = createGate();
  const busy = jsonApi(async () => {
    await gate.wait;
    return indexerRefusal(503, "unavailable");
  });
  server.use(http.put(`${PATH}/set`, busy), http.put(`${PATH}/source`, busy));
  await openDefinitions();
  await user.click(screen.getByRole("button", { name: "Upload a file" }));
  await user.upload(
    screen.getByLabelText("File"),
    new File(["one definition"], "set.zip", { type: "application/zip" }),
  );
  await user.click(screen.getByRole("button", { name: "Upload" }));
  expect(
    await screen.findByRole("button", { name: "Uploading…" }),
  ).toHaveFocus();
  expect(screen.getByLabelText("File")).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Cancel" }));

  await user.click(screen.getByRole("button", { name: "Change source" }));
  await user.click(screen.getByLabelText("Another address"));
  await user.type(
    screen.getByLabelText("Address"),
    "https://files.example.org/set.zip{enter}",
  );
  expect(await screen.findByRole("button", { name: "Saving…" })).toHaveFocus();
  for (const label of ["The public source", "Address", "Other allowed hosts"]) {
    expect(screen.getByLabelText(label)).toBeDisabled();
  }
  gate.open();
  expect(await screen.findByRole("alert")).toHaveFocus();
  expect(screen.getByLabelText("Address")).toBeEnabled();
});

it("turns into the page of a module that is off", async () => {
  const user = userEvent.setup();
  await openDefinitions();
  await user.click(screen.getByRole("button", { name: "Change source" }));
  setMockModule("off");
  await user.click(screen.getByRole("button", { name: "Save and download" }));
  expect(await screen.findByText(/Indexers is off/)).toBeVisible();
});

it("keeps the sites usable when the definitions cannot be read", async () => {
  server.use(
    http.get(
      PATH,
      jsonApi(() => HttpResponse.json({}, { status: 500 })),
    ),
  );
  setMockIndexerSites([]);
  signInMockSession();
  renderApp("/admin/indexers");
  expect(
    await screen.findByText(
      "The definitions could not be loaded.",
      {},
      { timeout: 8_000 },
    ),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Add site" })).toBeVisible();
}, 10_000);

const newest = mockDefinitions.set ?? {
  uploaded: false,
  is_default: true,
  version: "",
  added_at: "",
  definitions: 0,
  unreadable: 0,
  problems: [],
};

const before = {
  id: "0b8f3c1e-5d0a-4f53-9d5e-2f1f6c0a7b11",
  uploaded: false,
  is_default: true,
  address: "https://source.example.com/definitions.zip",
  version: "aaa1111",
  added_at: "2026-12-20T12:00:00Z",
  sites: 3,
};

it("goes back to the set before, after a question", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions({ ...mockDefinitions, before });
  await user.click(
    within(section).getByRole("button", { name: "Use the set before" }),
  );
  const heading = await screen.findByRole("heading", {
    name: "Go back to version aaa1111?",
  });
  expect(heading).toHaveFocus();
  expect(screen.getByText(/skips version ed76c8a/)).toHaveTextContent(
    "3 of your sites use a definition",
  );
  expect(fact(section, "Version")).toBe("ed76c8a");
  await user.click(screen.getByRole("button", { name: "Go back" }));
  expect(
    await screen.findByText("Bloom uses version aaa1111 now."),
  ).toHaveFocus();
  expect(fact(section, "Version")).toBe("aaa1111");
});

it("does not go forward again when somebody else went back first", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions({ ...mockDefinitions, before });
  await user.click(
    within(section).getByRole("button", { name: "Use the set before" }),
  );
  setMockDefinitions({
    ...mockDefinitions,
    before: { ...before, id: "1b8f3c1e-5d0a-4f53-9d5e-2f1f6c0a7b11" },
  });
  await user.click(screen.getByRole("button", { name: "Go back" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Somebody else changed the definitions in the meantime",
  );
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(
    within(section).getByRole("button", { name: "Use the set before" }),
  ).toHaveFocus();
});

it("has no way back without a set before", async () => {
  const section = await openDefinitions();
  expect(
    within(section).queryByRole("button", { name: "Use the set before" }),
  ).toBeNull();
});

it("says that only the look for newer definitions failed", async () => {
  const section = await openDefinitions({
    ...mockDefinitions,
    failure: { message: "the source cannot be reached" },
  });
  expect(within(section).getByRole("alert")).toHaveTextContent(
    "Bloom could not look for newer definitions at the public set on GitHub: the source cannot be reached. It keeps the ones below.",
  );
});

it("tries a failed look again when asked, and shows what came of it without a reload", async () => {
  const user = userEvent.setup();
  const section = await openDefinitions({
    ...mockDefinitions,
    failure: { message: "the source cannot be reached" },
  });
  await user.click(
    within(section).getByRole("button", { name: "Try again now" }),
  );
  await waitFor(() => {
    expect(within(section).getByRole("status")).toHaveTextContent(
      "Bloom looks for newer definitions at the public set on GitHub.",
    );
  });
  setMockDefinitions({
    ...mockDefinitions,
    set: { ...newest, version: "bbb2222" },
  });
  await waitFor(
    () => {
      expect(fact(section, "Version")).toBe("bbb2222");
    },
    { timeout: 4_000 },
  );
  expect(within(section).getByRole("status")).toBeEmptyDOMElement();
});

it.each([
  ["a failure", { failure: { message: "away" } }, 30_000],
  ["a look", { looking: true }, 3_000],
  ["a first load", { loading: true }, 3_000],
  ["a load that failed", { loading: true, failure: { message: "x" } }, 30_000],
  ["nothing", {}, false],
])("asks again during %s", (_, part, want) => {
  expect(readAgainAfter({ ...mockDefinitions, ...part })).toBe(want);
});
