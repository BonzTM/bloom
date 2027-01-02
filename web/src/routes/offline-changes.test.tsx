import { afterEach, beforeEach, expect, it } from "@jest/globals";
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { Context, ReactNode } from "react";
import { AccountsApiContext } from "../features/accounts/accounts-context.js";
import { useAccountChange } from "../features/accounts/hooks/accounts-queries.js";
import { AuthApiContext } from "../features/auth/auth-context.js";
import { useLogin } from "../features/auth/hooks/auth-queries.js";
import { DownloadClientsApiContext } from "../features/download-clients/download-clients-context.js";
import {
  useReadCategories,
  useSaveDownloadClient,
} from "../features/download-clients/hooks/download-clients-queries.js";
import { useDefinitionChange } from "../features/indexers/hooks/definitions-queries.js";
import {
  useRemoveIndexerSite,
  useRetrySiteUpdate,
  useSaveIndexerSite,
  useSwitchIndexerSite,
  useTestIndexerSite,
} from "../features/indexers/hooks/indexers-queries.js";
import { IndexersApiContext } from "../features/indexers/indexers-context.js";
import { useAcceptInvite } from "../features/invites/hooks/invites-queries.js";
import { InvitesApiContext } from "../features/invites/invites-context.js";
import { useRegisterMediaServer } from "../features/media-servers/hooks/media-servers-queries.js";
import { useSetSignupHelp } from "../features/media-servers/hooks/signup-help-queries.js";
import { MediaServersApiContext } from "../features/media-servers/media-servers-context.js";
import { useContactChange } from "../features/notifications/hooks/contact-queries.js";
import { useSaveChannel } from "../features/notifications/hooks/notifications-queries.js";
import { NotificationsApiContext } from "../features/notifications/notifications-context.js";
import { useRedeemPasswordReset } from "../features/people/hooks/password-reset.js";
import { PeopleApiContext } from "../features/people/people-context.js";
import {
  useRegisterDownloadManager,
  useSetMetadataKey,
} from "../features/requests/hooks/requests-queries.js";
import { RequestsApiContext } from "../features/requests/requests-context.js";
import { mockIndexerSite } from "../mocks/indexer-handlers.js";

beforeEach(() => {
  onlineManager.setOnline(false);
});
afterEach(() => {
  onlineManager.setOnline(true);
});

type AnyContext = Context<never>;

// Renders a hook with an API that writes down each call and never answers.
function renderWithApi<Result>(context: unknown, hook: () => Result) {
  const sent: string[] = [];
  const api = new Proxy(
    {},
    {
      get:
        () =>
        (...values: unknown[]) => {
          sent.push(JSON.stringify(values));
          return new Promise(() => undefined);
        },
    },
  );
  const Provider = context as AnyContext;
  const queryClient = new QueryClient();
  const wrapper = ({ children }: Readonly<{ children: ReactNode }>) => (
    <QueryClientProvider client={queryClient}>
      <Provider value={api as never}>{children}</Provider>
    </QueryClientProvider>
  );
  return { ...renderHook(hook, { wrapper }), sent };
}

// A form that holds what a person entered in a ref must not hold it until the network is
// back. Without a network the request fails at once, and the person sees that.
const forms: readonly (readonly [string, unknown, () => () => void])[] = [
  [
    "account change",
    AccountsApiContext,
    () => {
      const { mutate } = useAccountChange();
      return () => {
        mutate((api) =>
          api.changePassword({
            current_password: "entered",
            new_password: "entered",
            unlink_media_server_ids: [],
          }),
        );
      };
    },
  ],
  [
    "source of the definitions",
    IndexersApiContext,
    () => {
      const { mutate } = useDefinitionChange("account");
      return () => {
        mutate((api) =>
          api.setDefinitionSource({
            address: "https://a.example/entered",
            allowed_hosts: [],
          }),
        );
      };
    },
  ],
  [
    "test of a site with what a person read",
    IndexersApiContext,
    () => {
      const { mutate } = useTestIndexerSite("account");
      return () => {
        mutate({
          site: mockIndexerSite,
          picture: { ticket: "t", answer: "entered" },
        });
      };
    },
  ],
  [
    "removal of a site",
    IndexersApiContext,
    () => {
      const { mutate } = useRemoveIndexerSite("account");
      return () => {
        mutate({ ...mockIndexerSite, id: "entered" });
      };
    },
  ],
  [
    "switch of a site",
    IndexersApiContext,
    () => {
      const { mutate } = useSwitchIndexerSite("account");
      return () => {
        mutate({ ...mockIndexerSite, id: "entered" });
      };
    },
  ],
  [
    "another try of a newer definition",
    IndexersApiContext,
    () => {
      const { mutate } = useRetrySiteUpdate("account");
      return () => {
        mutate({ ...mockIndexerSite, id: "entered" });
      };
    },
  ],
  [
    "contact change",
    NotificationsApiContext,
    () => {
      const { mutate } = useContactChange("a");
      return () => {
        mutate((api) => api.enterEmail("entered"));
      };
    },
  ],
  [
    "sign-in",
    AuthApiContext,
    () => {
      const { login } = useLogin();
      return () => {
        login({ username: "a", password: "entered" });
      };
    },
  ],
  [
    "password reset",
    PeopleApiContext,
    () => {
      const { redeem } = useRedeemPasswordReset("code", () => undefined);
      return () => {
        redeem("entered");
      };
    },
  ],
  [
    "invite",
    InvitesApiContext,
    () => {
      const { accept } = useAcceptInvite();
      return () => {
        accept({
          code: "code",
          request: { username: "a", password: "entered" },
        });
      };
    },
  ],
  [
    "media server",
    MediaServersApiContext,
    () => {
      const { register } = useRegisterMediaServer("a");
      return () => {
        register({
          kind: "jellyfin",
          name: "a",
          base_url: "https://a.example",
          api_key: "entered",
          allow_insecure: false,
        });
      };
    },
  ],
  [
    "signup help",
    MediaServersApiContext,
    () => {
      const { save } = useSetSignupHelp("a", "s");
      return () => {
        save("entered");
      };
    },
  ],
  [
    "download manager",
    RequestsApiContext,
    () => {
      const { register } = useRegisterDownloadManager("a");
      return () => {
        register({
          kind: "radarr",
          name: "a",
          base_url: "https://a.example",
          api_key: "entered",
          allow_insecure: false,
        });
      };
    },
  ],
  [
    "metadata key",
    RequestsApiContext,
    () => {
      const { setKey } = useSetMetadataKey("a", "tmdb");
      return () => {
        setKey({ api_key: "entered" });
      };
    },
  ],
  [
    "notification channel",
    NotificationsApiContext,
    () => {
      const { save } = useSaveChannel("a");
      return () => {
        save({
          id: undefined,
          input: {
            kind: "webhook",
            name: "a",
            enabled: true,
            subscriptions: [],
            subject_template: "",
            body_template: "",
            webhook: {
              url: "https://a.example/entered",
              allow_insecure: false,
              allow_private: false,
            },
          },
        });
      };
    },
  ],
  [
    "indexer site",
    IndexersApiContext,
    () => {
      const { save } = useSaveIndexerSite("a", undefined, () => undefined);
      return () => {
        save({
          protocol: "torznab",
          name: "a",
          address: "https://a.example",
          api_key: "entered",
          allowed_hosts: [],
          searches_per_day: null,
          fetches_per_day: null,
        });
      };
    },
  ],
  [
    "download client",
    DownloadClientsApiContext,
    () => {
      const { save } = useSaveDownloadClient("a", undefined, () => undefined);
      return () => {
        save({
          kind: "sabnzbd",
          name: "a",
          address: "https://a.example",
          username: "a",
          credential: "entered",
          category: "",
          stalled_after_minutes: 60,
        });
      };
    },
  ],
  [
    "question for categories",
    DownloadClientsApiContext,
    () => {
      const { read } = useReadCategories("a", undefined);
      return () => {
        read({
          kind: "sabnzbd",
          name: "a",
          address: "https://a.example",
          username: "a",
          credential: "entered",
          category: "",
          stalled_after_minutes: 60,
        });
      };
    },
  ],
];

it.each(forms)(
  "sends the %s at once without a network",
  async (_, context, hook) => {
    const { result, sent } = renderWithApi(context, hook);
    act(() => {
      result.current();
    });
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toContain("entered");
  },
);

it("loses no change when a second one follows without a network", async () => {
  const { result, sent } = renderWithApi(AccountsApiContext, () =>
    useAccountChange(),
  );
  for (const name of ["first", "second"]) {
    await act(async () => {
      result.current.reset();
      result.current.mutate((api) => api.remove(name));
      await Promise.resolve();
    });
  }
  onlineManager.setOnline(true);
  await waitFor(() => {
    expect(sent).toEqual(['["first"]', '["second"]']);
  });
});
