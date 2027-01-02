import type { output, ZodType } from "zod/v4";
import { ApiError, mapHttpError } from "./errors.js";

const MAX_RESPONSE_BYTES = 1_000_000;
const DEFAULT_TIMEOUT_MS = 10_000;

type RequestOptions = Readonly<{
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  headers?: Readonly<Record<string, string>>;
  signal?: AbortSignal;
  // A request that makes the server talk to another system (a registration
  // probe, a channel test) may take longer than the default.
  timeoutMs?: number;
  // An answer with many long texts may be larger than the default.
  maxResponseBytes?: number;
}>;

// Long enough for a registration probe: the server makes a handful of calls
// to the instance, each bounded on its side, before it answers.
export const PROBE_TIMEOUT_MS = 60_000;

export type DownloadedFile = Readonly<{ name: string; content: Blob }>;

export class ApiClient {
  readonly #baseUrl: URL;
  readonly #timeoutMs: number;

  constructor(baseUrl: URL, timeoutMs = DEFAULT_TIMEOUT_MS) {
    if (baseUrl.protocol !== "http:" && baseUrl.protocol !== "https:") {
      throw new TypeError("API base URL must use HTTP or HTTPS");
    }
    if (!Number.isInteger(timeoutMs) || timeoutMs < 1) {
      throw new TypeError("API timeout must be a positive integer");
    }
    this.#baseUrl = normalizeBaseUrl(baseUrl);
    this.#timeoutMs = timeoutMs;
  }

  // Resolves a path against the API base for links the browser follows itself
  // (full-page redirects), so they honour the same base as fetches.
  url(path: string): URL {
    return new URL(path, this.#baseUrl);
  }

  async requestJson<S extends ZodType>(
    path: string,
    schema: S,
    options: RequestOptions = {},
  ): Promise<output<S>> {
    return (await this.requestAnswer(path, schema, options)).body;
  }

  // As requestJson, for a call whose status says something that its body does not.
  async requestAnswer<S extends ZodType>(
    path: string,
    schema: S,
    options: RequestOptions = {},
  ): Promise<Readonly<{ status: number; body: output<S> }>> {
    const response = await this.#request(path, options);
    assertJsonContentType(response);
    const text = await readBoundedBody(response, options.maxResponseBytes);
    try {
      const body: unknown = JSON.parse(text);
      return { status: response.status, body: schema.parse(body) };
    } catch (error: unknown) {
      throw new ApiError(
        "invalid-response",
        "The server response was invalid",
        {
          cause: error,
        },
      );
    }
  }

  // Gets a file, or what the server says in JSON instead of one.
  async requestFile<S extends ZodType>(
    path: string,
    schema: S,
    options: RequestOptions = {},
  ): Promise<DownloadedFile | output<S>> {
    const response = await this.#request(path, options);
    if (isJson(response)) {
      return schema.parse(JSON.parse(await readBoundedBody(response)));
    }
    try {
      return {
        name: fileName(response.headers.get("content-disposition")),
        content: await response.blob(),
      };
    } catch (error: unknown) {
      throw new ApiError("network", "The file did not arrive", {
        cause: error,
      });
    }
  }

  async requestEmpty(path: string, options: RequestOptions): Promise<void> {
    const response = await this.#request(path, options);
    const text = await readBoundedBody(response);
    if (text.length !== 0) {
      throw new ApiError(
        "invalid-response",
        "Expected an empty server response",
      );
    }
  }

  async #request(path: string, options: RequestOptions): Promise<Response> {
    const timeoutSignal = AbortSignal.timeout(
      options.timeoutMs ?? this.#timeoutMs,
    );
    const signal = combineSignals(options.signal, timeoutSignal);
    try {
      const requestInit: RequestInit = {
        method: options.method ?? "GET",
        headers: buildHeaders(options),
        // The session cookie only ever travels to our own origin (ADR 0002).
        credentials: "same-origin",
        signal,
      };
      if (options.body instanceof FormData) {
        // The browser sets the multipart boundary itself.
        requestInit.body = options.body;
      } else if (options.body instanceof Blob) {
        // A file goes as it is, with its own type.
        requestInit.body = options.body;
      } else if (options.body !== undefined) {
        requestInit.body = JSON.stringify(options.body);
      }
      const response = await fetch(new URL(path, this.#baseUrl), requestInit);
      if (!response.ok) {
        throw await readHttpError(response);
      }
      return response;
    } catch (error: unknown) {
      if (error instanceof ApiError) {
        throw error;
      }
      if (signal.aborted) {
        throw new ApiError("aborted", "The request was cancelled", {
          cause: error,
        });
      }
      throw new ApiError("network", "The server could not be reached", {
        cause: error,
      });
    }
  }
}

function combineSignals(
  callerSignal: AbortSignal | undefined,
  timeoutSignal: AbortSignal,
): AbortSignal {
  return callerSignal === undefined
    ? timeoutSignal
    : AbortSignal.any([callerSignal, timeoutSignal]);
}

function buildHeaders(options: RequestOptions): Headers {
  const headers = new Headers(options.headers);
  headers.set("accept", "application/json");
  if (options.body instanceof Blob) {
    headers.set("content-type", options.body.type);
  } else if (
    options.body !== undefined &&
    !(options.body instanceof FormData)
  ) {
    headers.set("content-type", "application/json");
  }
  return headers;
}

function normalizeBaseUrl(baseUrl: URL): URL {
  const normalized = new URL(baseUrl);
  if (!normalized.pathname.endsWith("/")) {
    normalized.pathname = `${normalized.pathname}/`;
  }
  return normalized;
}

// The form of our own server: a plain name, in quotes when it has more than letters, or
// one in UTF-8 with percent signs. A name in quotes can have a semicolon.
function fileName(disposition: string | null): string {
  const header = disposition ?? "";
  const encoded = /filename\*=utf-8''([^;]+)/iu.exec(header)?.[1];
  const plain = /filename=(?:"([^"]*)"|([^";]+))/iu.exec(header);
  try {
    return encoded === undefined
      ? (plain?.[1] ?? plain?.[2] ?? "")
      : decodeURIComponent(encoded);
  } catch {
    return "";
  }
}

function isJson(response: Response): boolean {
  return (
    response.headers
      .get("content-type")
      ?.toLowerCase()
      .includes("application/json") === true
  );
}

function assertJsonContentType(response: Response): void {
  if (!isJson(response)) {
    throw new ApiError("invalid-response", "The server response was not JSON");
  }
}

async function readBoundedBody(
  response: Response,
  maxBytes = MAX_RESPONSE_BYTES,
): Promise<string> {
  const contentLength = response.headers.get("content-length");
  if (contentLength !== null && Number(contentLength) > maxBytes) {
    throw new ApiError("invalid-response", "The server response was too large");
  }
  const text = await response.text();
  if (new TextEncoder().encode(text).byteLength > maxBytes) {
    throw new ApiError("invalid-response", "The server response was too large");
  }
  return text;
}

async function readHttpError(response: Response): Promise<ApiError> {
  const text = await readBoundedBody(response);
  try {
    const body: unknown = JSON.parse(text);
    return mapHttpError(
      response.status,
      body,
      response.headers.get("retry-after"),
    );
  } catch {
    return mapHttpError(
      response.status,
      undefined,
      response.headers.get("retry-after"),
    );
  }
}
