import { expect, it } from "@jest/globals";
import type { QueryClient } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import {
  envelope,
  INVALID_TMDB_KEY,
  jsonApi,
  REJECTED_OMDB_KEY,
  setMockOmdbKeyConfigured,
  setMockPermissions,
  setMockTmdbKeyConfigured,
  signInMockSession,
} from "../mocks/handlers.js";
import { renderApp, type AppRender } from "../test/render-app.js";
import { createGate } from "../test/gate.js";
import { openArea } from "../test/navigation.js";
import { server } from "../test/server.js";

type User = ReturnType<typeof userEvent.setup>;

async function openSettings(): Promise<AppRender & { table: HTMLElement }> {
  signInMockSession();
  const rendered = renderApp("/admin/request-profiles");
  const table = await screen.findByRole("table", {
    name: "Request profiles, ordered by name",
  });
  return { ...rendered, table };
}

// Chooses the Radarr instance, waits for its options, and fills the rest.
async function fillProfile(user: User, name: string): Promise<void> {
  await user.click(screen.getByRole("button", { name: "New profile" }));
  const form = await screen.findByRole("form", { name: "Create a profile" });
  await user.type(within(form).getByLabelText("Name"), name);
  await user.selectOptions(
    within(form).getByLabelText("Download manager"),
    "radarr-main (Radarr)",
  );
  await user.selectOptions(
    await within(form).findByLabelText("Quality profile"),
    "Ultra-HD",
  );
  await user.selectOptions(
    within(form).getByLabelText("Root folder"),
    "/data/movies4k",
  );
  await user.click(within(form).getByLabelText("bloom"));
  await user.click(within(form).getByLabelText("4k"));
}

function cachedText(queryClient: QueryClient): string {
  return JSON.stringify([
    queryClient
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
    queryClient
      .getQueryCache()
      .getAll()
      .map((query) => query.state),
  ]);
}

it("offers request settings from the Settings tabs", async () => {
  const user = userEvent.setup();
  signInMockSession();
  renderApp();
  await openArea(user, "Settings", "Request settings");
  expect(
    await screen.findByRole("heading", { name: "Request settings", level: 1 }),
  ).toBeVisible();
  expect(document.title).toBe("Request settings | Bloom");
});

it("hides request settings without admin.settings", async () => {
  setMockPermissions(["requests.approve"]);
  signInMockSession();
  renderApp("/admin");
  expect(await screen.findByRole("link", { name: "Requests" })).toBeVisible();
  expect(
    screen.queryByRole("link", { name: "Request settings" }),
  ).not.toBeInTheDocument();
});

it("lists profiles with their kinds, manager, folder, and tags", async () => {
  const { table } = await openSettings();
  const movies = within(table).getByRole("row", { name: /^Movies HD / });
  expect(movies).toHaveTextContent("Movie");
  expect(movies).toHaveTextContent("radarr · radarr-main");
  expect(movies).toHaveTextContent("HD-1080p");
  expect(movies).toHaveTextContent("/data/movies");
  expect(movies).toHaveTextContent("bloom");
  expect(
    within(movies).getByRole("button", { name: "Edit Movies HD" }),
  ).toBeVisible();
});

it("stores a TMDB key without keeping it anywhere on the client", async () => {
  const user = userEvent.setup();
  const { queryClient } = await openSettings();
  expect(await screen.findByText("No token stored")).toBeVisible();
  await user.click(
    await screen.findByRole("button", { name: "Add the TMDB token" }),
  );
  const form = screen.getByRole("form", { name: "Store the TMDB token" });
  await user.type(
    within(form).getByLabelText("API Read Access Token"),
    "eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJ0ZXN0In0.c2lnbmF0dXJlLXRlc3QtMTIz",
  );

  await user.click(within(form).getByRole("button", { name: "Store token" }));

  expect(await screen.findByText("Token stored")).toBeVisible();
  expect(screen.getByText("The TMDB token was saved.")).toBeVisible();
  expect(screen.getByText("The TMDB token was saved.")).toHaveFocus();
  expect(screen.queryByLabelText(/API Read Access Token/)).toBeNull();
  expect(cachedText(queryClient)).not.toContain(
    "eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJ0ZXN0In0.c2lnbmF0dXJlLXRlc3QtMTIz",
  );
  expect(document.body.textContent).not.toContain(
    "eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJ0ZXN0In0.c2lnbmF0dXJlLXRlc3QtMTIz",
  );
});

it("refuses a v3 API key before sending anything", async () => {
  const user = userEvent.setup();
  let puts = 0;
  server.use(
    http.put(
      "*/api/v1/metadata/providers/tmdb/key",
      jsonApi(() => {
        puts += 1;
        return envelope(500, "internal", "boom");
      }),
    ),
  );
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the TMDB token" }),
  );
  const form = screen.getByRole("form", { name: "Store the TMDB token" });
  await user.type(
    within(form).getByLabelText("API Read Access Token"),
    "0123456789abcdef0123456789abcdef",
  );

  await user.click(within(form).getByRole("button", { name: "Store token" }));

  expect(within(form).getByLabelText("API Read Access Token")).toBeInvalid();
  expect(
    within(form).getByLabelText("API Read Access Token"),
  ).toHaveAccessibleDescription(/That is a v3 API key/);
  expect(puts).toBe(0);
});

it("explains a token the server refuses and keeps it in the field", async () => {
  const user = userEvent.setup();
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the TMDB token" }),
  );
  const form = screen.getByRole("form", { name: "Store the TMDB token" });
  await user.type(
    within(form).getByLabelText("API Read Access Token"),
    INVALID_TMDB_KEY,
  );

  await user.click(within(form).getByRole("button", { name: "Store token" }));

  const alert = await within(form).findByRole("alert");
  expect(alert).toHaveTextContent("TMDB needs the API Read Access Token");
  expect(alert).toHaveFocus();
  expect(within(form).getByLabelText("API Read Access Token")).toHaveValue(
    INVALID_TMDB_KEY,
  );
});

it("removes a stored key after an in-row confirmation", async () => {
  const user = userEvent.setup();
  setMockTmdbKeyConfigured(true);
  await openSettings();
  expect(await screen.findByText("Token stored")).toBeVisible();
  await user.click(
    screen.getByRole("button", { name: "Change the TMDB token" }),
  );
  await user.click(
    screen.getByRole("button", { name: "Remove the TMDB token" }),
  );
  await user.click(
    screen.getByRole("button", { name: "Confirm removing the TMDB token" }),
  );
  expect(await screen.findByText("No token stored")).toBeVisible();
});

it("stores an OMDb key for outside ratings and forgets it on the client", async () => {
  const user = userEvent.setup();
  const { queryClient } = await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the OMDb key" }),
  );
  const form = screen.getByRole("form", { name: "Store the OMDb key" });
  expect(await screen.findByText("No key stored")).toBeVisible();
  await user.type(within(form).getByLabelText("OMDb API key"), "a1b2c3d4");

  await user.click(within(form).getByRole("button", { name: "Store key" }));

  expect(await screen.findByText("Key stored")).toBeVisible();
  expect(screen.getByText("The OMDb key was saved.")).toBeVisible();
  expect(screen.queryByLabelText(/OMDb API key/)).toBeNull();
  expect(cachedText(queryClient)).not.toContain("a1b2c3d4");
  expect(screen.getByText("No token stored")).toBeVisible();
});

it("leaves another form alone when a slow save ends", async () => {
  const user = userEvent.setup();
  const answer = createGate();
  server.use(
    http.put("*/api/v1/metadata/providers/tmdb/key", async () => {
      await answer.wait;
      return HttpResponse.json({ configured: true });
    }),
  );
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the TMDB token" }),
  );
  await user.type(
    screen.getByLabelText("API Read Access Token"),
    "a-long-enough-token",
  );
  await user.click(screen.getByRole("button", { name: "Store token" }));
  await user.click(screen.getByRole("button", { name: "Add the OMDb key" }));
  const field = screen.getByLabelText("OMDb API key");
  await user.type(field, "a1b2");

  answer.open();

  expect(await screen.findByText("The TMDB token was saved.")).toBeVisible();
  expect(field).toBeInTheDocument();
  expect(field).toHaveFocus();
  expect(field).toHaveValue("a1b2");
});

it("shows a save that is still running when its form is opened again", async () => {
  const user = userEvent.setup();
  const answer = createGate();
  server.use(
    http.put("*/api/v1/metadata/providers/omdb/key", () => answer.wait),
  );
  await openSettings();
  const toggle = await screen.findByRole("button", {
    name: "Add the OMDb key",
  });
  await user.click(toggle);
  await user.type(screen.getByLabelText("OMDb API key"), "a1b2c3d4");
  await user.click(screen.getByRole("button", { name: "Store key" }));
  await user.click(toggle);
  await user.click(toggle);
  expect(screen.getByRole("button", { name: "Saving…" })).toBeDisabled();

  answer.open();

  expect(await screen.findByText("The OMDb key was saved.")).toBeVisible();
  expect(screen.getByText("Key stored")).toBeVisible();
});

it("refuses an OMDb key with the wrong shape before sending it", async () => {
  const user = userEvent.setup();
  let puts = 0;
  server.use(
    http.put(
      "*/api/v1/metadata/providers/omdb/key",
      jsonApi(() => {
        puts += 1;
        return envelope(500, "internal", "boom");
      }),
    ),
  );
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the OMDb key" }),
  );
  const form = screen.getByRole("form", { name: "Store the OMDb key" });
  await user.type(within(form).getByLabelText("OMDb API key"), "not a key!");

  await user.click(within(form).getByRole("button", { name: "Store key" }));

  expect(
    within(form).getByLabelText("OMDb API key"),
  ).toHaveAccessibleDescription(
    "An OMDb API key is 8 to 64 letters and digits.",
  );
  expect(puts).toBe(0);
});

it("says when OMDb does not accept a key", async () => {
  const user = userEvent.setup();
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add the OMDb key" }),
  );
  const form = screen.getByRole("form", { name: "Store the OMDb key" });
  await user.type(
    within(form).getByLabelText("OMDb API key"),
    REJECTED_OMDB_KEY,
  );

  await user.click(within(form).getByRole("button", { name: "Store key" }));

  const alert = await within(form).findByRole("alert");
  expect(alert).toHaveTextContent("OMDb did not accept that key.");
  expect(alert).toHaveFocus();
});

it("removes a stored OMDb key without touching the TMDB token", async () => {
  const user = userEvent.setup();
  setMockTmdbKeyConfigured(true);
  setMockOmdbKeyConfigured(true);
  await openSettings();
  expect(await screen.findByText("Key stored")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Change the OMDb key" }));
  await user.click(screen.getByRole("button", { name: "Remove the OMDb key" }));
  await user.click(
    screen.getByRole("button", { name: "Confirm removing the OMDb key" }),
  );
  expect(await screen.findByText("No key stored")).toBeVisible();
  expect(screen.getByText("Token stored")).toBeVisible();
});

it("creates a profile from a registered instance's options", async () => {
  const user = userEvent.setup();
  const { table } = await openSettings();
  await fillProfile(user, "Movies 4K");

  await user.click(screen.getByRole("button", { name: "Create profile" }));

  expect(await screen.findByText("Saved Movies 4K.")).toBeVisible();
  const row = await within(table).findByRole("row", { name: /^Movies 4K / });
  expect(row).toHaveTextContent("radarr · radarr-main");
  expect(row).toHaveTextContent("Ultra-HD");
  expect(row).toHaveTextContent("/data/movies4k");
  expect(row).toHaveTextContent("bloom, 4k");
  expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
});

it("asks for an instance before showing its options", async () => {
  const user = userEvent.setup();
  await openSettings();
  await user.click(screen.getByRole("button", { name: "New profile" }));
  const form = await screen.findByRole("form", { name: "Create a profile" });
  expect(
    within(form).getByText(
      "Choose an instance to pick its quality profile and root folder.",
    ),
  ).toBeVisible();
  expect(
    within(form).queryByLabelText("Quality profile"),
  ).not.toBeInTheDocument();

  await user.click(
    within(form).getByRole("button", { name: "Create profile" }),
  );

  const name = within(form).getByLabelText("Name");
  expect(name).toBeInvalid();
  expect(name).toHaveFocus();
  expect(within(form).getByLabelText("Download manager")).toBeInvalid();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("preselects the only choice an instance offers", async () => {
  const user = userEvent.setup();
  await openSettings();
  await user.click(screen.getByRole("button", { name: "New profile" }));
  const form = await screen.findByRole("form", { name: "Create a profile" });
  await user.selectOptions(
    within(form).getByLabelText("Download manager"),
    "sonarr-main (Sonarr)",
  );
  expect(await within(form).findByLabelText("Quality profile")).toHaveValue(
    "Any",
  );
  expect(within(form).getByLabelText("Root folder")).toHaveValue("/data/tv");
  expect(within(form).getByText("This instance has no tags.")).toBeVisible();
});

it("points at registration when no instance exists", async () => {
  const user = userEvent.setup();
  server.use(
    http.get(
      "*/api/v1/download-managers",
      jsonApi(() => HttpResponse.json({ items: [], next_cursor: "" })),
    ),
  );
  await openSettings();
  await user.click(screen.getByRole("button", { name: "New profile" }));
  expect(
    await screen.findByRole("link", { name: "Register one first." }),
  ).toHaveAttribute("href", "/admin/download-managers");
});

it("reports a name another profile already uses", async () => {
  const user = userEvent.setup();
  await openSettings();
  await fillProfile(user, "series");

  await user.click(screen.getByRole("button", { name: "Create profile" }));

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Another profile already uses that name");
  expect(alert).toHaveFocus();
  expect(screen.getByLabelText("Name")).toHaveValue("series");
});

it("edits a profile with its instance and options preselected", async () => {
  const user = userEvent.setup();
  const { table } = await openSettings();

  await user.click(
    within(table).getByRole("button", { name: "Edit Movies HD" }),
  );

  expect(
    screen.getByRole("heading", { name: "Edit Movies HD", level: 2 }),
  ).toHaveFocus();
  const form = screen.getByRole("form", { name: "Edit profile Movies HD" });
  expect(within(form).getByLabelText("Name")).toHaveValue("Movies HD");
  expect(within(form).getByLabelText("Download manager")).toHaveValue(
    "7d8e9f0a-0000-4000-8000-000000000001",
  );
  expect(await within(form).findByLabelText("Quality profile")).toHaveValue(
    "HD-1080p",
  );
  expect(within(form).getByLabelText("bloom")).toBeChecked();
  expect(within(form).getByLabelText("4k")).not.toBeChecked();

  await user.selectOptions(
    within(form).getByLabelText("Quality profile"),
    "Ultra-HD",
  );
  await user.click(within(form).getByRole("button", { name: "Save profile" }));

  expect(await screen.findByText("Saved Movies HD.")).toBeVisible();
  expect(
    await within(table).findByRole("row", { name: /^Movies HD .*Ultra-HD/ }),
  ).toBeVisible();
  expect(screen.queryByRole("form")).not.toBeInTheDocument();
});

it("removes a profile after an in-row confirmation", async () => {
  const user = userEvent.setup();
  server.use(
    http.delete(
      "*/api/v1/request-profiles/:id",
      jsonApi(() => new HttpResponse(null, { status: 204 })),
    ),
  );
  const { table } = await openSettings();
  await user.click(
    within(table).getByRole("button", { name: "Remove Series" }),
  );
  await user.click(
    within(table).getByRole("button", { name: "Confirm removing Series" }),
  );
  expect(
    await within(table).findByRole("button", { name: "Remove Movies HD" }),
  ).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("explains why a profile still in use cannot be removed", async () => {
  const user = userEvent.setup();
  const { table } = await openSettings();
  await user.click(
    within(table).getByRole("button", { name: "Remove Movies HD" }),
  );
  await user.click(
    within(table).getByRole("button", { name: "Confirm removing Movies HD" }),
  );
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("requests still reference this one");
  expect(alert).toHaveFocus();
});

it("offers a retry when the profiles cannot be listed", async () => {
  const user = userEvent.setup();
  let failing = true;
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() => (failing ? envelope(500, "internal", "boom") : undefined)),
    ),
  );
  signInMockSession();
  renderApp("/admin/request-profiles");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The profiles could not be loaded.",
  );
  failing = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(
    await screen.findByRole("table", {
      name: "Request profiles, ordered by name",
    }),
  ).toBeVisible();
});

it("puts a missing TMDB token above everything and opens its form", async () => {
  const user = userEvent.setup();
  await openSettings();
  await user.click(
    await screen.findByRole("button", { name: "Add TMDB token" }),
  );
  expect(screen.getByLabelText("API Read Access Token")).toHaveFocus();
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(
    screen.getByRole("button", { name: "Add the TMDB token" }),
  ).toHaveFocus();
});

it("says nothing about the token once it is stored", async () => {
  setMockTmdbKeyConfigured(true);
  await openSettings();
  expect(await screen.findByText("Token stored")).toBeVisible();
  expect(screen.queryByText(/Requests do not work yet/)).toBeNull();
});

it("offers the first profile from the empty list", async () => {
  const user = userEvent.setup();
  server.use(
    http.get(
      "*/api/v1/request-profiles",
      jsonApi(() => HttpResponse.json({ items: [], next_cursor: "" })),
    ),
  );
  signInMockSession();
  renderApp("/admin/request-profiles");
  await screen.findByText(/No request profile exists yet/);
  const buttons = screen.getAllByRole("button", { name: "New profile" });
  expect(buttons).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "New profile" }));
  expect(
    await screen.findByRole("heading", { name: "Create a profile" }),
  ).toBeVisible();
  await user.click(await screen.findByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "New profile" })).toHaveFocus();
});
