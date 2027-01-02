import { expect, it } from "@jest/globals";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { envelope, jsonApi, signInMockSession } from "../mocks/handlers.js";
import { setMockIndexerSites } from "../mocks/indexer-handlers.js";
import { createGate } from "../test/gate.js";
import { renderApp } from "../test/render-app.js";
import { server } from "../test/server.js";

type SlowForm = Readonly<{
  page: string;
  path: string;
  method: "post" | "put";
  opener: string;
  way?: string;
  choices?: Readonly<Record<string, string>>;
  // What is typed. Enter in the last field sends the form.
  texts: Readonly<Record<string, string>>;
  sending: string;
}>;

const forms: Readonly<Record<string, SlowForm>> = {
  site: {
    page: "/admin/indexers",
    path: "*/api/v1/indexers/sites",
    method: "post",
    opener: "Add site",
    way: "A site with an API",
    choices: { Kind: "Usenet (Newznab)" },
    texts: {
      "API key": "a-key",
      Address: "https://beta.example.com",
      Name: "Beta",
    },
    sending: "Checking the site…",
  },
  "media server": {
    page: "/admin/media-servers",
    path: "*/api/v1/media-servers",
    method: "post",
    opener: "Add media server",
    texts: {
      "API key": "a-key",
      Address: "https://beta.example.com",
      Name: "Beta",
    },
    sending: "Checking the server…",
  },
  "download manager": {
    page: "/admin/download-managers",
    path: "*/api/v1/download-managers",
    method: "post",
    opener: "Add download manager",
    choices: { Kind: "radarr" },
    texts: {
      "API key": "a-key",
      Address: "https://beta.example.com",
      Name: "Beta",
    },
    sending: "Checking the instance…",
  },
  "notification channel": {
    page: "/admin/notifications",
    path: "*/api/v1/notification-channels",
    method: "post",
    opener: "Add channel",
    choices: { Kind: "webhook" },
    texts: {
      "Shared secret": "a-secret",
      "Webhook address": "https://beta.example.com",
      Name: "Beta",
    },
    sending: "Checking the channel…",
  },
  "metadata key": {
    page: "/admin/request-profiles",
    path: "*/api/v1/metadata/providers/omdb/key",
    method: "put",
    opener: "Add the OMDb key",
    texts: { "OMDb API key": "a1b2c3d4" },
    sending: "Saving…",
  },
};

it.each(Object.entries(forms))(
  "takes no change in the form of a %s while it saves, and keeps Cancel and the focus",
  async (_, form) => {
    const user = userEvent.setup();
    const gate = createGate();
    server.use(
      http[form.method](
        form.path,
        jsonApi(async () => {
          await gate.wait;
          return envelope(503, "unavailable", "busy");
        }),
      ),
    );
    setMockIndexerSites([]);
    signInMockSession();
    renderApp(form.page);
    await user.click(await screen.findByRole("button", { name: form.opener }));
    if (form.way !== undefined) {
      await user.click(screen.getByRole("button", { name: form.way }));
    }
    for (const [label, choice] of Object.entries(form.choices ?? {})) {
      await user.selectOptions(screen.getByLabelText(label), choice);
    }
    for (const [label, text] of Object.entries(form.texts)) {
      await user.type(screen.getByLabelText(label), text);
    }
    await user.keyboard("{Enter}");

    const button = await screen.findByRole("button", { name: form.sending });
    for (const [label, text] of Object.entries(form.texts)) {
      await user.type(screen.getByLabelText(label), "later");
      expect(screen.getByLabelText(label)).toHaveValue(text);
    }
    for (const label of [
      ...Object.keys(form.choices ?? {}),
      ...Object.keys(form.texts),
    ]) {
      expect(screen.getByLabelText(label)).toBeDisabled();
    }
    expect(button).toHaveFocus();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeEnabled();

    gate.open();
    expect(await screen.findByRole("alert")).toHaveFocus();
    for (const label of Object.keys(form.texts)) {
      expect(screen.getByLabelText(label)).toBeEnabled();
    }
  },
);
