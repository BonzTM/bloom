import { z } from "zod/v4";

// The backend's structured error envelope (internal/httputil.ErrorResponse).
// The body is trusted for display only when the whole envelope parses; any
// other shape, such as a proxy error page, degrades to a generic message so
// server internals never reach the screen.
export const probeFailureReasonSchema = z.enum([
  "unreachable",
  "unauthorized",
  "not_found",
  "malformed",
  "unavailable",
]);

export type ProbeFailureReason = z.output<typeof probeFailureReasonSchema>;

const envelopeSchema = z.object({
  code: z.string().min(1).max(100),
  message: z.string().min(1).max(1000),
  request_id: z.string().max(200).optional(),
  fields: z
    .array(z.object({ field: z.string(), message: z.string() }))
    .optional(),
  // Present only when an upstream probe failed; says which way it failed.
  reason: probeFailureReasonSchema.optional(),
});

export type ApiErrorKind = "aborted" | "http" | "invalid-response" | "network";

type ApiErrorOptions = Readonly<{
  cause?: unknown;
  status?: number;
  code?: string;
  requestId?: string;
  retryAfterSeconds?: number;
  reason?: ProbeFailureReason;
  fields?: readonly FieldFailure[];
}>;

// One field the server refused, with its own sentence about why.
export type FieldFailure = Readonly<{ field: string; message: string }>;

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number | undefined;
  readonly code: string | undefined;
  readonly requestId: string | undefined;
  readonly retryAfterSeconds: number | undefined;
  readonly reason: ProbeFailureReason | undefined;
  readonly fields: readonly FieldFailure[];

  constructor(
    kind: ApiErrorKind,
    message: string,
    options: ApiErrorOptions = {},
  ) {
    super(message, { cause: options.cause });
    this.name = "ApiError";
    this.kind = kind;
    this.status = options.status;
    this.code = options.code;
    this.requestId = options.requestId;
    this.retryAfterSeconds = options.retryAfterSeconds;
    this.reason = options.reason;
    this.fields = options.fields ?? [];
  }
}

export type AccessDenial = "unauthenticated" | "forbidden";

export const CSRF_REJECTED = "csrf_rejected";

// Whether a failed request means the session is gone (401) or the account may
// not do this (403). Both are terminal for the caller: retrying the same
// request cannot succeed until the person signs in again or gains the right.
// A 403 that rejects the request as cross-site says nothing about the
// account, and one that names a permission the change itself needs leaves the
// page usable, so neither is a denial.
export function accessDenial(error: unknown): AccessDenial | undefined {
  if (!(error instanceof ApiError)) {
    return undefined;
  }
  if (error.status === 401) {
    return "unauthenticated";
  }
  if (
    error.status === 403 &&
    error.code !== CSRF_REJECTED &&
    error.code !== "permission_not_held"
  ) {
    return "forbidden";
  }
  return undefined;
}

export function mapHttpError(
  status: number,
  body: unknown,
  retryAfterHeader: string | null = null,
): ApiError {
  const envelope = envelopeSchema.safeParse(body);
  const options: {
    -readonly [K in keyof ApiErrorOptions]: ApiErrorOptions[K];
  } = {
    status,
  };
  const retryAfterSeconds = parseRetryAfter(retryAfterHeader);
  if (retryAfterSeconds !== undefined) {
    options.retryAfterSeconds = retryAfterSeconds;
  }
  if (!envelope.success) {
    return new ApiError(
      "http",
      `Request failed with status ${String(status)}`,
      options,
    );
  }
  options.code = envelope.data.code;
  if (envelope.data.request_id !== undefined) {
    options.requestId = envelope.data.request_id;
  }
  if (envelope.data.fields !== undefined) {
    options.fields = envelope.data.fields;
  }
  if (envelope.data.reason !== undefined) {
    options.reason = envelope.data.reason;
  }
  return new ApiError("http", envelope.data.message, options);
}

// Only the delay-seconds form of Retry-After is honoured; the HTTP-date form
// is rare from our own backend and ignoring it degrades to "try again later".
function parseRetryAfter(header: string | null): number | undefined {
  if (header === null) {
    return undefined;
  }
  const seconds = Number(header.trim());
  if (!Number.isInteger(seconds) || seconds < 0) {
    return undefined;
  }
  return seconds;
}
