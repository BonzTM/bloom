import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  ownContactSchema,
  type OwnContact,
  type ProblemContacts,
} from "./contact-schemas.js";
import type { MediaKind } from "../../requests/api/requests-schemas.js";
import {
  followedCursorSchema,
  followedKindsSchema,
  followedTitlesPageSchema,
  type FollowedTitlesPage,
} from "./followed-schemas.js";
import {
  channelIdSchema,
  channelRequestSchema,
  channelsCursorSchema,
  channelsPageSchema,
  deliveriesCursorSchema,
  deliveriesPageSchema,
  notificationChannelSchema,
  notificationPreferencesSchema,
  testResponseSchema,
  titleProviderIdSchema,
  type ChannelRequest,
  type ChannelsPage,
  type DeliveriesPage,
  type NotificationChannel,
  type NotificationPreferences,
} from "./notification-schemas.js";

const CHANNELS_PATH = "api/v1/notification-channels";
const PREFERENCES_PATH = "api/v1/me/notification-preferences";
const CONTACT_PATH = "api/v1/me/contact";
const TITLES_PATH = "api/v1/titles";
const FOLLOWED_PATH = "api/v1/me/followed-titles";

export class NotificationsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  // ---- the account's own preferences and title subscriptions

  preferences(signal: AbortSignal): Promise<NotificationPreferences> {
    return this.#client.requestJson(
      PREFERENCES_PATH,
      notificationPreferencesSchema,
      { signal },
    );
  }

  // Replaces the whole matrix; the server answers with what it stored.
  replacePreferences(
    input: NotificationPreferences,
  ): Promise<NotificationPreferences> {
    return this.#client.requestJson(
      PREFERENCES_PATH,
      notificationPreferencesSchema,
      { method: "PUT", body: notificationPreferencesSchema.parse(input) },
    );
  }

  // ---- where Bloom can reach the signed-in person

  contact(signal: AbortSignal): Promise<OwnContact> {
    return this.#client.requestJson(CONTACT_PATH, ownContactSchema, { signal });
  }

  // The server waits for the mail server, as a test message does.
  enterEmail(email: string): Promise<OwnContact> {
    return this.#client.requestJson(`${CONTACT_PATH}/email`, ownContactSchema, {
      method: "PUT",
      body: { email },
      timeoutMs: PROBE_TIMEOUT_MS,
    });
  }

  confirmEmail(code: string): Promise<OwnContact> {
    return this.#client.requestJson(
      `${CONTACT_PATH}/email/confirm`,
      ownContactSchema,
      { method: "POST", body: { code } },
    );
  }

  removeEmail(): Promise<void> {
    return this.#client.requestEmpty(`${CONTACT_PATH}/email`, {
      method: "DELETE",
    });
  }

  removeDiscordID(): Promise<void> {
    return this.#client.requestEmpty(`${CONTACT_PATH}/discord`, {
      method: "DELETE",
    });
  }

  setProblemContacts(choice: ProblemContacts): Promise<OwnContact> {
    return this.#client.requestJson(
      `${CONTACT_PATH}/problem-reports`,
      ownContactSchema,
      { method: "PUT", body: choice },
    );
  }

  // A movie and a series can share a number, so a follow names its kind.
  subscribe(providerId: string, kind: MediaKind): Promise<void> {
    return this.#client.requestEmpty(subscriptionPath(providerId, kind), {
      method: "POST",
    });
  }

  // Without a kind, this removes whatever the number means.
  unsubscribe(providerId: string, kind: MediaKind | undefined): Promise<void> {
    return this.#client.requestEmpty(subscriptionPath(providerId, kind), {
      method: "DELETE",
    });
  }

  followed(
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<FollowedTitlesPage> {
    return this.#client.requestJson(
      paged(FOLLOWED_PATH, cursor, followedCursorSchema),
      followedTitlesPageSchema,
      { signal },
    );
  }

  // Says which titles a followed number means.
  chooseKinds(providerId: string, kinds: readonly MediaKind[]): Promise<void> {
    return this.#client.requestEmpty(
      `${FOLLOWED_PATH}/tmdb/${titleSegment(providerId)}`,
      { method: "PUT", body: { kinds: followedKindsSchema.parse(kinds) } },
    );
  }

  list(cursor: string | undefined, signal: AbortSignal): Promise<ChannelsPage> {
    return this.#client.requestJson(
      paged(CHANNELS_PATH, cursor, channelsCursorSchema),
      channelsPageSchema,
      { signal },
    );
  }

  // Registers a channel after the server has probed it; secrets travel once
  // in this body and are never returned.
  create(input: ChannelRequest): Promise<NotificationChannel> {
    return this.#client.requestJson(CHANNELS_PATH, notificationChannelSchema, {
      method: "POST",
      body: channelRequestSchema.parse(input),
    });
  }

  // Replaces a channel; an omitted secret keeps the stored one.
  update(id: string, input: ChannelRequest): Promise<NotificationChannel> {
    return this.#client.requestJson(
      `${CHANNELS_PATH}/${segment(id)}`,
      notificationChannelSchema,
      { method: "PUT", body: channelRequestSchema.parse(input) },
    );
  }

  remove(id: string): Promise<void> {
    return this.#client.requestEmpty(`${CHANNELS_PATH}/${segment(id)}`, {
      method: "DELETE",
    });
  }

  test(id: string): Promise<void> {
    return this.#client
      .requestJson(`${CHANNELS_PATH}/${segment(id)}/test`, testResponseSchema, {
        method: "POST",
        timeoutMs: PROBE_TIMEOUT_MS,
      })
      .then(() => undefined);
  }

  deliveries(
    id: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<DeliveriesPage> {
    return this.#client.requestJson(
      paged(
        `${CHANNELS_PATH}/${segment(id)}/deliveries`,
        cursor,
        deliveriesCursorSchema,
      ),
      deliveriesPageSchema,
      { signal },
    );
  }
}

function paged(
  base: string,
  cursor: string | undefined,
  cursorSchema: { parse: (value: string) => string },
): string {
  if (cursor === undefined) {
    return base;
  }
  const query = new URLSearchParams({ cursor: cursorSchema.parse(cursor) });
  return `${base}?${query.toString()}`;
}

function segment(id: string): string {
  return encodeURIComponent(channelIdSchema.parse(id));
}

function titleSegment(providerId: string): string {
  return encodeURIComponent(titleProviderIdSchema.parse(providerId));
}

function subscriptionPath(
  providerId: string,
  kind: MediaKind | undefined,
): string {
  const path = `${TITLES_PATH}/tmdb/${titleSegment(providerId)}/subscription`;
  return kind === undefined
    ? path
    : `${path}?${new URLSearchParams({ kind }).toString()}`;
}
