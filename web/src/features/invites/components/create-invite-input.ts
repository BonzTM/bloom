import { z } from "zod/v4";
import { endOfLocalDay } from "../../../lib/day.js";
import { readLibraryAccess } from "../../people/components/library-picker.js";
import {
  readLimits,
  type LimitField,
} from "../../people/components/limits-input.js";
import {
  createInviteRequestSchema,
  inviteLimits,
  utf8Length,
  type CreateInviteRequest,
} from "../api/invites-schemas.js";

export type CreateInviteField =
  | "media_server_id"
  | "label"
  | "expiry"
  | "expiry_day"
  | "max_uses"
  | "account_days"
  | "libraries"
  | LimitField;

export type CreateInviteFieldErrors = Partial<
  Record<CreateInviteField, string>
>;

export type ReadCreateInputResult =
  | Readonly<{ input: CreateInviteRequest; errors?: undefined }>
  | Readonly<{ input?: undefined; errors: CreateInviteFieldErrors }>;

// Expiry is a short list of what an operator usually means, or a day. The
// timestamp is computed here from the injected clock so the form stays
// deterministic.
export const EXPIRY_CHOICES = [
  { value: "never", label: "Never", days: undefined },
  { value: "day", label: "1 day", days: 1 },
  { value: "week", label: "7 days", days: 7 },
  { value: "month", label: "30 days", days: 30 },
  { value: "custom", label: "On a date", days: undefined },
] as const;

export type ExpiryValue = (typeof EXPIRY_CHOICES)[number]["value"];

// In the order the form shows them.
const FIELD_ORDER: readonly CreateInviteField[] = [
  "media_server_id",
  "label",
  "expiry",
  "expiry_day",
  "max_uses",
  "account_days",
  "libraries",
  "max_active_sessions",
  "remote_bitrate",
];

const formSchema = z.object({
  media_server_id: z.uuid("Choose the server this invite is for."),
  label: z
    .string()
    .trim()
    .min(1, "Enter a label so this invite can be told apart later.")
    .refine(
      (value) => utf8Length(value) <= inviteLimits.maxLabelBytes,
      `Use a label of at most ${String(inviteLimits.maxLabelBytes)} bytes.`,
    ),
  expiry: z.enum(
    EXPIRY_CHOICES.map((choice) => choice.value) as [
      ExpiryValue,
      ...ExpiryValue[],
    ],
    "Choose when the invite expires.",
  ),
  max_uses: optionalCount(
    "Enter a whole number of uses, or leave it empty.",
    "Allow at least one use, or leave it empty for no limit.",
    inviteLimits.maxUses,
    `Allow at most ${String(inviteLimits.maxUses)} uses.`,
  ),
  account_days: optionalCount(
    "Enter a whole number of days, or leave it empty.",
    "Allow at least one day, or leave it empty for no end.",
    inviteLimits.maxAccountDays,
    `Allow at most ${String(inviteLimits.maxAccountDays)} days.`,
  ),
});

function optionalCount(
  notANumber: string,
  tooSmall: string,
  max: number,
  tooLarge: string,
) {
  return z
    .string()
    .trim()
    .regex(/^[0-9]*$/u, notANumber)
    .transform((digits) => (digits === "" ? undefined : Number(digits)))
    .pipe(z.number().int().min(1, tooSmall).max(max, tooLarge).optional());
}

// Turns the submitted form into the request the server accepts, or into one
// message per field that needs attention.
export function readCreateInviteInput(
  data: FormData,
  now: Date,
): ReadCreateInputResult {
  const parsed = formSchema.safeParse({
    media_server_id: text(data.get("media_server_id")),
    label: text(data.get("label")),
    expiry: text(data.get("expiry")),
    max_uses: text(data.get("max_uses")),
    account_days: text(data.get("account_days")),
  });
  const limits = readLimits(data);
  const libraries = readInviteLibraries(data);
  const custom =
    data.get("expiry") === "custom"
      ? readExpiryDay(text(data.get("expiry_day")), now)
      : undefined;
  if (
    !parsed.success ||
    limits.errors !== undefined ||
    libraries.error !== undefined ||
    custom?.error !== undefined
  ) {
    const errors: CreateInviteFieldErrors = {
      ...(parsed.success ? {} : fieldErrors(parsed.error)),
      ...limits.errors,
    };
    if (libraries.error !== undefined && errors.media_server_id === undefined) {
      errors.libraries = libraries.error;
    }
    if (custom?.error !== undefined) {
      errors.expiry_day = custom.error;
    }
    return { errors };
  }
  const request: CreateInviteRequest = {
    media_server_id: parsed.data.media_server_id,
    label: parsed.data.label,
    ...limits.limits,
  };
  if (libraries.ids.length > 0) {
    request.library_ids = [...libraries.ids];
  }
  const expiresAt = custom?.expiresAt ?? presetExpiry(parsed.data.expiry, now);
  if (expiresAt !== undefined) {
    request.expires_at = expiresAt;
  }
  if (parsed.data.max_uses !== undefined) {
    request.max_uses = parsed.data.max_uses;
  }
  if (parsed.data.account_days !== undefined) {
    request.account_duration_days = parsed.data.account_days;
  }
  return { input: createInviteRequestSchema.parse(request) };
}

export function firstInvalidField(
  errors: CreateInviteFieldErrors,
): CreateInviteField | undefined {
  return FIELD_ORDER.find((field) => errors[field] !== undefined);
}

type LibrariesResult = Readonly<{ ids: readonly string[]; error?: string }>;

// An empty list means every library to the server, so an empty choice and a
// list that never loaded are both refused rather than sent.
function readInviteLibraries(data: FormData): LibrariesResult {
  if (data.get("library_scope") === null) {
    return { ids: [], error: "Wait until the libraries are loaded." };
  }
  const access = readLibraryAccess(data);
  if (!access.all && access.library_ids.length === 0) {
    return { ids: [], error: "Choose at least one library." };
  }
  return { ids: access.library_ids };
}

type ExpiryDayResult =
  | Readonly<{ expiresAt: string; error?: undefined }>
  | Readonly<{ expiresAt?: undefined; error: string }>;

function readExpiryDay(day: string, now: Date): ExpiryDayResult {
  const end = endOfLocalDay(day);
  if (end === undefined) {
    return { error: "Choose the last day the invite works." };
  }
  return end <= now
    ? { error: "Choose today or a later day." }
    : { expiresAt: end.toISOString() };
}

function presetExpiry(value: ExpiryValue, now: Date): string | undefined {
  const choice = EXPIRY_CHOICES.find((candidate) => candidate.value === value);
  if (choice?.days === undefined) {
    return undefined;
  }
  const expires = new Date(now.getTime() + choice.days * 24 * 60 * 60 * 1000);
  return expires.toISOString();
}

function text(value: FormDataEntryValue | null): string {
  return typeof value === "string" ? value : "";
}

function fieldErrors(error: z.ZodError): CreateInviteFieldErrors {
  const errors: CreateInviteFieldErrors = {};
  for (const issue of error.issues) {
    const field = issue.path[0];
    if (isField(field) && errors[field] === undefined) {
      errors[field] = issue.message;
    }
  }
  return errors;
}

function isField(value: unknown): value is CreateInviteField {
  return (
    typeof value === "string" &&
    FIELD_ORDER.includes(value as CreateInviteField)
  );
}
