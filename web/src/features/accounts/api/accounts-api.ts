import { z } from "zod";
import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";
import {
  ACCOUNT_PAGE,
  accountCursorSchema,
  accountIdSchema,
  accountSearchSchema,
  adminAccountSchema,
  adminAccountsResponseSchema,
  apiKeysSchema,
  createAccountInputSchema,
  createdApiKeySchema,
  ownSessionsSchema,
  type AdminAccount,
  type ApiKey,
  type ApiKeyLifetime,
  type ChangePasswordInput,
  type CreateAccountInput,
  type CreatedApiKey,
  type OwnLinkInput,
  type OwnSession,
  type AdminAccountsPage,
} from "./accounts-schemas.js";

const ACCOUNTS_PATH = "api/v1/accounts";

function accountPath(accountId: string): string {
  return `${ACCOUNTS_PATH}/${encodeURIComponent(accountIdSchema.parse(accountId))}`;
}

// Without an account these are the keys of whoever is signed in.
function apiKeysPath(accountId: string | undefined): string {
  return accountId === undefined
    ? "api/v1/me/api-keys"
    : `${accountPath(accountId)}/api-keys`;
}

const discordIDSchema = z.object({ discord_id: z.string().max(20) });

// Administrative reads of accounts: a searchable page and one account. The
// server never returns credential material, and the schemas accept none.
export class AccountsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    search: string,
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<AdminAccountsPage> {
    const query = new URLSearchParams({ limit: String(ACCOUNT_PAGE) });
    const q = accountSearchSchema.parse(search);
    if (q !== "") {
      query.set("q", q);
    }
    if (cursor !== undefined) {
      query.set("cursor", accountCursorSchema.parse(cursor));
    }
    return this.#client.requestJson(
      `${ACCOUNTS_PATH}?${query.toString()}`,
      adminAccountsResponseSchema,
      { signal },
    );
  }

  create(input: CreateAccountInput): Promise<AdminAccount> {
    return this.#client.requestJson(ACCOUNTS_PATH, adminAccountSchema, {
      method: "POST",
      body: createAccountInputSchema.parse(input),
    });
  }

  setDisabled(accountId: string, disabled: boolean): Promise<AdminAccount> {
    return this.#client.requestJson(
      accountPath(accountId),
      adminAccountSchema,
      { method: "PATCH", body: { disabled } },
    );
  }

  remove(accountId: string): Promise<void> {
    return this.#client.requestEmpty(accountPath(accountId), {
      method: "DELETE",
    });
  }

  assignRole(accountId: string, roleId: string): Promise<void> {
    return this.#client.requestEmpty(
      `${accountPath(accountId)}/roles/${encodeURIComponent(roleId)}`,
      { method: "PUT" },
    );
  }

  removeRole(accountId: string, roleId: string): Promise<void> {
    return this.#client.requestEmpty(
      `${accountPath(accountId)}/roles/${encodeURIComponent(roleId)}`,
      { method: "DELETE" },
    );
  }

  async linkMediaUser(
    accountId: string,
    serverId: string,
    mediaUserId: string,
  ): Promise<void> {
    await this.#client.requestJson(
      `${accountPath(accountId)}/media-users/${encodeURIComponent(serverId)}`,
      z.object({ media_user_id: z.string() }),
      { method: "PUT", body: { media_user_id: mediaUserId } },
    );
  }

  unlinkMediaUser(accountId: string, serverId: string): Promise<void> {
    return this.#client.requestEmpty(
      `${accountPath(accountId)}/media-users/${encodeURIComponent(serverId)}`,
      { method: "DELETE" },
    );
  }

  async discordID(accountId: string, signal: AbortSignal): Promise<string> {
    const body = await this.#client.requestJson(
      `${accountPath(accountId)}/discord`,
      discordIDSchema,
      { signal },
    );
    return body.discord_id;
  }

  async setDiscordID(accountId: string, discordID: string): Promise<void> {
    await this.#client.requestJson(
      `${accountPath(accountId)}/discord`,
      discordIDSchema,
      { method: "PUT", body: { discord_id: discordID } },
    );
  }

  removeDiscordID(accountId: string): Promise<void> {
    return this.#client.requestEmpty(`${accountPath(accountId)}/discord`, {
      method: "DELETE",
    });
  }

  // The rest belongs to whoever is signed in.
  own(signal: AbortSignal): Promise<AdminAccount> {
    return this.#client.requestJson("api/v1/me/account", adminAccountSchema, {
      signal,
    });
  }

  changePassword(input: ChangePasswordInput): Promise<void> {
    return this.#client.requestEmpty("api/v1/me/password", {
      method: "PUT",
      body: input,
    });
  }

  linkOwnMediaUser(
    serverId: string,
    input: OwnLinkInput,
  ): Promise<AdminAccount> {
    return this.#client.requestJson(
      `api/v1/me/media-users/${encodeURIComponent(serverId)}`,
      adminAccountSchema,
      { method: "PUT", body: input, timeoutMs: PROBE_TIMEOUT_MS },
    );
  }

  unlinkOwnMediaUser(serverId: string): Promise<void> {
    return this.#client.requestEmpty(
      `api/v1/me/media-users/${encodeURIComponent(serverId)}`,
      { method: "DELETE" },
    );
  }

  async sessions(signal: AbortSignal): Promise<readonly OwnSession[]> {
    const page = await this.#client.requestJson(
      "api/v1/me/sessions",
      ownSessionsSchema,
      { signal },
    );
    return page.items;
  }

  // Without an id every other session ends.
  endSession(sessionId: string | undefined): Promise<void> {
    return this.#client.requestEmpty(
      sessionId === undefined
        ? "api/v1/me/sessions"
        : `api/v1/me/sessions/${encodeURIComponent(sessionId)}`,
      { method: "DELETE" },
    );
  }

  async apiKeys(
    accountId: string | undefined,
    signal: AbortSignal,
  ): Promise<readonly ApiKey[]> {
    const page = await this.#client.requestJson(
      apiKeysPath(accountId),
      apiKeysSchema,
      { signal },
    );
    return page.items;
  }

  createApiKey(name: string, lifetime: ApiKeyLifetime): Promise<CreatedApiKey> {
    return this.#client.requestJson(
      apiKeysPath(undefined),
      createdApiKeySchema,
      { method: "POST", body: { name, lifetime } },
    );
  }

  revokeApiKey(accountId: string | undefined, keyId: string): Promise<void> {
    return this.#client.requestEmpty(
      `${apiKeysPath(accountId)}/${encodeURIComponent(keyId)}`,
      { method: "DELETE" },
    );
  }

  get(accountId: string, signal: AbortSignal): Promise<AdminAccount> {
    return this.#client.requestJson(
      accountPath(accountId),
      adminAccountSchema,
      { signal },
    );
  }
}
