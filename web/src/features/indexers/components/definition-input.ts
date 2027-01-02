import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import {
  MAX_DEFINITION_FILE_BYTES,
  MAX_HOSTS,
  type DefinitionSourceInput,
} from "../api/indexer-schemas.js";
import { isWebAddress, readHosts } from "./site-input.js";

export type SourceErrors = Readonly<{
  address?: string;
  allowed_hosts?: string;
}>;

const ADDRESS_MESSAGE =
  "Enter the address of a .zip file that starts with https:// or http://, without a password or a question mark in it. It cannot lead to the computer that runs Bloom.";
const HOSTS_MESSAGE = `Enter at most ${String(MAX_HOSTS)} host names such as files.example.com, one on each line, without https://.`;

export function readSourceInput(
  data: FormData,
):
  | Readonly<{ input: DefinitionSourceInput }>
  | Readonly<{ errors: SourceErrors }> {
  if (data.get("kind") === "public") {
    return { input: { address: null, allowed_hosts: [] } };
  }
  const entered = data.get("address");
  const address = typeof entered === "string" ? entered.trim() : "";
  const hosts = readHosts(data);
  const errors: SourceErrors = {
    ...(isWebAddress(address) ? {} : { address: ADDRESS_MESSAGE }),
    ...(hosts.length > MAX_HOSTS ? { allowed_hosts: HOSTS_MESSAGE } : {}),
  };
  return Object.keys(errors).length > 0
    ? { errors }
    : { input: { address, allowed_hosts: hosts } };
}

export function serverSourceErrors(error: unknown): SourceErrors {
  const refused = (name: string) =>
    error instanceof ApiError &&
    error.fields.some(({ field }) => field === name);
  return {
    ...(refused("address") ? { address: ADDRESS_MESSAGE } : {}),
    ...(refused("allowed_hosts") ? { allowed_hosts: HOSTS_MESSAGE } : {}),
  };
}

// Says what is wrong with a file before it is sent.
export function fileProblem(file: File | undefined): string | undefined {
  if (file === undefined || file.size === 0) {
    return "Choose a .zip file with definitions.";
  }
  return file.size > MAX_DEFINITION_FILE_BYTES
    ? "Choose a file of at most 16 MB."
    : undefined;
}

// The server reads the file, so only it can say what is wrong inside.
export function serverFileProblem(error: unknown): string | undefined {
  const refused =
    error instanceof ApiError
      ? error.fields.find(({ field }) => field === "file")
      : undefined;
  return refused && `Bloom cannot use this file: ${refused.message}.`;
}

export function describeDefinitionError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    if (error.code === "module_disabled") {
      return "Indexers was turned off in the meantime, so nothing was saved.";
    }
    if (error.code === "definition_set_changed") {
      return "Somebody else changed the definitions in the meantime, so nothing was changed now. Cancel, and look at them again.";
    }
    if (error.code === "validation_failed") {
      return "Nothing was changed. Correct the field below.";
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}
