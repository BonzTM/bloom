import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  requestQuotaInputSchema,
  requestQuotaSchema,
  type RequestQuota,
  type RequestQuotaInput,
} from "./quota-schemas.js";
import {
  permissionCatalogSchema,
  roleIdSchema,
  roleInputSchema,
  roleSchema,
  rolesCursorSchema,
  rolesPageSchema,
  type PermissionEntry,
  type Role,
  type RoleInput,
  type RolesPage,
} from "./roles-schemas.js";

export class RolesApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  // One page of roles. `cursor` is the previous page's `next_cursor`; omit it
  // for the first page.
  list(cursor: string | undefined, signal: AbortSignal): Promise<RolesPage> {
    return this.#client.requestJson(rolesPath(cursor), rolesPageSchema, {
      signal,
    });
  }

  async permissionCatalog(
    signal: AbortSignal,
  ): Promise<readonly PermissionEntry[]> {
    const catalog = await this.#client.requestJson(
      "api/v1/auth/permissions",
      permissionCatalogSchema,
      { signal },
    );
    return catalog.permissions;
  }

  create(input: RoleInput): Promise<Role> {
    return this.#client.requestJson("api/v1/roles", roleSchema, {
      method: "POST",
      body: roleInputSchema.parse(input),
    });
  }

  update(roleId: string, input: RoleInput): Promise<Role> {
    return this.#client.requestJson(rolePath(roleId), roleSchema, {
      method: "PUT",
      body: roleInputSchema.parse(input),
    });
  }

  remove(roleId: string): Promise<void> {
    return this.#client.requestEmpty(rolePath(roleId), { method: "DELETE" });
  }

  // The request quota of a role or an account; a 404 means none is set.
  quota(
    scope: QuotaScope,
    id: string,
    signal: AbortSignal,
  ): Promise<RequestQuota> {
    return this.#client.requestJson(quotaPath(scope, id), requestQuotaSchema, {
      signal,
    });
  }

  setQuota(
    scope: QuotaScope,
    id: string,
    input: RequestQuotaInput,
  ): Promise<RequestQuota> {
    return this.#client.requestJson(quotaPath(scope, id), requestQuotaSchema, {
      method: "PUT",
      body: requestQuotaInputSchema.parse(input),
    });
  }

  removeQuota(scope: QuotaScope, id: string): Promise<void> {
    return this.#client.requestEmpty(quotaPath(scope, id), {
      method: "DELETE",
    });
  }
}

function rolePath(roleId: string): string {
  return `api/v1/roles/${encodeURIComponent(roleIdSchema.parse(roleId))}`;
}

// Roles and accounts carry the same kind of quota.
export type QuotaScope = "roles" | "accounts";

function quotaPath(scope: QuotaScope, id: string): string {
  return `api/v1/${scope}/${encodeURIComponent(roleIdSchema.parse(id))}/request-quota`;
}

function rolesPath(cursor: string | undefined): string {
  if (cursor === undefined) {
    return "api/v1/roles";
  }
  const query = new URLSearchParams({
    cursor: rolesCursorSchema.parse(cursor),
  });
  return `api/v1/roles?${query.toString()}`;
}
