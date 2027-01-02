import {
  indexerProtocolSchema,
  MAX_DAILY_LIMIT,
  MAX_HOSTS,
  type IndexerSite,
  type IndexerSiteInput,
} from "../api/indexer-schemas.js";

export const SITE_FIELDS = [
  "protocol",
  "name",
  "address",
  "api_key",
  "allowed_hosts",
  "searches_per_day",
  "fetches_per_day",
] as const;

export type SiteField = (typeof SITE_FIELDS)[number];

export type SiteFieldErrors = Readonly<Partial<Record<SiteField, string>>>;

const LIMIT_MESSAGE = `Enter a whole number from 1 to ${MAX_DAILY_LIMIT.toLocaleString("en")}, or nothing for no limit.`;

const KEY_AGAIN =
  "Enter the API key again. The stored one belongs to the address before.";

// Reads what the operator entered, or says what to correct. `stored` is the site that
// is being changed. The server checks everything again.
export function readSiteInput(
  data: FormData,
  stored: IndexerSite | undefined,
):
  | Readonly<{ input: IndexerSiteInput }>
  | Readonly<{ errors: SiteFieldErrors }> {
  const errors: Partial<Record<SiteField, string>> = {};
  const protocol = indexerProtocolSchema.safeParse(text(data, "protocol"));
  const name = text(data, "name");
  const address = text(data, "address");
  const key = text(data, "api_key");
  const allowed = readHosts(data);
  const searches = readLimit(text(data, "searches_per_day"));
  const fetches = readLimit(text(data, "fetches_per_day"));
  const removesKey = data.get("remove_key") === "on";
  if (!protocol.success) {
    errors.protocol = "Choose what the site lists.";
  }
  if (name === "") {
    errors.name = "Enter a name.";
  }
  const origin = originOf(address);
  if (origin === undefined) {
    errors.address = "Enter an address that starts with https:// or http://.";
  } else if (
    stored?.has_api_key === true &&
    key === "" &&
    !removesKey &&
    origin !== originOf(stored.address)
  ) {
    errors.api_key = KEY_AGAIN;
  }
  if (allowed.length > MAX_HOSTS) {
    errors.allowed_hosts = `Enter at most ${String(MAX_HOSTS)} hosts.`;
  }
  if (searches === undefined) {
    errors.searches_per_day = LIMIT_MESSAGE;
  }
  if (fetches === undefined) {
    errors.fetches_per_day = LIMIT_MESSAGE;
  }
  if (
    !protocol.success ||
    searches === undefined ||
    fetches === undefined ||
    Object.keys(errors).length > 0
  ) {
    return { errors };
  }
  return {
    input: {
      protocol: protocol.data,
      name,
      address,
      allowed_hosts: allowed,
      searches_per_day: searches,
      fetches_per_day: fetches,
      ...(removesKey ? { api_key: null } : key === "" ? {} : { api_key: key }),
    },
  };
}

const SERVER_MESSAGES: Readonly<Partial<Record<SiteField, string>>> = {
  allowed_hosts:
    "Enter host names such as files.example.com, one on each line, without https:// and without the API key.",
  address:
    "Enter the address without a user, a question mark, or the API key in it.",
  name: "Enter another name. It cannot have the API key in it.",
  api_key: "Enter the API key again, without spaces.",
};

// What the server says about single fields, in the words of this form.
export function serverFieldErrors(
  fields: readonly Readonly<{ field: string; message: string }>[],
): SiteFieldErrors {
  const errors: Partial<Record<SiteField, string>> = {};
  for (const { field } of fields) {
    const known = SITE_FIELDS.find((candidate) => candidate === field);
    if (known !== undefined) {
      errors[known] = SERVER_MESSAGES[known] ?? "Check this field.";
    }
  }
  return errors;
}

export function firstSiteError(errors: SiteFieldErrors): SiteField | undefined {
  return SITE_FIELDS.find((field) => errors[field] !== undefined);
}

// The host names of the field `allowed_hosts`, each once.
export function readHosts(data: FormData): readonly string[] {
  const hosts = text(data, "allowed_hosts")
    .toLowerCase()
    .split(/[\s,]+/);
  return [...new Set(hosts.filter((host) => host !== ""))];
}

function text(data: FormData, name: string): string {
  const value = data.get(name);
  return typeof value === "string" ? value.trim() : "";
}

// Null is no limit, and undefined is something that is none.
function readLimit(value: string): number | null | undefined {
  if (value === "") {
    return null;
  }
  const limit = Number(value);
  return /^\d+$/.test(value) && limit >= 1 && limit <= MAX_DAILY_LIMIT
    ? limit
    : undefined;
}

export function isWebAddress(address: string): boolean {
  return originOf(address) !== undefined;
}

// The scheme, host, and port, to which a key belongs.
function originOf(address: string): string | undefined {
  if (!/^https?:\/\//i.test(address) || !URL.canParse(address)) {
    return undefined;
  }
  return new URL(address).origin;
}
