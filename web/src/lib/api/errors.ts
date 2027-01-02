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
  // Present only when an upstream probe, or the check of a site or a client, failed.
  reason: z.string().max(100).optional(),
  host: z.string().max(253).optional(),
  // When a site that waits can get its next call.
  until: z.iso.datetime().optional(),
  // What a person has to read first.
  picture: z
    .object({
      type: z.enum(["image/png", "image/jpeg", "image/gif"]),
      data: z.base64(),
      ticket: z.string().min(1),
      sendings_left: z.number().int().min(0),
    })
    .optional(),
  // The other modules that stand in the way of a switch.
  modules: z.array(z.string().max(100)).max(50).optional(),
});

export type ApiErrorKind = "aborted" | "http" | "invalid-response" | "network";

type ApiErrorOptions = Readonly<{
  cause?: unknown;
  status?: number;
  code?: string;
  requestId?: string;
  retryAfterSeconds?: number;
  reason?: ProbeFailureReason;
  siteCheck?: SiteCheckFailure;
  // Why the check of a download client failed. A text, for the same reason.
  clientCheck?: string;
  sitePause?: SitePause;
  picture?: PictureToRead;
  // Why the check of the helper for bot checks failed.
  helperCheck?: string;
  modules?: readonly string[];
  fields?: readonly FieldFailure[];
}>;

// A picture of another site, as text. The ticket goes back with what it shows.
export type PictureToRead = Readonly<
  NonNullable<z.output<typeof envelopeSchema>["picture"]>
>;

// Why the check of an indexer site failed. The reasons grow with the server, so this is
// a text. The host is another one to which the site led.
export type SiteCheckFailure = Readonly<{
  reason: string;
  host: string | undefined;
  // Only for a login that Bloom does not send for now.
  until?: string | undefined;
}>;

// Why a site gets no call for now, and until when.
export type SitePause = Readonly<{
  reason: string;
  until: string | undefined;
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
  readonly siteCheck: SiteCheckFailure | undefined;
  readonly clientCheck: string | undefined;
  readonly sitePause: SitePause | undefined;
  readonly picture: PictureToRead | undefined;
  readonly helperCheck: string | undefined;
  readonly modules: readonly string[];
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
    this.siteCheck = options.siteCheck;
    this.clientCheck = options.clientCheck;
    this.sitePause = options.sitePause;
    this.picture = options.picture;
    this.helperCheck = options.helperCheck;
    this.modules = options.modules ?? [];
    this.fields = options.fields ?? [];
  }
}

export type AccessDenial = "unauthenticated" | "forbidden";

export const CSRF_REJECTED = "csrf_rejected";
const INDEXER_CHECK_FAILED = "indexer_check_failed";
const CLIENT_CHECK_FAILED = "download_client_check_failed";
const HELPER_CHECK_FAILED = "indexer_helper_check_failed";
const INDEXER_SITE_WAITS = "indexer_site_waits";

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
  const { code, reason, host, until, modules, picture } = envelope.data;
  if (picture !== undefined) {
    options.picture = picture;
  }
  if (modules !== undefined) {
    options.modules = modules;
  }
  if (reason !== undefined && code === INDEXER_CHECK_FAILED) {
    options.siteCheck = { reason, host, until };
  }
  if (reason !== undefined && code === CLIENT_CHECK_FAILED) {
    options.clientCheck = reason;
  }
  if (reason !== undefined && code === HELPER_CHECK_FAILED) {
    options.helperCheck = reason;
  }
  if (reason !== undefined && code === INDEXER_SITE_WAITS) {
    options.sitePause = { reason, until };
  }
  const probe = probeFailureReasonSchema.safeParse(reason);
  if (probe.success) {
    options.reason = probe.data;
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
