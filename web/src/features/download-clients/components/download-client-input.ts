import {
  downloadClientKindSchema,
  type DownloadClient,
  type DownloadClientInput,
} from "../api/download-client-schemas.js";

export const CLIENT_FIELDS = [
  "kind",
  "name",
  "address",
  "username",
  "credential",
  "category",
  "stalled_after_minutes",
] as const;

export type ClientField = (typeof CLIENT_FIELDS)[number];

export type ClientFieldErrors = Readonly<Partial<Record<ClientField, string>>>;

const CREDENTIAL_AGAIN =
  "Enter it again. The stored one belongs to the kind, the address, and the user before.";

const STALLED_RANGE =
  "Enter a time from 15 minutes to 7 days, in whole minutes.";

type Read = Readonly<{
  input: DownloadClientInput;
  errors: ClientFieldErrors;
}>;

// Reads what the operator entered, and says what to correct. `stored` is the client that
// is being changed. The server checks everything again.
export function readClientInput(
  data: FormData,
  stored: DownloadClient | undefined,
  nameNeeded: boolean,
): Read {
  const errors: Partial<Record<ClientField, string>> = {};
  const kind = downloadClientKindSchema.safeParse(text(data, "kind"));
  // A password can begin or end with a space.
  const credential = raw(data, "credential");
  const removes = data.get("remove_credential") === "on";
  const input: DownloadClientInput = {
    kind: kind.data ?? "sabnzbd",
    name: text(data, "name"),
    address: text(data, "address"),
    username: text(data, "username"),
    category: text(data, "category"),
    stalled_after_minutes: Number(text(data, "stalled_after_minutes")),
    ...(removes
      ? { credential: null }
      : credential === ""
        ? {}
        : { credential }),
  };
  if (!kind.success) {
    errors.kind = "Choose the client.";
  }
  if (nameNeeded && input.name === "") {
    errors.name = "Enter a name.";
  }
  const origin = originOf(input.address);
  if (origin === undefined) {
    errors.address = "Enter an address that starts with http:// or https://.";
  }
  if (input.username.includes(":")) {
    errors.username = "A user cannot have a colon.";
  }
  const { stalled_after_minutes: stalled } = input;
  if (!Number.isInteger(stalled) || stalled < 15 || stalled > 10_080) {
    errors.stalled_after_minutes = STALLED_RANGE;
  }
  if (
    input.kind === "nzbget" &&
    /[\u{10000}-\u{10FFFF}]/u.test(input.category)
  ) {
    errors.category =
      "NZBGet cannot pass on an emoji. Give the category another name there.";
  }
  if (
    stored?.has_credential === true &&
    input.credential === undefined &&
    (origin !== originOf(stored.address) ||
      input.kind !== stored.kind ||
      input.username !== stored.username)
  ) {
    errors.credential = CREDENTIAL_AGAIN;
  }
  return { input, errors };
}

const SERVER_MESSAGES: Readonly<Partial<Record<ClientField, string>>> = {
  address:
    "Enter the address without a user, a question mark, or the credential in it.",
  name: "Enter another name. It cannot have the credential in it.",
  username: "Enter another user. It cannot have the credential in it.",
  category: "Enter another category. It cannot have the credential in it.",
  credential: CREDENTIAL_AGAIN,
  stalled_after_minutes: STALLED_RANGE,
};

// What the server says about single fields, in the words of this form.
export function serverFieldErrors(
  fields: readonly Readonly<{ field: string; message: string }>[],
): ClientFieldErrors {
  const errors: Partial<Record<ClientField, string>> = {};
  for (const { field } of fields) {
    const known = CLIENT_FIELDS.find((candidate) => candidate === field);
    if (known !== undefined) {
      errors[known] = SERVER_MESSAGES[known] ?? "Check this field.";
    }
  }
  return errors;
}

export function firstClientError(
  errors: ClientFieldErrors,
): ClientField | undefined {
  return CLIENT_FIELDS.find((field) => errors[field] !== undefined);
}

function raw(data: FormData, name: string): string {
  const value = data.get(name);
  return typeof value === "string" ? value : "";
}

function text(data: FormData, name: string): string {
  return raw(data, name).trim();
}

// The scheme, host, and port, to which a credential belongs.
function originOf(address: string): string | undefined {
  if (!/^https?:\/\//i.test(address) || !URL.canParse(address)) {
    return undefined;
  }
  return new URL(address).origin;
}
