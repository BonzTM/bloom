import { z } from "zod/v4";
import {
  PROBE_TIMEOUT_MS,
  type ApiClient,
} from "../../../lib/api/http-client.js";

// Wire contract for `/api/v1/modules`, mirroring `Module` in api/openapi.yaml.
// The server leaves the status out for somebody who may not switch modules.
export const moduleSchema = z
  .object({
    name: z.string().min(1).max(100),
    enabled: z.boolean(),
    // Modules that this one needs and that are off. It does not work while there is one.
    missing: z.array(z.string().max(100)).max(50).optional(),
    status: z.enum(["off", "starting", "on", "stopping"]).optional(),
  })
  .transform(({ status, ...module }) => ({
    ...module,
    status: status ?? (module.enabled ? ("on" as const) : ("off" as const)),
  }));

export const modulesSchema = z.object({ items: z.array(moduleSchema).max(50) });

export type Module = z.output<typeof moduleSchema>;

const PATH = "api/v1/modules";

export class ModulesApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  async list(signal: AbortSignal): Promise<readonly Module[]> {
    const answer = await this.#client.requestJson(PATH, modulesSchema, {
      signal,
    });
    return answer.items;
  }

  // The answer comes when every process of Bloom knows the change.
  switch(name: string, enabled: boolean): Promise<Module> {
    return this.#client.requestJson(
      `${PATH}/${encodeURIComponent(name)}`,
      moduleSchema,
      { method: "PUT", body: { enabled }, timeoutMs: PROBE_TIMEOUT_MS },
    );
  }
}
